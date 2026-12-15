// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestStartRunDryRun: POST /admin/v1/eval/runs?dry_run=true answers what the run would be and starts nothing.
func TestStartRunDryRun(t *testing.T) {
	e := rtEnv(t, 3)
	counters := func() int {
		t.Helper()
		var n int
		if err := e.Srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM test_spend_runs WHERE project = $1`,
			e.Srv.Project).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true",
		`{"suite":"smoke","candidates":["stable","variant:default"],"repeats":2}`)
	dsWant(t, "preview", resp, body, http.StatusOK, `"items":12`, `"run":{"id":""`)
	pv := dsDecode[core.EvalRunPreview](t, body)
	if pv.Tested.Cases != 3 || pv.Run.Repeats != 2 || len(pv.Run.Candidates) != 2 || pv.Run.CapUSD <= 0 {
		t.Fatalf("preview %+v, want 3 cases, 2 repeats, 2 candidates and a cap", pv)
	}
	if ran := pv.Run.Candidates[0].Ran; ran == nil || ran.Model != "small-1" {
		t.Fatalf("preview's stable ran %+v, want small-1", ran)
	}
	if len(pv.Tested.Checks) != 1 || len(pv.Tested.Sides) != 2 {
		t.Errorf("preview tested %+v, want suite smoke's one check and two sides", pv.Tested)
	}
	if pv.Run.Status != core.RunRunning || pv.Tested.DatasetCases == nil || *pv.Tested.DatasetCases != 3 {
		t.Errorf("preview status %s, dataset cases %v, want running and 3", pv.Run.Status, pv.Tested.DatasetCases)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs", "")
	dsWant(t, "list", resp, body, http.StatusOK)
	if runs := dsDecode[rtRuns](t, body).Runs; len(runs) != 0 {
		t.Fatalf("a preview wrote %d runs", len(runs))
	}
	if n := counters(); n != 0 {
		t.Fatalf("a preview opened %d test spend counters", n)
	}

	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"smoke","candidates":["stable"],"sample":2}`)
	dsWant(t, "sample", resp, body, http.StatusOK, `"items":2`)
	if pv := dsDecode[core.EvalRunPreview](t, body); pv.Tested.Cases != 2 {
		t.Errorf("sample 2: %d cases, want 2", pv.Tested.Cases)
	}

	// A backfill scores calls: its suite names dataset gold, which it does not read.
	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true",
		`{"kind":"backfill","suite":"smoke","candidates":["recorded"],"calls":{"since":"`+since+`"}}`)
	dsWant(t, "backfill", resp, body, http.StatusOK, `"items":0`)
	if pv := dsDecode[core.EvalRunPreview](t, body); pv.Tested.Cases != 0 || pv.Run.Kind != core.RunKindBackfill {
		t.Errorf("a backfill's preview: kind %s, %d cases, want backfill and 0", pv.Run.Kind, pv.Tested.Cases)
	}

	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"nope","candidates":["stable"]}`)
	dsWant(t, "a missing suite", resp, body, http.StatusBadRequest, "suite nope does not exist")
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=maybe", `{"suite":"smoke","candidates":["stable"]}`)
	dsWant(t, "a bad dry_run", resp, body, http.StatusBadRequest, "dry_run must be true or false")

	// Without dry_run, or with false, the route starts the run as before.
	resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=false", `{"suite":"smoke","candidates":["stable"]}`)
	dsWant(t, "start", resp, body, http.StatusCreated, `"status":"running"`)
	e.Wait(t, dsDecode[core.EvalRun](t, body).ID)
	if n := counters(); n != 1 {
		t.Fatalf("a start opened %d test spend counters, want 1", n)
	}
}

// TestStartRunDryRunCountsWhatAStartScores: on each split, a preview's cases are the cases a start of the same request
// then scores, and its items are those cases times its candidates times its repeats.
func TestStartRunDryRunCountsWhatAStartScores(t *testing.T) {
	const n = 10 // c09 is the one holdout case (core.CaseSplit)
	e := rtEnv(t, n)
	total := 0
	for _, split := range []string{core.SplitDev, core.SplitHoldout} {
		req := `{"suite":"smoke","candidates":["stable","variant:default"],"split":"` + split + `"}`
		resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", req)
		dsWant(t, split+" preview", resp, body, http.StatusOK)
		pv := dsDecode[core.EvalRunPreview](t, body)
		if pv.Run.Split != split || pv.Items != pv.Tested.Cases*2*pv.Run.Repeats {
			t.Errorf("%s preview: split %s, %d items for %d cases x 2 x %d", split, pv.Run.Split, pv.Items, pv.Tested.Cases, pv.Run.Repeats)
		}
		if pv.Tested.Cases == 0 || pv.Tested.Cases == n {
			t.Fatalf("%s preview: %d of %d cases; the test needs cases on both splits", split, pv.Tested.Cases, n)
		}
		total += pv.Tested.Cases

		resp, body = e.Srv.Do(t, "POST", "/admin/v1/eval/runs", req)
		dsWant(t, split+" start", resp, body, http.StatusCreated)
		id := dsDecode[core.EvalRun](t, body).ID
		e.Wait(t, id)
		resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+id, "")
		dsWant(t, split+" run", resp, body, http.StatusOK)
		if got := dsDecode[core.EvalRunDetail](t, body); got.Tested == nil || got.Tested.Cases != pv.Tested.Cases {
			t.Errorf("%s: the preview counted %d cases, the start scored %+v", split, pv.Tested.Cases, got.Tested)
		}
	}
	if total != n {
		t.Errorf("the dev and holdout previews counted %d cases, want the dataset's %d", total, n)
	}
}
