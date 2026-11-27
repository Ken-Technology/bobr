// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// testExec is a run with a suite of item_pass pass (0 means the default).
func testExec(pass float64) *Exec {
	return &Exec{Run: &core.EvalRun{ID: "run-1", Specs: core.RunSpecs{Suite: &core.SuiteSpec{ItemPass: pass}}}}
}

// textOut is an output with one text part.
func textOut(s string) *core.Response {
	return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: s}}}
}

func f64(v float64) *float64 { return &v }

// codeScore builds spec's scorer through its registered factory and scores out against a case whose
// expected answer is exp (JSON; "" for none).
func codeScore(t *testing.T, spec core.ScorerSpec, exp string, out *core.Response) Scored {
	t.Helper()
	f, ok := scorerFor(spec.Type)
	if !ok {
		t.Fatalf("scorer type %s has no factory", spec.Type)
	}
	x := testExec(0)
	sc, err := f(x, spec)
	if err != nil {
		t.Fatalf("scorer %s: %v", spec.Name, err)
	}
	c := core.Case{ID: "c01"}
	if exp != "" {
		c.Expected = json.RawMessage(exp)
	}
	ans, err := sc.Score(context.Background(), x, &Item{ResultID: "res-1", Case: c}, out)
	if err != nil {
		t.Fatalf("scorer %s: %v", spec.Name, err)
	}
	return ans
}

