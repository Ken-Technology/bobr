// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package registryfile reads and writes registry files: a YAML stream with
// one document per object, each a mapping of kind, name and spec. bobr export
// writes one and bobr apply reads it back.
package registryfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Document is one object of a registry file.
type Document struct {
	Kind core.Kind       `json:"kind"`
	Name string          `json:"name"`
	Spec json.RawMessage `json:"spec"`
}

// fileDocument is one document as Decode reads it. KnownFields refuses any other key.
type fileDocument struct {
	Kind string `yaml:"kind"`
	Name string `yaml:"name"`
	Spec any    `yaml:"spec"`
}

// Decode reads a YAML stream of documents. An empty document is skipped. Every
// error names the document by its position, 1-based, and its kind and name
// when it has them: "document 3 (model small-1): spec must be a mapping".
func Decode(data []byte) ([]Document, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	docs := []Document{}
	for n := 1; ; n++ {
		var d fileDocument
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		label := fmt.Sprintf("document %d", n)
		if id := strings.TrimSpace(d.Kind + " " + d.Name); id != "" {
			label += " (" + id + ")"
		}
		if err != nil {
			var te *yaml.TypeError
			if errors.As(err, &te) {
				// One line per problem, without the Go type the decoder names.
				msg := strings.Join(te.Errors, "; ")
				if strings.Contains(msg, "into registryfile.fileDocument") {
					// The document itself is a list or a plain value.
					return nil, fmt.Errorf("%s: a document must be a mapping of kind, name and spec", label)
				}
				return nil, fmt.Errorf("%s: %s", label, strings.ReplaceAll(msg, " in type registryfile.fileDocument", ""))
			}
			return nil, fmt.Errorf("%s: %v", label, err)
		}
		if d.Kind == "" && d.Name == "" && d.Spec == nil {
			continue
		}
		v, err := jsonValue(d.Spec, "spec")
		if err != nil {
			return nil, fmt.Errorf("%s: %v", label, err)
		}
		spec, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: spec must be a mapping", label)
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, fmt.Errorf("%s: spec: %v", label, err)
		}
		docs = append(docs, Document{Kind: core.Kind(d.Kind), Name: d.Name, Spec: raw})
	}
}

// jsonValue checks that every mapping in v has only string keys, as JSON
// needs (yaml.v3 decodes a mapping with any other key into map[any]any), and
// turns each timestamp into text: a date at midnight UTC as YYYY-MM-DD, anything
// else as RFC 3339. Quote a value to keep its text exactly. yaml.v3 reads an
// unquoted 2023-06-01 as a time, and a spec only has strings.
func jsonValue(v any, path string) (any, error) {
	var err error
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if x[k], err = jsonValue(e, path+"."+k); err != nil {
				return nil, err
			}
		}
	case []any:
		for i, e := range x {
			if x[i], err = jsonValue(e, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return nil, err
			}
		}
	case map[any]any:
		for k := range x {
			if _, ok := k.(string); !ok {
				return nil, fmt.Errorf("%s has the key %v, which is not a string", path, k)
			}
		}
	case time.Time:
		if x.Equal(x.Truncate(24*time.Hour)) && x.Location() == time.UTC {
			return x.Format(time.DateOnly), nil
		}
		return x.Format(time.RFC3339Nano), nil
	}
	return v, nil
}

// Encode writes the documents as a YAML stream, indented by 2, with the keys
// of every mapping sorted. A JSON integer stays an integer. No documents is an
// empty output.
func Encode(docs []Document) ([]byte, error) {
	if len(docs) == 0 {
		return []byte{}, nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	for i, d := range docs {
		var spec any = map[string]any{}
		if len(bytes.TrimSpace(d.Spec)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(d.Spec))
			dec.UseNumber()
			if err := dec.Decode(&spec); err != nil {
				return nil, fmt.Errorf("document %d (%s %s): %v", i+1, d.Kind, d.Name, err)
			}
		}
		err := enc.Encode(struct {
			Kind core.Kind `yaml:"kind"`
			Name string    `yaml:"name"`
			Spec any       `yaml:"spec"`
		}{d.Kind, d.Name, numbers(spec)})
		if err != nil {
			return nil, fmt.Errorf("document %d (%s %s): %v", i+1, d.Kind, d.Name, err)
		}
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// numbers turns each json.Number in v into an int64 when it is one and a float64 otherwise.
func numbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		for k, e := range x {
			x[k] = numbers(e)
		}
	case []any:
		for i, e := range x {
			x[i] = numbers(e)
		}
	}
	return v
}

// Diff returns one line per leaf path that differs between two JSON values,
// sorted by path: "price.input: 1 -> 3", "settings.model: (none) -> \"small-2\"".
// Leaves print as compact JSON; an empty object or array is a leaf. A null or
// empty value is {}.
func Diff(before, after json.RawMessage) []string {
	b, a := leaves(before), leaves(after)
	paths := make([]string, 0, len(b)+len(a))
	for p := range b {
		paths = append(paths, p)
	}
	for p := range a {
		if _, ok := b[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	var out []string
	for _, p := range paths {
		bv, inB := b[p]
		av, inA := a[p]
		if inB && inA && bv == av {
			continue
		}
		if !inB {
			bv = "(none)"
		}
		if !inA {
			av = "(none)"
		}
		out = append(out, p+": "+bv+" -> "+av)
	}
	return out
}

// leaves flattens a JSON value to its leaves, each printed as compact JSON, by path.
func leaves(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if len(bytes.TrimSpace(raw)) == 0 || dec.Decode(&v) != nil || v == nil {
		return out
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if len(x) > 0 || path == "" {
				for k, e := range x {
					if path == "" {
						walk(k, e)
					} else {
						walk(path+"."+k, e)
					}
				}
				return
			}
		case []any:
			if len(x) > 0 {
				for i, e := range x {
					walk(path+"["+strconv.Itoa(i)+"]", e)
				}
				return
			}
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v)
		out[path] = strings.TrimSuffix(buf.String(), "\n")
	}
	walk("", v)
	return out
}
