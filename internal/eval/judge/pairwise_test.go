// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestPairRubric(t *testing.T) {
	r := core.RubricSpec{
		Instructions: "Judge only the last reply.",
		Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply answer what was asked?",
			Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Weight: 2}},
		Codes: []core.Code{{Key: "invented_fact"}},
	}
	pr := PairRubric(r)
	if len(pr.Criteria) != 1 || len(pr.Codes) != 0 || pr.Instructions != r.Instructions {
		t.Fatalf("pair rubric %+v", pr)
	}
	c := pr.Criteria[0]
	if c.Name != "helpful" || c.Weight != 2 || c.Ordinal || c.Question != "Does the reply answer what was asked? Which reply does it better?" {
		t.Fatalf("criterion %+v", c)
	}
	want := []core.Choice{{Key: "a", Score: 1}, {Key: "b", Score: 0}, {Key: "tie", Score: 0.5}}
	if len(c.Choices) != len(want) {
		t.Fatalf("choices %+v, want %+v", c.Choices, want)
	}
	for i := range want {
		if c.Choices[i] != want[i] {
			t.Fatalf("choices %+v, want %+v", c.Choices, want)
		}
	}
	if len(r.Criteria[0].Choices) != 2 || len(r.Codes) != 1 {
		t.Fatal("PairRubric changed the rubric it was given")
	}
}

func TestPairwiseTemplate(t *testing.T) {
	if strings.Contains(PairwiseTemplate, "GOOD") || strings.Contains(PairwiseTemplate, "BAD") {
		t.Fatal("the pairwise template contains GOOD or BAD")
	}
	nonce := NewNonce()
	filled := Fill(PairwiseTemplate, map[string]string{
		"input": "user: hi", "output_a": "first reply", "output_b": "second reply", "expected": "(none)",
		"criteria": "- helpful: ...", "instructions": "Be fair.", "nonce": nonce,
	})
	if strings.Contains(filled, "{{") {
		t.Fatalf("a token is left in the filled template:\n%s", filled)
	}
	a := regexp.MustCompile(`\[BEGIN REPLY A ` + nonce + `\]\nfirst reply\n\[END REPLY A ` + nonce + `\]`).FindStringIndex(filled)
	b := regexp.MustCompile(`\[BEGIN REPLY B ` + nonce + `\]\nsecond reply\n\[END REPLY B ` + nonce + `\]`).FindStringIndex(filled)
	in := regexp.MustCompile(`\[BEGIN INPUT ` + nonce + `\]\nuser: hi\n\[END INPUT ` + nonce + `\]`).FindStringIndex(filled)
	if a == nil || b == nil || in == nil {
		t.Fatalf("an output is not inside its nonce markers:\n%s", filled)
	}
	if a[0] > b[0] {
		t.Fatal("reply B comes before reply A")
	}
}