func TestCodeScorers(t *testing.T) {
	exact := core.ScorerSpec{Name: "exact-good", Type: core.ScorerExact, Value: "GOOD reply"}
	exactExpected := core.ScorerSpec{Name: "exact-expected", Type: core.ScorerExact}
	contains := core.ScorerSpec{Name: "has-reply", Type: core.ScorerContains, Value: "reply"}
	containsExpected := core.ScorerSpec{Name: "has-expected", Type: core.ScorerContains}
	valid := core.ScorerSpec{Name: "is-json", Type: core.ScorerJSONValid}
	schema := core.ScorerSpec{Name: "shape", Type: core.ScorerJSONSchema,
		Schema: json.RawMessage(`{"type": "object", "required": ["total"], "properties": {"total": {"type": "number"}}}`)}
	prefix := core.ScorerSpec{Name: "first-number", Type: core.ScorerJSONSchema, Schema: json.RawMessage(`{"prefixItems": [{"type": "number"}]}`)}
	fields := core.ScorerSpec{Name: "fields", Type: core.ScorerJSONFields}
	currency := core.ScorerSpec{Name: "currency", Type: core.ScorerJSONFields, Fields: []string{"currency"}}
	numeric := core.ScorerSpec{Name: "in-range", Type: core.ScorerNumeric, Min: f64(1), Max: f64(5)}
	short := core.ScorerSpec{Name: "short", Type: core.ScorerLength, Max: f64(15)}
	ten := core.ScorerSpec{Name: "ten", Type: core.ScorerLength, Max: f64(10)}
	long := core.ScorerSpec{Name: "long", Type: core.ScorerLength, Min: f64(5)}
	order := `{"total": 3, "currency": "EUR", "items": [1, 2]}`
	fence := "```json\n{\"a\": 1}\n```"
	recorded := `{"id": "r1", "vendor_model": "small-1", "content": [{"type": "text", "text": "GOOD "}, {"type": "text", "text": "reply"}], "finish_reason": "stop", "usage": {"input_tokens": 3, "cache_read_tokens": 0, "cache_write_tokens": 0, "cache_write_long_tokens": 0, "reasoning_tokens": 0, "output_tokens": 2}}`
	toolCall := &core.Response{ToolCalls: []core.ToolCall{{ID: "t1", Name: "total", Arguments: json.RawMessage(`{"total": 3}`)}}}
	fencedExp, err := json.Marshal(fence) // a recorded answer that fenced its JSON, as a JSON string
	if err != nil {
		t.Fatal(err)
	}

	rows := []struct {
		name   string
		spec   core.ScorerSpec
		exp    string // the case's expected answer as JSON; "" for none
		out    *core.Response
		state  string // "" means scored
		value  float64
		reason string   // when set, the reason starts with it
		names  []string // when set, the reason names each
	}{
		{name: "exact trims", spec: exact, out: textOut(" GOOD reply\n"), value: 1},
		{name: "exact is case-sensitive", spec: exact, out: textOut("GOOD Reply"), value: 0, reason: "no match"},
		{name: "exact on the expected answer", spec: exactExpected, exp: `"GOOD reply"`, out: textOut("GOOD reply"), value: 1},
		{name: "exact on a recorded answer", spec: exactExpected, exp: recorded, out: textOut("GOOD reply"), value: 1},
		{name: "exact on an expected object", spec: exactExpected, exp: `{"a": 1}`, out: textOut(`{"a": 1}`), value: 1},
		{name: "exact with no expected answer", spec: exactExpected, out: textOut("GOOD reply"), state: core.StateUnscored},
		{name: "exact with an empty expected answer", spec: exactExpected, exp: `""`, out: textOut(""), state: core.StateUnscored,
			reason: "the expected answer is empty"},
		{name: "contains", spec: contains, out: textOut("GOOD reply"), value: 1},
		{name: "contains not", spec: contains, out: textOut("GOOD answer"), value: 0},
		{name: "contains is case-sensitive", spec: contains, out: textOut("GOOD REPLY"), value: 0},
		{name: "contains the expected answer", spec: containsExpected, exp: `"GOOD"`, out: textOut("GOOD reply"), value: 1},
		{name: "contains with no expected answer", spec: containsExpected, out: textOut("GOOD reply"), state: core.StateUnscored},
		{name: "contains with an empty expected answer", spec: containsExpected, exp: `""`, out: textOut("GOOD reply"), state: core.StateUnscored,
			reason: "the expected answer is empty"},
		{name: "json_valid object", spec: valid, out: textOut(`{"a": 1}`), value: 1},
		{name: "json_valid in a fence", spec: valid, out: textOut(fence), value: 1},
		{name: "json_valid cut short", spec: valid, out: textOut(`{"a": 1`), value: 0, reason: "not valid JSON"},
		{name: "json_valid null", spec: valid, out: textOut("null"), value: 1},
		{name: "json_valid two values", spec: valid, out: textOut(`{} {}`), value: 0},
		{name: "json_valid empty", spec: valid, out: textOut("  "), value: 0},
		{name: "json_valid tool call", spec: valid, out: toolCall, value: 1},
		{name: "json_schema matches", spec: schema, out: textOut(`{"total": 3}`), value: 1},
		{name: "json_schema in a fence", spec: schema, out: textOut("```\n{\"total\": 3}\n```"), value: 1},
		{name: "json_schema wrong type", spec: schema, out: textOut(`{"total": "3"}`), value: 0, reason: "does not match the schema: "},
		{name: "json_schema missing field", spec: schema, out: textOut(`{}`), value: 0, reason: "does not match the schema: "},
		{name: "json_schema not JSON", spec: schema, out: textOut("not json"), value: 0, reason: "not valid JSON"},
		{name: "json_schema draft 2020-12", spec: prefix, out: textOut(`["x"]`), value: 0, reason: "does not match the schema: "},
		{name: "json_fields all", spec: fields, exp: order, out: textOut(`{"total": 3.0, "currency": "EUR", "items": [1, 2]}`), value: 1},
		{name: "json_fields some", spec: fields, exp: order, out: textOut(`{"total": 4, "currency": "EUR"}`), value: 1.0 / 3,
			reason: "1 of 3 fields match", names: []string{"total", "items"}},
		{name: "json_fields named", spec: currency, exp: order, out: textOut(`{"total": 4, "currency": "EUR"}`), value: 1},
		{name: "json_fields in a fence", spec: fields, exp: order, out: textOut("```json\n" + order + "\n```"), value: 1},
		{name: "json_fields an array", spec: fields, exp: order, out: textOut(`[1, 2]`), value: 0},
		{name: "json_fields not JSON", spec: fields, exp: order, out: textOut("three"), value: 0},
		{name: "json_fields an empty object", spec: fields, exp: `{}`, out: textOut("anything"), value: 1},
		{name: "json_fields a string expected", spec: fields, exp: `"GOOD"`, out: textOut(`{"a": 1}`), state: core.StateUnscored},
		{name: "json_fields an object in a string", spec: fields, exp: `"{\"a\": 1}"`, out: textOut(`{"a": 1}`), value: 1},
		{name: "json_fields a fenced expected answer", spec: fields, exp: string(fencedExp), out: textOut(`{"a": 1}`), value: 1},
		{name: "json_fields no expected answer", spec: fields, out: textOut(`{"a": 1}`), state: core.StateUnscored},
		{name: "numeric in range", spec: numeric, out: textOut(" 3 "), value: 1},
		{name: "numeric above", spec: numeric, out: textOut("7"), value: 0},
		{name: "numeric below", spec: numeric, out: textOut("0.5"), value: 0},
		{name: "numeric on the bound", spec: numeric, out: textOut("5"), value: 1},
		{name: "numeric not a number", spec: numeric, out: textOut("three"), value: 0},
		{name: "numeric NaN", spec: core.ScorerSpec{Name: "any-number", Type: core.ScorerNumeric}, out: textOut("NaN"), value: 0},
		{name: "length within", spec: short, out: textOut("GOOD reply"), value: 1},
		{name: "length above", spec: short, out: textOut("GOOD, here is the reply"), value: 0, reason: "length 23 is above 15"},
		{name: "length in runes", spec: ten, out: textOut("привет мир"), value: 1},
		{name: "length below", spec: long, out: textOut("abc"), value: 0, reason: "length 3 is below 5"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			ans := codeScore(t, r.spec, r.exp, r.out)
			state := r.state
			if state == "" {
				state = core.StateScored
			}
			if ans.State != state || (state == core.StateScored && math.Abs(ans.Value-r.value) > 1e-12) {
				t.Fatalf("state %s value %v, want %s %v", ans.State, ans.Value, state, r.value)
			}
			if len(ans.Scores) != 1 {
				t.Fatalf("%d scores, want 1", len(ans.Scores))
			}
			s := ans.Scores[0]
			if s.Name != r.spec.Name || s.Source != core.ScoreSourceCode || s.Criterion != "" || s.State != state || s.Reason == "" {
				t.Fatalf("score %+v, want name %s, source code, state %s and a reason", s, r.spec.Name, state)
			}
			if (s.Value != nil) != (state == core.StateScored) || (s.Value != nil && *s.Value != ans.Value) {
				t.Fatalf("score value %v, want %v only when scored", s.Value, ans.Value)
			}
			if !strings.HasPrefix(s.Reason, r.reason) {
				t.Fatalf("reason %q, want it to start with %q", s.Reason, r.reason)
			}
			for _, n := range r.names {
				if !strings.Contains(s.Reason, n) {
					t.Fatalf("reason %q, want it to name %s", s.Reason, n)
				}
			}
		})
	}
}

