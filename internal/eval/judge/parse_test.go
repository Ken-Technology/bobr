// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

type schemaProp struct {
	Type                 string                `json:"type"`
	Properties           map[string]schemaProp `json:"properties"`
	Required             []string              `json:"required"`
	AdditionalProperties *bool                 `json:"additionalProperties"`
	Enum                 []string              `json:"enum"`
	Items                *schemaProp           `json:"items"`
}

func decodeSchema(t *testing.T, raw json.RawMessage) schemaProp {
	t.Helper()
	var s schemaProp
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("the schema does not decode: %v: %s", err, raw)
	}
	return s
}

func TestSchema(t *testing.T) {
	r := exampleRubric()
	s := decodeSchema(t, Schema(r, true))
	if s.Type != "object" || s.AdditionalProperties == nil || *s.AdditionalProperties {
		t.Fatalf("the schema %+v is not a closed object", s)
	}
	if got := slices.Sorted(slices.Values(s.Required)); !reflect.DeepEqual(got, []string{"codes", "helpful"}) {
		t.Fatalf("required %v, want codes and helpful", s.Required)
	}
	if len(s.Properties) != 2 {
		t.Fatalf("properties %v, want helpful and codes", s.Properties)
	}
	h := s.Properties["helpful"]
	if h.Type != "object" || h.AdditionalProperties == nil || *h.AdditionalProperties {
		t.Fatalf("helpful %+v is not a closed object", h)
	}
	if got := h.Properties["choice"]; got.Type != "string" || !reflect.DeepEqual(got.Enum, []string{"yes", "no"}) {
		t.Fatalf("helpful's choice %+v, want an enum of yes and no", got)
	}
	if got := h.Properties["reason"]; got.Type != "string" {
		t.Fatalf("helpful's reason %+v, want a string with reasoning", got)
	}
	if got := slices.Sorted(slices.Values(h.Required)); !reflect.DeepEqual(got, []string{"choice", "reason"}) {
		t.Fatalf("helpful requires %v, want choice and reason", h.Required)
	}
	codes := s.Properties["codes"]
	if codes.Type != "array" || codes.Items == nil || !reflect.DeepEqual(codes.Items.Enum, []string{"invented_fact"}) {
		t.Fatalf("codes %+v, want an array of the code keys", codes)
	}

	r.Codes = nil
	s = decodeSchema(t, Schema(r, false))
	h = s.Properties["helpful"]
	if _, ok := h.Properties["reason"]; ok || !reflect.DeepEqual(h.Required, []string{"choice"}) {
		t.Fatalf("helpful without reasoning %+v, want no reason", h)
	}
	if _, ok := s.Properties["codes"]; ok || !reflect.DeepEqual(s.Required, []string{"helpful"}) {
		t.Fatalf("a rubric with no codes has the schema %+v", s)
	}
}

// twoCriteria is the example rubric with a second criterion, tone.
func twoCriteria() core.RubricSpec {
	r := exampleRubric()
	r.Criteria = append(r.Criteria, core.Criterion{Name: "tone", Question: "Is the tone kind?",
		Choices: []core.Choice{{Key: "Kind", Score: 1}, {Key: "rude", Score: 0}}})
	return r
}

func TestParseJSON(t *testing.T) {
	r := twoCriteria()
	v, ok := ParseJSON(r, `{"helpful": {"reason": "answers it", "choice": "yes"}, "tone": {"choice": " kind "}, "codes": ["invented_fact", "made_up", "invented_fact"]}`)
	if !ok {
		t.Fatal("a good answer is not ok")
	}
	if !reflect.DeepEqual(v.Choices, map[string]string{"helpful": "yes", "tone": "Kind"}) || len(v.Missing) != 0 {
		t.Fatalf("choices %v missing %v", v.Choices, v.Missing)
	}
	if v.Reasons["helpful"] != "answers it" || !reflect.DeepEqual(v.Codes, []string{"invented_fact"}) {
		t.Fatalf("reasons %v codes %v", v.Reasons, v.Codes)
	}

	v, ok = ParseJSON(r, `{"helpful": {"choice": "Yes"}, "tone": {"choice": "maybe"}}`)
	if !ok || v.Choices["helpful"] != "yes" || !reflect.DeepEqual(v.Missing, []string{"tone"}) || v.Codes != nil {
		t.Fatalf("Yes and maybe: ok %v choices %v missing %v codes %v", ok, v.Choices, v.Missing, v.Codes)
	}

	v, ok = ParseJSON(r, `{"helpful": "yes"}`)
	if !ok || !reflect.DeepEqual(v.Missing, []string{"helpful", "tone"}) {
		t.Fatalf("an answer of the wrong shape: ok %v missing %v", ok, v.Missing)
	}

	for _, text := range []string{"not json", `["yes"]`, `"yes"`, "null", `{"helpful": {"choice": "yes"}} extra`} {
		if _, ok := ParseJSON(r, text); ok {
			t.Errorf("%q is ok", text)
		}
	}

	for _, text := range []string{
		"```json\n{\"helpful\": {\"choice\": \"no\"}, \"tone\": {\"choice\": \"rude\"}}\n```",
		"  ```{\"helpful\": {\"choice\": \"no\"}, \"tone\": {\"choice\": \"rude\"}}```\n",
	} {
		v, ok = ParseJSON(r, text)
		if !ok || v.Choices["helpful"] != "no" || v.Choices["tone"] != "rude" {
			t.Errorf("the fenced object %q: ok %v choices %v", text, ok, v.Choices)
		}
	}
}

func TestParseText(t *testing.T) {
	r := twoCriteria()
	v := ParseText(r, "REASON helpful: first look\nGRADE helpful: no\nsome thought\nREASON helpful: on reflection it answers\n  GRADE helpful: yes  \ngrade TONE: KIND")
	if !reflect.DeepEqual(v.Choices, map[string]string{"helpful": "yes", "tone": "Kind"}) || len(v.Missing) != 0 {
		t.Fatalf("choices %v missing %v", v.Choices, v.Missing)
	}
	if v.Reasons["helpful"] != "on reflection it answers" {
		t.Fatalf("reasons %v, want the last", v.Reasons)
	}

	v = ParseText(r, "grade HELPFUL: no")
	if v.Choices["helpful"] != "no" || !reflect.DeepEqual(v.Missing, []string{"tone"}) {
		t.Fatalf("grade HELPFUL: choices %v missing %v", v.Choices, v.Missing)
	}

	v = ParseText(r, "I think it is fine.")
	if !reflect.DeepEqual(v.Missing, []string{"helpful", "tone"}) || len(v.Choices) != 0 {
		t.Fatalf("no GRADE line: choices %v missing %v", v.Choices, v.Missing)
	}

	v = ParseText(r, "GRADE helpful: yes\nGRADE helpful: maybe\nGRADE tone: maybe")
	if v.Choices["helpful"] != "yes" || !reflect.DeepEqual(v.Missing, []string{"tone"}) {
		t.Fatalf("a later maybe: choices %v missing %v", v.Choices, v.Missing)
	}

	v = ParseText(r, "GRADE helpful: yes\nCODES: invented_fact, unknown")
	if !reflect.DeepEqual(v.Codes, []string{"invented_fact"}) {
		t.Fatalf("CODES: invented_fact answered %v", v.Codes)
	}
	v = ParseText(r, "CODES: invented_fact\nGRADE helpful: yes\ncodes: none")
	if len(v.Codes) != 0 {
		t.Fatalf("CODES: none answered %v", v.Codes)
	}
}
