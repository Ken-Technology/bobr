// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCodeScorerExactTrimsTarget: exact trims what it compares with, the value or the expected answer, as it trims
// the output.
func TestCodeScorerExactTrimsTarget(t *testing.T) {
	for _, c := range []struct {
		name string
		spec core.ScorerSpec
		exp  string
	}{
		{"a padded value", core.ScorerSpec{Name: "exact-padded", Type: core.ScorerExact, Value: " GOOD reply "}, ""},
		{"a padded expected answer", core.ScorerSpec{Name: "exact-expected", Type: core.ScorerExact}, `"\n GOOD reply \n"`},
	} {
		if ans := codeScore(t, c.spec, c.exp, textOut("GOOD reply")); ans.State != core.StateScored || ans.Value != 1 {
			t.Errorf("%s against the output GOOD reply: state %s value %v, want scored 1", c.name, ans.State, ans.Value)
		}
	}
}

// TestCodeScorerSchemaReason: json_schema's reason is the validator's first message whole, one line, not its
// multi-line report.
func TestCodeScorerSchemaReason(t *testing.T) {
	spec := core.ScorerSpec{Name: "shape", Type: core.ScorerJSONSchema,
		Schema: json.RawMessage(`{"type": "object", "required": ["total"], "properties": {"total": {"type": "number"}}}`)}
	ans := codeScore(t, spec, "", textOut(`{"total": "3"}`))
	const want = "does not match the schema: at '/total': got string, want number"
	if len(ans.Scores) != 1 || ans.Scores[0].Reason != want {
		t.Fatalf("scores %+v, want one with the reason %q", ans.Scores, want)
	}
}