func TestJSONText(t *testing.T) {
	for in, want := range map[string]string{
		` {"a": 1} `:                       `{"a": 1}`,
		"```json\n{\"a\": 1}\n```":         `{"a": 1}`,
		"  ```\n [1, 2] \n```\n":           `[1, 2]`,
		"```json\n```":                     "",
		"```":                              "```",
		"```{}```":                         "```{}```",
		"```json\n{\"a\": 1}":              "```json\n{\"a\": 1}",
		"text before\n```json\n{}\n```":    "text before\n```json\n{}\n```",
		"```json\nline 1\nline 2\n```  \n": "line 1\nline 2",
	} {
		if got := jsonText(in); got != want {
			t.Errorf("jsonText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExpectedText(t *testing.T) {
	for _, r := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", "", false},
		{"null", "", false},
		{` "GOOD reply" `, "GOOD reply", true},
		{"GOOD reply", "GOOD reply", true}, // not JSON: the plain string it holds
		{`{"total": 3}`, `{"total": 3}`, true},
		{` [1, 2] `, `[1, 2]`, true},
		{`42`, `42`, true},
		{`{"content": [{"type": "text", "text": "GOOD "}, {"type": "text", "text": "reply"}], "finish_reason": "stop"}`, "GOOD reply", true},
		{`{"tool_calls": [{"id": "t1", "name": "f", "arguments": {"total": 3}}]}`, `{"total": 3}`, true},
		{`{"content": [{"type": "text", "text": "x"}], "answer": "y"}`, `{"content": [{"type": "text", "text": "x"}], "answer": "y"}`, true},
		{`{"content": "x"}`, `{"content": "x"}`, true},
	} {
		c := core.Case{ID: "c01"}
		if r.raw != "" {
			c.Expected = json.RawMessage(r.raw)
		}
		got, ok := expectedText(c)
		if got != r.want || ok != r.ok {
			t.Errorf("expectedText(%s) = %q, %v; want %q, %v", r.raw, got, ok, r.want, r.ok)
		}
	}
}

// askedLoader records the URLs the schema compiler asked for, and refuses each as bobr's loader does.
type askedLoader struct{ asked *[]string }

func (l askedLoader) Load(url string) (any, error) {
	*l.asked = append(*l.asked, url)
	return refuseURLs{}.Load(url)
}

func TestJSONSchemaCompileErrors(t *testing.T) {
	var asked []string
	old := schemaLoader
	schemaLoader = askedLoader{&asked}
	t.Cleanup(func() { schemaLoader = old })
	f, ok := scorerFor(core.ScorerJSONSchema)
	if !ok {
		t.Fatal("json_schema has no factory")
	}
	x := testExec(0)
	for _, r := range []struct{ name, schema, ref string }{
		{"bad-type", `{"type": 5}`, ""},
		{"empty", ``, ""},
		{"not-json", `{"type": `, ""},
		{"file-ref", `{"$ref": "file:///etc/hostname"}`, "file:///etc/hostname"},
		{"web-ref", `{"$ref": "https://example.invalid/s.json"}`, "https://example.invalid/s.json"},
		{"meta-web", `{"$schema": "https://example.invalid/meta.json"}`, "https://example.invalid/meta.json"},
	} {
		asked = nil
		_, err := f(x, core.ScorerSpec{Name: r.name, Type: core.ScorerJSONSchema, Schema: json.RawMessage(r.schema)})
		want := "scorer " + r.name + ": the schema does not compile: "
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("schema %s: error %v, want one starting %q", r.name, err, want)
		}
		if r.ref != "" && !slices.Contains(asked, r.ref) {
			t.Errorf("schema %s: the loader was asked for %q, want %s", r.name, asked, r.ref)
		}
		if r.ref == "" && len(asked) != 0 {
			t.Errorf("schema %s: the loader was asked for %q, want nothing", r.name, asked)
		}
	}
	// A schema that refers into itself compiles without the loader.
	asked = nil
	spec := core.ScorerSpec{Name: "self-ref", Type: core.ScorerJSONSchema, Schema: json.RawMessage(
		`{"$defs": {"n": {"type": "number"}}, "properties": {"total": {"$ref": "#/$defs/n"}}}`)}
	if _, err := f(x, spec); err != nil || len(asked) != 0 {
		t.Fatalf("self-ref: error %v, loader asked %q; want it to compile on its own", err, asked)
	}
	// bobr's loader refuses every URL.
	if _, err := (refuseURLs{}).Load("file:///etc/hostname"); err == nil {
		t.Fatal("the loader read a file")
	}
	var _ jsonschema.URLLoader = refuseURLs{}
}

func TestCodeScorersRegistered(t *testing.T) {
	for _, typ := range []string{core.ScorerExact, core.ScorerContains, core.ScorerJSONValid, core.ScorerJSONSchema,
		core.ScorerJSONFields, core.ScorerNumeric, core.ScorerLength} {
		if _, ok := scorerFor(typ); !ok {
			t.Errorf("scorer type %s has no factory", typ)
		}
		if !isCodeScorer(typ) {
			t.Errorf("scorer type %s is not a code scorer", typ)
		}
	}
}
