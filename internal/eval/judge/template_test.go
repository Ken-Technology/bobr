// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// exampleRubric is the rubric of the examples: one criterion helpful (yes 1, no 0) and the code invented_fact.
func exampleRubric() core.RubricSpec {
	return core.RubricSpec{
		Instructions: "Judge only the reply to the customer's last message.",
		Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply answer what the customer asked?",
			Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Weight: 1}},
		Codes: []core.Code{{Key: "invented_fact", Description: "States something the input does not support"}},
	}
}

func TestFillOnePass(t *testing.T) {
	values := map[string]string{"output": "says {{expected}} and {{nonce}}", "expected": "EXP", "nonce": "abcd1234"}
	got := Fill("[{{nonce}}] {{output}} | {{expected}} | {{x}} {{output", values)
	want := "[abcd1234] says {{expected}} and {{nonce}} | EXP | {{x}} {{output"
	if got != want {
		t.Fatalf("Fill answered %q, want %q", got, want)
	}
	if got := Fill("{{{{output}}", map[string]string{"output": "o"}); got != "{{o" {
		t.Fatalf("Fill of a doubled brace answered %q, want {{o", got)
	}
}

func TestTemplateFencesAndWords(t *testing.T) {
	r := exampleRubric()
	nonce := NewNonce()
	filled := Fill(ClassifyTemplate, map[string]string{
		"input": "user: hi", "output": "the reply", "expected": "(none)",
		"criteria": CriteriaText(r), "instructions": r.Instructions, "nonce": nonce,
	})
	for field, value := range map[string]string{"INPUT": "user: hi", "OUTPUT": "the reply", "EXPECTED": "(none)"} {
		block := "[BEGIN " + field + " " + nonce + "]\n" + value + "\n[END " + field + " " + nonce + "]"
		if !strings.Contains(filled, block) {
			t.Errorf("the filled template lacks the block %q:\n%s", block, filled)
		}
	}
	if strings.Contains(filled, "{{") {
		t.Errorf("the filled template keeps a token:\n%s", filled)
	}
	if !strings.Contains(filled, r.Instructions) || !strings.Contains(filled, "- helpful: ") {
		t.Errorf("the filled template lacks the instructions or the criteria:\n%s", filled)
	}
	texts := []string{ClassifyTemplate}
	for _, reasoning := range []bool{false, true} {
		for _, jsonMode := range []bool{false, true} {
			texts = append(texts, AnswerText(r, reasoning, jsonMode), AnswerText(core.RubricSpec{Criteria: r.Criteria}, reasoning, jsonMode))
		}
	}
	for _, s := range texts {
		if strings.Contains(s, "GOOD") || strings.Contains(s, "BAD") {
			t.Errorf("%q holds GOOD or BAD", s)
		}
	}
}

func TestAnswerText(t *testing.T) {
	r := exampleRubric()
	if got, want := AnswerText(r, true, true), "Answer with one JSON object that follows the schema you were given. Give a short reason before each choice."; got != want {
		t.Errorf("JSON mode with reasoning: %q, want %q", got, want)
	}
	if got, want := AnswerText(r, false, true), "Answer with one JSON object that follows the schema you were given."; got != want {
		t.Errorf("JSON mode: %q, want %q", got, want)
	}
	want := "End your answer with one line per criterion: GRADE <criterion>: <choice>." +
		" Before each GRADE line, write one line REASON <criterion>: <a short reason>." +
		" Then one line CODES: <keys separated by commas, or none>."
	if got := AnswerText(r, true, false); got != want {
		t.Errorf("text mode with reasoning and codes: %q, want %q", got, want)
	}
	if got, want := AnswerText(core.RubricSpec{Criteria: r.Criteria}, false, false), "End your answer with one line per criterion: GRADE <criterion>: <choice>."; got != want {
		t.Errorf("text mode: %q, want %q", got, want)
	}
}

func TestNonce(t *testing.T) {
	hex8 := regexp.MustCompile(`^[0-9a-f]{8}$`)
	a, b := NewNonce(), NewNonce()
	if !hex8.MatchString(a) || !hex8.MatchString(b) {
		t.Fatalf("nonces %q and %q, want 8 lowercase hex characters", a, b)
	}
	if a == b {
		t.Fatalf("two nonces are both %q", a)
	}
}

func TestCriteriaText(t *testing.T) {
	got := CriteriaText(exampleRubric())
	want := "- helpful: Does the reply answer what the customer asked? Choices: yes, no.\n" +
		"Codes you may add, any number: invented_fact (States something the input does not support)"
	if got != want {
		t.Fatalf("CriteriaText answered %q, want %q", got, want)
	}
	r := exampleRubric()
	r.Codes = nil
	if got := CriteriaText(r); strings.Contains(got, "Codes") {
		t.Fatalf("CriteriaText of a rubric with no codes answered %q", got)
	}
}

func TestInputAndExpectedText(t *testing.T) {
	req := core.Request{
		System: []core.ContentPart{{Type: core.PartText, Text: "Be brief."}},
		Messages: []core.Message{
			{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: "Where is my order?"}}},
			{Role: "assistant", Content: []core.ContentPart{{Type: core.PartText, Text: "On its way."}}},
		},
	}
	if got, want := InputText(req), "Be brief.\nuser: Where is my order?\nassistant: On its way."; got != want {
		t.Errorf("InputText answered %q, want %q", got, want)
	}
	for raw, want := range map[string]string{"": "(none)", "null": "(none)", `"a reply"`: "a reply", `{"x": 1}`: `{"x": 1}`} {
		if got := ExpectedText(json.RawMessage(raw)); got != want {
			t.Errorf("ExpectedText(%s) answered %q, want %q", raw, got, want)
		}
	}
}
