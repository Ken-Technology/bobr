// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package langfusetest checks JSON answers against Langfuse's API types, kept as fixtures in
// internal/langfuse/testdata/shapes_*.json. Only tests import it.
package langfusetest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// shapeType is one type of a shapes file: fields (with extends and extra), an enum, or a union.
type shapeType struct {
	Source       string            `json:"source"`
	Extends      string            `json:"extends"`
	Fields       map[string]string `json:"fields"`
	Extra        []string          `json:"extra"`
	Enum         []string          `json:"enum"`
	Discriminant string            `json:"discriminant"`
	Union        map[string]string `json:"union"`
}

// Types is a set of Langfuse types by name.
type Types map[string]shapeType

// Parse merges shapes files, each one JSON object keyed by type name. A type named twice is an error.
func Parse(files map[string][]byte) (Types, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	ts := Types{}
	for _, n := range names {
		var m map[string]shapeType
		if err := json.Unmarshal(files[n], &m); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		for name, st := range m {
			if _, dup := ts[name]; dup {
				return nil, fmt.Errorf("%s: type %s is named twice", n, name)
			}
			ts[name] = st
		}
	}
	return ts, nil
}

// fixtures are the types of internal/langfuse/testdata/shapes_*.json, read once. The module root is found from the
// test's working directory (its package folder): with -trimpath a source file's path is not a path on disk.
var fixtures = sync.OnceValues(func() (Types, error) {
	root, err := os.Getwd()
	for err == nil {
		if _, statErr := os.Stat(filepath.Join(root, "go.mod")); statErr == nil {
			break
		}
		if filepath.Dir(root) == root {
			return nil, errors.New("langfusetest: no go.mod above the working directory")
		}
		root = filepath.Dir(root)
	}
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(root, "internal", "langfuse", "testdata", "shapes_*.json"))
	if err != nil || len(paths) == 0 {
		return nil, errors.New("langfusetest: no testdata/shapes_*.json")
	}
	files := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(p)] = b
	}
	return Parse(files)
})

// Check fails t once for each way v (JSON bytes, or a value json.Marshal takes) does not match the fixture type typ.
func Check(t testing.TB, typ string, v any) {
	t.Helper()
	ts, err := fixtures()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ts.Mismatches(typ, v) {
		t.Errorf("%s: %s", typ, m)
	}
}

// Mismatches answers each way v does not match type typ, each naming its JSON path ("data[0].usage.total"); none
// when it matches. Numbers are read with json.Decoder.UseNumber.
func (ts Types) Mismatches(typ string, v any) []string {
	raw, ok := v.([]byte)
	if r, isRaw := v.(json.RawMessage); isRaw {
		raw, ok = r, true
	}
	if !ok {
		b, err := json.Marshal(v)
		if err != nil {
			return []string{err.Error()}
		}
		raw = b
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var x any
	if err := d.Decode(&x); err != nil {
		return []string{"not JSON: " + err.Error()}
	}
	var out []string
	ts.check(typ, "", x, &out)
	return out
}

// inner answers T of "<prefix>T>", and whether expr has that form.
func inner(expr, prefix string) (string, bool) {
	if strings.HasPrefix(expr, prefix) && strings.HasSuffix(expr, ">") {
		return strings.TrimSpace(expr[len(prefix) : len(expr)-1]), true
	}
	return "", false
}

func at(path string) string {
	if path == "" {
		return "the value"
	}
	return path
}

func field(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// check appends to out each way the decoded x does not match the type expression expr at path.
func (ts Types) check(expr, path string, x any, out *[]string) {
	bad := func(format string, args ...any) { *out = append(*out, at(path)+": "+fmt.Sprintf(format, args...)) }
	if t, ok := inner(expr, "nullable<"); ok {
		if x != nil {
			ts.check(t, path, x, out)
		}
		return
	}
	if t, ok := inner(expr, "optional<"); ok { // present here: null only when T takes it
		ts.check(t, path, x, out)
		return
	}
	if expr == "unknown" {
		return
	}
	if x == nil {
		bad("null, want %s", expr)
		return
	}
	if t, ok := inner(expr, "list<"); ok {
		list, isList := x.([]any)
		if !isList {
			bad("%T, want %s", x, expr)
			return
		}
		for i, e := range list {
			ts.check(t, fmt.Sprintf("%s[%d]", path, i), e, out)
		}
		return
	}
	if t, ok := inner(expr, "map<string,"); ok {
		obj, isObj := x.(map[string]any)
		if !isObj {
			bad("%T, want %s", x, expr)
			return
		}
		for k, e := range obj {
			ts.check(t, field(path, k), e, out)
		}
		return
	}
	switch expr {
	case "string", "datetime":
		s, isStr := x.(string)
		if !isStr {
			bad("%T, want %s", x, expr)
		} else if _, err := time.Parse(time.RFC3339Nano, s); expr == "datetime" && err != nil {
			bad("%q is not an RFC 3339 date-time", s)
		}
		return
	case "boolean":
		if _, isBool := x.(bool); !isBool {
			bad("%T, want boolean", x)
		}
		return
	case "integer", "double":
		n, isNum := x.(json.Number)
		if !isNum {
			bad("%T, want %s", x, expr)
			return
		}
		f, err := n.Float64()
		if err != nil || expr == "integer" && f != math.Trunc(f) {
			bad("%s is not %s", n, map[string]string{"integer": "a whole number", "double": "a number"}[expr])
		}
		return
	}
	st, known := ts[expr]
	switch {
	case !known:
		bad("unknown type %s", expr)
	case st.Enum != nil:
		if s, isStr := x.(string); !isStr || !slices.Contains(st.Enum, s) {
			bad("%v is not one of %s", x, strings.Join(st.Enum, ", "))
		}
	case st.Union != nil:
		obj, isObj := x.(map[string]any)
		if !isObj {
			bad("%T, want an object", x)
			return
		}
		d, _ := obj[st.Discriminant].(string)
		arm, ok := st.Union[d]
		if !ok {
			bad("%s %v is not an arm of %s", st.Discriminant, obj[st.Discriminant], expr)
			return
		}
		rest := make(map[string]any, len(obj))
		for k, v := range obj {
			if k != st.Discriminant {
				rest[k] = v
			}
		}
		ts.check(arm, path, rest, out)
	default:
		obj, isObj := x.(map[string]any)
		if !isObj {
			bad("%T, want an object", x)
			return
		}
		fields, extra := ts.fields(expr)
		for name, t := range fields {
			if v, present := obj[name]; present {
				ts.check(t, field(path, name), v, out)
			} else if _, opt := inner(t, "optional<"); !opt {
				*out = append(*out, field(path, name)+": missing")
			}
		}
		for name := range obj {
			if _, ok := fields[name]; !ok && !extra[name] {
				*out = append(*out, field(path, name)+": not a field of "+expr)
			}
		}
	}
}

// fields answers a named type's fields and extra fields with every parent's.
func (ts Types) fields(name string) (map[string]string, map[string]bool) {
	fields, extra := map[string]string{}, map[string]bool{}
	for seen := map[string]bool{}; name != "" && !seen[name]; name = ts[name].Extends {
		seen[name] = true
		for k, v := range ts[name].Fields {
			if _, set := fields[k]; !set {
				fields[k] = v
			}
		}
		for _, k := range ts[name].Extra {
			extra[k] = true
		}
	}
	return fields, extra
}
