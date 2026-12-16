// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestDemoJudgeRulesGiveReasons: every answer of the demo's judge model carries a choice and a reason that ParseText
// reads, so each demo verdict says why. The rubric is examples/demo/triage-suite.yaml's triage-label.
func TestDemoJudgeRulesGiveReasons(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "demo", "fake-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rules []struct {
		Model    string `json:"model"`
		Contains string `json:"contains"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatal(err)
	}
	rubric := core.RubricSpec{Criteria: []core.Criterion{{Name: "correct", Question: "Is this label the right one for the ticket?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}}
	n := 0
	for _, r := range rules {
		if r.Model != "judge-1" {
			continue
		}
		n++
		if v := ParseText(rubric, r.Text); v.Choices["correct"] == "" || v.Reasons["correct"] == "" || len(v.Missing) > 0 {
			t.Errorf("judge-1 on %q: %+v, want a choice and a reason for correct", r.Contains, v)
		}
	}
	if n != 60 {
		t.Errorf("%d judge-1 rules, want 60, one per ticket", n)
	}
}
