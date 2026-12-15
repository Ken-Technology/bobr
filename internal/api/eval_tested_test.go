// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strings"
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

// TestGetRunTestedDeletedDataset: a run whose dataset was deleted since still answers what it tested, with no
// dataset_cases; the rest of the answer, and the run itself, are as before.
func TestGetRunTestedDeletedDataset(t *testing.T) {
	e := rtEnv(t, 3)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "variant:default"}})
	if _, err := e.Srv.Store.DeleteDataset(context.Background(), e.Srv.Project, "gold",
		core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}, false); err != nil {
		t.Fatal(err)
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK, `"tested":{`, `"status":"done"`)
	if strings.Contains(string(body), `"dataset_cases"`) {
		t.Errorf("a deleted dataset still answers dataset_cases: %s", body)
	}
	got := dsDecode[core.EvalRunDetail](t, body)
	if got.ID != run.ID || got.Tested == nil || got.Tested.Dataset != "gold" || got.Tested.Cases != 3 ||
		got.Tested.DatasetCases != nil || len(got.Tested.Checks) != 1 || len(got.Tested.Sides) != 2 {
		t.Errorf("a run of a deleted dataset: %+v", got.Tested)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/not-a-uuid", "")
	dsWant(t, "get an id that is not a UUID", resp, body, http.StatusNotFound)
}
