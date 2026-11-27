// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The code scorers: cheap, pure checks on the output's text (outputText). Each answers one score with
// a value of 0 or 1 (json_fields: a share) and a short reason, or unscored when it has nothing to
// compare with. A reason is stored sealed like every score reason and never logged: it may quote
// the output.

func init() {
	RegisterScorer(core.ScorerExact, codeFactory(exactCheck))
	RegisterScorer(core.ScorerContains, codeFactory(containsCheck))
	RegisterScorer(core.ScorerJSONValid, codeFactory(jsonValidCheck))
	RegisterScorer(core.ScorerJSONSchema, newJSONSchemaScorer)
	RegisterScorer(core.ScorerJSONFields, codeFactory(jsonFieldsCheck))
	RegisterScorer(core.ScorerNumeric, codeFactory(numericCheck))
	RegisterScorer(core.ScorerLength, codeFactory(lengthCheck))
}

// check is one code scorer's rule: from the output's text and the case it answers the value and the
// reason, with scored false when it cannot decide (the item is then unscored).
type check func(text string, c core.Case) (value float64, reason string, scored bool)

// codeScorer runs one check on an item's output.
type codeScorer struct {
	name  string
	check check
}

// codeFactory answers the factory of a code scorer whose check build makes from its suite entry.
func codeFactory(build func(spec core.ScorerSpec) check) ScorerFactory {
	return func(_ *Exec, spec core.ScorerSpec) (Scorer, error) {
		return codeScorer{name: spec.Name, check: build(spec)}, nil
	}
}

func (s codeScorer) Score(_ context.Context, _ *Exec, it *Item, out *core.Response) (Scored, error) {
	var c core.Case
	if it != nil {
		c = it.Case
	}
	value, reason, scored := s.check(outputText(out), c)
	sc := core.Score{Name: s.name, Source: core.ScoreSourceCode, State: core.StateUnscored, Reason: reason}
	if !scored {
		return Scored{State: core.StateUnscored, Scores: []core.Score{sc}}, nil
	}
	v := value
	sc.State, sc.Value = core.StateScored, &v
	return Scored{State: core.StateScored, Value: value, Scores: []core.Score{sc}}, nil
}

// target is what exact and contains compare with: the entry's value, else the case's expected answer.
// With neither, or an expected answer with no text, which every output contains, missing says why the
// item is unscored.
func target(spec core.ScorerSpec, c core.Case) (want, missing string) {
	if spec.Value != "" {
		return spec.Value, ""
	}
	want, ok := expectedText(c)
	switch {
	case !ok:
		return "", "no expected answer"
	case want == "":
		return "", "the expected answer is empty"
	}
	return want, ""
}

func exactCheck(spec core.ScorerSpec) check {
	return func(text string, c core.Case) (float64, string, bool) {
		want, missing := target(spec, c)
		if missing != "" {
			return 0, missing, false
		}
		if strings.TrimSpace(text) == strings.TrimSpace(want) {
			return 1, "matches", true
		}
		return 0, "no match", true
	}
}

func containsCheck(spec core.ScorerSpec) check {
	return func(text string, c core.Case) (float64, string, bool) {
		want, missing := target(spec, c)
		if missing != "" {
			return 0, missing, false
		}
		if strings.Contains(text, want) {
			return 1, "contains it", true
		}
		return 0, "does not contain it", true
	}
}

func jsonValidCheck(core.ScorerSpec) check {
	return func(text string, _ core.Case) (float64, string, bool) {
		if json.Valid([]byte(jsonText(text))) {
			return 1, "valid JSON", true
		}
		return 0, "not valid JSON", true
	}
}

// schemaLoader is the only way the schema compiler reaches a URL, and it refuses every one: a $ref or
// $schema to a file or a web address does not compile, so bobr never reads a file or the network
// for a schema. The metaschemas of the drafts are built into the module and need no loader.
var schemaLoader jsonschema.URLLoader = refuseURLs{}

// refuseURLs is a schema loader that loads nothing.
type refuseURLs struct{}

func (refuseURLs) Load(string) (any, error) {
	return nil, errors.New("a schema may not refer to a file or a web address")
}

// newJSONSchemaScorer compiles the entry's schema once per run, as draft 2020-12 when it names none.
func newJSONSchemaScorer(_ *Exec, spec core.ScorerSpec) (Scorer, error) {
	sch, err := compileSchema(spec)
	if err != nil {
		return nil, fmt.Errorf("scorer %s: the schema does not compile: %v", spec.Name, err)
	}
	return codeScorer{name: spec.Name, check: func(text string, _ core.Case) (float64, string, bool) {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(jsonText(text)))
		if err != nil {
			return 0, "not valid JSON", true
		}
		if err := sch.Validate(doc); err != nil {
			return 0, "does not match the schema: " + firstMessage(err), true
		}
		return 1, "matches the schema", true
	}}, nil
}

