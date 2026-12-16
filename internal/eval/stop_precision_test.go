// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// precisionEnv: small-1 answers GOOD reply to every case of a 60-case dataset scored by one regex scorer.
func precisionEnv(t *testing.T) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(60)...)
	e.Suite(t, "smoke", "gold", goodRegex)
	return e
}

// precisionResults answers the run's results, every one checked to be scored (no skipped item).
func precisionResults(t *testing.T, e *evaltest.Env, runID string) []core.EvalResult {
	t.Helper()
	results, _, err := e.Srv.Store.ListResults(context.Background(), e.Srv.Project, core.EvalResultFilter{RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Status != core.ResultOK || r.Score == nil {
			t.Fatalf("result %s: status %s score %v, want every result scored", r.CaseID, r.Status, r.Score)
		}
	}
	return results
}

// Every item passes, so Wilson's half-width at 20 items (about 0.08) is under 0.2: the run stops early,
// done by precision, and the items not yet run are not run.
func TestPrecisionStopsEarly(t *testing.T) {
	e := precisionEnv(t)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll, Precision: 0.2})
	if run.StopPrecision != 0.2 {
		t.Fatalf("stop_precision %v, want 0.2", run.StopPrecision)
	}
	if run.Status != core.RunDone || run.StopReason != core.StopPrecision {
		t.Fatalf("status %s (%q), want done by precision", run.Status, run.StopReason)
	}
	if n := len(precisionResults(t, e, run.ID)); n < 20 || n >= 60 {
		t.Fatalf("%d results, want at least 20 and fewer than 60", n)
	}
	if cs := run.Summary.Candidates[0]; cs.Scored < 20 || cs.Low == nil || cs.High == nil || (*cs.High-*cs.Low)/2 > 0.2 {
		t.Fatalf("summary %+v, want at least 20 scored items and a half-width of at most 0.2", cs)
	}
}

func TestPrecisionNotSet(t *testing.T) {
	e := precisionEnv(t)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone || run.StopReason != "" {
		t.Fatalf("status %s (%q), want done with no stop reason", run.Status, run.StopReason)
	}
	if n := len(precisionResults(t, e, run.ID)); n != 60 {
		t.Fatalf("%d results, want 60", n)
	}
}
