// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// caseIDsOf answers the case ids of a run's results, sorted, each once.
func caseIDsOf(results []core.EvalResult) []string {
	var ids []string
	for _, r := range results {
		if !slices.Contains(ids, r.CaseID) {
			ids = append(ids, r.CaseID)
		}
	}
	slices.Sort(ids)
	return ids
}

// TestStartRunReadsTheNamedDataset: a run started with dataset reads that dataset, not the suite's own, and
// records it as the run's dataset.
func TestStartRunReadsTheNamedDataset(t *testing.T) {
	e := smokeEnv(t, 4)
	e.Dataset(t, "replayed", "support.reply", evaltest.Case("r01", "[r01] other question"), evaltest.Case("r02", "[r02] other question"))
	run := e.Run(t, core.StartRun{Suite: "smoke", Dataset: "replayed", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone || run.Dataset != "replayed" {
		t.Fatalf("run: status %s, dataset %s; want done on replayed", run.Status, run.Dataset)
	}
	if got := caseIDsOf(e.Results(t, run.ID)); !slices.Equal(got, []string{"r01", "r02"}) {
		t.Fatalf("cases %v, want r01 and r02 from dataset replayed", got)
	}
}

// TestStartRunWithoutDatasetIsUnchanged: a request without dataset reads the suite's own dataset, as before.
func TestStartRunWithoutDatasetIsUnchanged(t *testing.T) {
	e := smokeEnv(t, 4)
	e.Dataset(t, "replayed", "support.reply", evaltest.Case("r01", "[r01] other question"))
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone || run.Dataset != "gold" {
		t.Fatalf("run: status %s, dataset %s; want done on gold", run.Status, run.Dataset)
	}
	if got := caseIDsOf(e.Results(t, run.ID)); !slices.Equal(got, []string{"c01", "c02", "c03", "c04"}) {
		t.Fatalf("cases %v, want c01 to c04 from the suite's dataset gold", got)
	}
}

// TestStartRunRefusesADataset: a missing named dataset, one on another operation, and a dataset on a run of another
// kind each answer 400 with their message, and write no run.
func TestStartRunRefusesADataset(t *testing.T) {
	e := smokeEnv(t, 2)
	e.Put(t, core.KindOperation, "support.other", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "elsewhere", "support.other", evaltest.Case("o01", "[o01] question"))
	for _, tc := range []struct {
		in   core.StartRun
		want string
	}{
		{core.StartRun{Suite: "smoke", Dataset: "nope", Candidates: []string{"variant:default"}}, "dataset nope does not exist"},
		{core.StartRun{Suite: "smoke", Dataset: "elsewhere", Candidates: []string{"variant:default"}},
			"dataset elsewhere is for operation support.other; suite smoke runs on support.reply"},
		{core.StartRun{Kind: core.RunKindBackfill, Suite: "smoke", Dataset: "gold", Candidates: []string{"variant:default"}},
			"dataset is only for a run of kind run"},
	} {
		body, _ := json.Marshal(tc.in)
		resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(body))
		var ans struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(out, &ans)
		if resp.StatusCode != http.StatusBadRequest || ans.Error.Code != "invalid" || ans.Error.Message != tc.want {
			t.Errorf("start %s: %d %s, want 400 invalid %q", body, resp.StatusCode, out, tc.want)
		}
	}
	runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{})
	if err != nil || len(runs) != 0 {
		t.Fatalf("%d runs written (%v), want none", len(runs), err)
	}
}
