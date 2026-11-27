// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/langfuse/langfusetest"
)

// checkShape fails t for each way v does not match Langfuse's type typ, as testdata/shapes_*.json write it.
func checkShape(t *testing.T, typ string, v any) {
	t.Helper()
	langfusetest.Check(t, typ, v)
}

// testShapes is a small set of types holding one of each kind the checker reads.
const testShapes = `{
  "Base": {"fields": {"id": "string", "at": "datetime", "n": "integer", "x": "double", "ok": "boolean", "any": "unknown",
    "maybe": "nullable<string>", "opt": "optional<string>", "optNull": "optional<nullable<string>>",
    "list": "list<string>", "map": "map<string, integer>", "level": "Level"}, "extra": ["mine"]},
  "Child": {"extends": "Base", "fields": {"more": "string"}},
  "Level": {"enum": ["DEBUG", "ERROR"]},
  "Arm": {"fields": {"value": "double"}},
  "TextArm": {"fields": {"text": "string"}},
  "Either": {"discriminant": "kind", "union": {"NUM": "Arm", "TEXT": "TextArm"}}
}`

// TestCheckShape proves each rule of the checker with a value that passes and one that fails.
func TestCheckShape(t *testing.T) {
	ts, err := langfusetest.Parse(map[string][]byte{"a.json": []byte(testShapes)})
	if err != nil {
		t.Fatal(err)
	}
	const ok = `"id":"a","at":"2026-01-01T00:00:00.000Z","n":3,"x":1.5,"ok":true,"any":null,"maybe":null,"list":["a"],` +
		`"map":{"a":1},"level":"DEBUG"`
	for _, c := range []struct {
		name, typ, value, want string // want: "" passes, else a word of the one failure
	}{
		{"every field", "Base", `{` + ok + `}`, ""},
		{"optional absent and present", "Base", `{` + ok + `,"opt":"x","optNull":null}`, ""},
		{"an extra field", "Base", `{` + ok + `,"mine":{"any":1}}`, ""},
		{"extends", "Child", `{` + ok + `,"more":"y","mine":1}`, ""},
		{"a missing required field", "Base", `{` + strings.Replace(ok, `"maybe":null,`, "", 1) + `}`, "maybe: missing"},
		{"a missing parent field", "Child", `{` + strings.Replace(ok, `"n":3,`, "", 1) + `,"more":"y"}`, "n: missing"},
		{"an unknown field", "Base", `{` + ok + `,"other":1}`, "other: not a field of Base"},
		{"a wrong type", "Base", `{` + strings.Replace(ok, `"id":"a"`, `"id":1`, 1) + `}`, "id: json.Number, want string"},
		{"null in a non-nullable field", "Base", `{` + strings.Replace(ok, `"id":"a"`, `"id":null`, 1) + `}`, "id: null"},
		{"null in optional<string>", "Base", `{` + ok + `,"opt":null}`, "opt: null"},
		{"a bad datetime", "Base", `{` + strings.Replace(ok, `"2026-01-01T00:00:00.000Z"`, `"yesterday"`, 1) + `}`, "at:"},
		{"a fraction in an integer", "Base", `{` + strings.Replace(ok, `"n":3`, `"n":3.5`, 1) + `}`, "n: 3.5"},
		{"a string in a double", "Base", `{` + strings.Replace(ok, `"x":1.5`, `"x":"1.5"`, 1) + `}`, "x: string"},
		{"a number in a boolean", "Base", `{` + strings.Replace(ok, `"ok":true`, `"ok":1`, 1) + `}`, "ok: json.Number"},
		{"a list element", "Base", `{` + strings.Replace(ok, `["a"]`, `["a",2]`, 1) + `}`, "list[1]:"},
		{"a map value", "Base", `{` + strings.Replace(ok, `{"a":1}`, `{"a":"1"}`, 1) + `}`, "map.a:"},
		{"an enum value", "Base", `{` + strings.Replace(ok, `"DEBUG"`, `"debug"`, 1) + `}`, "level: debug"},
		{"a union arm", "Either", `{"kind":"NUM","value":0.9}`, ""},
		{"another union arm", "Either", `{"kind":"TEXT","text":"x"}`, ""},
		{"a union arm's field", "Either", `{"kind":"TEXT"}`, "text: missing"},
		{"a union with no arm", "Either", `{"kind":"BOOL","value":1}`, "kind BOOL"},
		{"a list path", "Base", `[` + `{` + ok + `}]`, "the value: []interface {}"},
	} {
		got := ts.Mismatches(c.typ, []byte(c.value))
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: %v, want it to pass", c.name, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: %v, want one failure holding %q", c.name, got, c.want)
		}
	}

	if _, err := langfusetest.Parse(map[string][]byte{"a.json": []byte(testShapes), "b.json": []byte(`{"Level":{"enum":["X"]}}`)}); err == nil ||
		!strings.Contains(err.Error(), "Level is named twice") {
		t.Errorf("a type named twice: %v", err)
	}
	// The fixtures load, and a path names where it failed.
	checkShape(t, "MetaResponse", Meta{Page: 1, Limit: 2, TotalItems: 3, TotalPages: 2})
	fixtures, err := langfusetest.Parse(map[string][]byte{"v1": []byte(`{"M":{"fields":{"data":"list<U>"}},"U":{"fields":{"total":"integer"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := fixtures.Mismatches("M", []byte(`{"data":[{"total":1},{"total":1.5}]}`)); len(got) != 1 || !strings.HasPrefix(got[0], "data[1].total:") {
		t.Errorf("the path: %v", got)
	}
}