func compileSchema(spec core.ScorerSpec) (*jsonschema.Schema, error) {
	if len(bytes.TrimSpace(spec.Schema)) == 0 {
		return nil, errors.New("it is empty")
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(spec.Schema))
	if err != nil {
		return nil, fmt.Errorf("it is not valid JSON: %v", err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(schemaLoader)
	loc := "mem://scorer/" + url.PathEscape(spec.Name)
	if err := c.AddResource(loc, doc); err != nil {
		return nil, err
	}
	sch, err := c.Compile(loc)
	if se := (*jsonschema.SchemaValidationError)(nil); errors.As(err, &se) {
		return nil, fmt.Errorf("it does not follow its draft: %s", firstMessage(se.Err))
	}
	return sch, err
}

// firstMessage answers the validator's first message: its first innermost cause, such as
// "at '/total': got string, want number".
func firstMessage(err error) string {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err.Error()
	}
	for len(ve.Causes) > 0 {
		ve = ve.Causes[0]
	}
	return ve.Error()
}

func jsonFieldsCheck(spec core.ScorerSpec) check {
	return func(text string, c core.Case) (float64, string, bool) {
		exp, ok := expectedText(c)
		if !ok {
			return 0, "no expected answer", false
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(jsonText(exp)), &want); err != nil || want == nil {
			return 0, "the expected answer is not a JSON object", false
		}
		fields := spec.Fields
		if len(fields) == 0 {
			fields = slices.Sorted(maps.Keys(want))
		}
		if len(fields) == 0 {
			return 1, "no fields to compare", true
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(jsonText(text)), &got); err != nil || got == nil {
			return 0, "not a JSON object", true
		}
		var differ []string
		for _, f := range fields {
			w, inWant := want[f]
			g, inGot := got[f]
			if !inWant || !inGot || !reflect.DeepEqual(w, g) {
				differ = append(differ, f)
			}
		}
		match := len(fields) - len(differ)
		reason := fmt.Sprintf("%d of %d fields match", match, len(fields))
		if len(differ) > 0 {
			reason += "; differ: " + strings.Join(differ, ", ")
		}
		return float64(match) / float64(len(fields)), reason, true
	}
}

func numericCheck(spec core.ScorerSpec) check {
	return func(text string, _ core.Case) (float64, string, bool) {
		n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil || math.IsNaN(n) {
			return 0, "not a number", true
		}
		if reason := outside(n, spec); reason != "" {
			return 0, "the number is " + reason, true
		}
		return 1, "the number is in range", true
	}
}

func lengthCheck(spec core.ScorerSpec) check {
	return func(text string, _ core.Case) (float64, string, bool) {
		n := utf8.RuneCountInString(text)
		if reason := outside(float64(n), spec); reason != "" {
			return 0, fmt.Sprintf("length %d is %s", n, reason), true
		}
		return 1, fmt.Sprintf("length %d is in range", n), true
	}
}

// outside answers "below <min>" or "above <max>" when v is out of the entry's bounds (nil is no
// bound), else "".
func outside(v float64, spec core.ScorerSpec) string {
	switch {
	case spec.Min != nil && v < *spec.Min:
		return "below " + strconv.FormatFloat(*spec.Min, 'g', -1, 64)
	case spec.Max != nil && v > *spec.Max:
		return "above " + strconv.FormatFloat(*spec.Max, 'g', -1, 64)
	}
	return ""
}

// jsonText is the output's JSON text: text trimmed of white space and, when it is wrapped in a
// Markdown code fence (``` on both ends), what lies between the end of the first line and the last
// three backticks, trimmed again.
func jsonText(text string) string {
	t := strings.TrimSpace(text)
	if len(t) < 6 || !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") {
		return t
	}
	nl := strings.IndexByte(t, '\n')
	if nl < 0 || nl+1 > len(t)-3 {
		return t
	}
	return strings.TrimSpace(t[nl+1 : len(t)-3])
}

// expectedText is the text of the case's expected answer: a JSON string's text, a recorded answer's
// output text (outputText), and any other JSON value's JSON text. Expected that is not JSON is a
// plain string, answered as it is. ok is false when the case has no expected answer (none, or null).
func expectedText(c core.Case) (text string, ok bool) {
	raw := bytes.TrimSpace(c.Expected)
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	if !json.Valid(raw) {
		return string(c.Expected), true
	}
	switch raw[0] {
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s, true
		}
	case '{':
		if r := recordedAnswer(raw); r != nil {
			return outputText(r), true
		}
	}
	return string(raw), true
}

// recordedAnswer answers raw as a core.Response when it is one, as a case built from a captured call
// keeps it: an object with content or tool_calls and no key a Response does not have. Else nil.
func recordedAnswer(raw []byte) *core.Response {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil
	}
	if _, ok := keys["content"]; !ok {
		if _, ok := keys["tool_calls"]; !ok {
			return nil
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var r core.Response
	if err := d.Decode(&r); err != nil {
		return nil
	}
	return &r
}
