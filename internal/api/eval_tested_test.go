// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestGetRunTested: GET /admin/v1/eval/runs/{id} says what the run tested: the operation, the dataset and its cases,
// the split, the bar, each check in words and each side.
func TestGetRunTested(t *testing.T) {
	e := rtEnv(t, 3)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK, `"tested":{`, `"says":"the answer matches \"^GOOD\""`)
	got := dsDecode[core.EvalRunDetail](t, body).Tested
	if got == nil {
		t.Fatal("the answer has no tested")
	}
	if got.Operation != "support.reply" || got.Dataset != "gold" || got.Split != core.SplitAll || got.Cases != 3 ||
		got.DatasetCases == nil || *got.DatasetCases != 3 || got.Repeats != 1 || got.ItemPass != 0.5 || got.DatasetAsOf == nil {
		t.Errorf("tested %+v", got)
	}
	if got.Gate == nil || got.Gate.Split != core.SplitHoldout || got.Gate.MinN != 20 {
		t.Errorf("gate %+v", got.Gate)
	}
	if len(got.Checks) != 1 || got.Checks[0].Name != "good" || got.Checks[0].Kind != core.CheckKindCode || !got.Checks[0].Counts {
		t.Errorf("checks %+v", got.Checks)
	}
	if len(got.Sides) != 2 || got.Sides[0].Candidate != "stable" || got.Sides[0].Role != core.SideBaseline ||
		got.Sides[1].Candidate != "variant:default" || got.Sides[1].Role != core.SideCandidate || got.Sides[1].Kind != core.CandidateVariant {
		t.Errorf("sides %+v", got.Sides)
	}
}
