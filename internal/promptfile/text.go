// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package promptfile reads and writes one prompt file: a Markdown file with YAML front matter between two
// lines that are exactly "---", then the body. A plain text file is a text prompt, byte for byte.
package promptfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// File is one prompt file: its front matter's name, version and labels, and the spec it holds.
type File struct {
	Name    string   // "" when the front matter has none
	Version int64    // 0 when absent
	Labels  []string // nil when absent
	Spec    core.PromptSpec
}

// frontMatter is the YAML between the two --- lines. Its field order is the order Format writes.
type frontMatter struct {
	Name        string         `yaml:"name,omitempty"`
	Version     int64          `yaml:"version,omitempty"`
	Labels      []string       `yaml:"labels,omitempty"`
	Type        string         `yaml:"type,omitempty"`
	Description string         `yaml:"description,omitempty"`
	Tags        []string       `yaml:"tags,omitempty"`
	Variables   []fileVariable `yaml:"variables,omitempty"`
	Examples    []fileExample  `yaml:"examples,omitempty"`
	Config      any            `yaml:"config,omitempty"`
}

type fileVariable struct {
	Name        string `yaml:"name"`
	Required    *bool  `yaml:"required,omitempty"`
	Default     string `yaml:"default,omitempty"`
	Description string `yaml:"description,omitempty"`
}

type fileExample struct {
	Name      string            `yaml:"name"`
	Variables map[string]string `yaml:"variables,omitempty"`
}

// bom is the UTF-8 byte order mark, dropped before the first --- line.
const bom = "\xef\xbb\xbf"

// Parse reads one file. path's suffix picks the form: ".txt" is a text prompt, byte for byte; any other
// path ("" included) has front matter when its first line is exactly "---", and is a text prompt byte for
// byte otherwise. A chat body goes to parseChat.
//
// Parse checks the file's shape only; the server checks the spec when it is written.
func Parse(path string, data []byte) (File, error) {
	if !utf8.Valid(data) {
		where := path
		if where == "" {
			where = "the file"
		}
		return File{}, fmt.Errorf("%s: is not UTF-8 text", where)
	}
	plain := File{Spec: core.PromptSpec{Type: "text", Text: string(data)}}
	if strings.HasSuffix(path, ".txt") {
		return plain, nil
	}
	rest, ok := cutLine(strings.TrimPrefix(string(data), bom))
	if !ok {
		return plain, nil
	}
	head, body, ok := splitFrontMatter(rest)
	if !ok {
		return File{}, withPath(path, errors.New("front matter: no closing --- line"))
	}
	f, err := parseFrontMatter(head, body)
	return f, withPath(path, err)
}

// cutLine returns what follows a first line that is exactly "---", ended by \n or \r\n; false when the
// first line is anything else.
func cutLine(s string) (string, bool) {
	for _, start := range []string{"---\n", "---\r\n"} {
		if rest, ok := strings.CutPrefix(s, start); ok {
			return rest, true
		}
	}
	return "", false
}

// splitFrontMatter splits s at its first line that is exactly "---": the YAML before it, and every byte
// after that line's line end.
func splitFrontMatter(s string) (head, body string, ok bool) {
	for pos := 0; pos < len(s); {
		end := strings.IndexByte(s[pos:], '\n')
		next := len(s)
		line := s[pos:]
		if end >= 0 {
			next = pos + end + 1
			line = s[pos : pos+end]
		}
		if strings.TrimSuffix(line, "\r") == "---" {
			return s[:pos], s[next:], true
		}
		pos = next
	}
	return "", "", false
}

// parseFrontMatter decodes the YAML head and builds the spec from it and the body.
func parseFrontMatter(head, body string) (File, error) {
	var fm frontMatter
	dec := yaml.NewDecoder(strings.NewReader(head))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil && !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("front matter: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	spec := core.PromptSpec{Description: fm.Description, Tags: fm.Tags}
	for _, v := range fm.Variables {
		spec.Variables = append(spec.Variables, core.PromptVariable{Name: v.Name, Required: v.Required, Default: v.Default,
			Description: v.Description})
	}
	for _, e := range fm.Examples {
		spec.Examples = append(spec.Examples, core.PromptExample{Name: e.Name, Variables: e.Variables})
	}
	if fm.Config != nil {
		v, err := jsonValue(fm.Config, "config")
		if err != nil {
			return File{}, err
		}
		if spec.Config, err = json.Marshal(v); err != nil {
			return File{}, fmt.Errorf("config: %v", err)
		}
	}
	switch fm.Type {
	case "", "text":
		spec.Type, spec.Text = "text", body
	case "chat":
		// The body follows the opening --- line, the YAML lines and the closing --- line.
		msgs, err := parseChat(body, strings.Count(head, "\n")+3)
		if err != nil {
			return File{}, err
		}
		spec.Type, spec.Messages = "chat", msgs
	default:
		return File{}, errors.New("type: must be text or chat")
	}
	return File{Name: fm.Name, Version: fm.Version, Labels: fm.Labels, Spec: spec}, nil
}

// withPath starts err with path when path is not "".
func withPath(path string, err error) error {
	if err == nil || path == "" {
		return err
	}
	return fmt.Errorf("%s: %w", path, err)
}

// Format writes f as a .prompt.md file: front matter, then the body. Parse(".prompt.md", Format(f)) gives f.
// A text prompt's body is its text exactly as it is; a chat prompt's is writeChat's output.
func Format(f File) ([]byte, error) {
	body := f.Spec.Text
	if f.Spec.Type == "chat" {
		var err error
		if body, err = writeChat(f.Spec.Messages); err != nil {
			return nil, err
		}
	}
	fm := frontMatter{Name: f.Name, Version: f.Version, Labels: f.Labels, Description: f.Spec.Description, Tags: f.Spec.Tags}
	if f.Spec.Type == "chat" {
		fm.Type = "chat"
	}
	for _, v := range f.Spec.Variables {
		fm.Variables = append(fm.Variables, fileVariable(v))
	}
	for _, e := range f.Spec.Examples {
		fm.Examples = append(fm.Examples, fileExample(e))
	}
	if c := bytes.TrimSpace(f.Spec.Config); len(c) > 0 && string(c) != "null" {
		dec := json.NewDecoder(bytes.NewReader(c))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("config: %v", err)
		}
		fm.Config = numbers(v)
	}
	var head bytes.Buffer
	enc := yaml.NewEncoder(&head)
	enc.SetIndent(2)
	if err := enc.Encode(fm); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	yamlText := head.String()
	if yamlText == "{}\n" {
		yamlText = "" // no front matter keys: nothing between the two lines
	}
	return []byte("---\n" + yamlText + "---\n" + body), nil
}

// jsonValue turns a value decoded from YAML into one encoding/json can marshal, at path. A mapping with a
// key that is not a string is an error (yaml.v3 decodes only such a mapping into map[any]any), and each
// timestamp becomes text: a date at midnight UTC as YYYY-MM-DD, anything else as RFC 3339. Copied from
// internal/registryfile.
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

// numbers turns each json.Number in v into an int64 when it is one and a float64 otherwise. Copied from
// internal/registryfile.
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
