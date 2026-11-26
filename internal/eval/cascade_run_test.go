// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func TestCascadeRunRecordsDecidedBy(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(
		fakevendor.Rule{Model: "small-1", Contains: "[q02]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "small-1", Contains: "[q03]", Reply: fakevendor.Reply{Text: "GOOD, here is the reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(3)...)
	short := 15.0
	e.Suite(t, "cascade", "gold",
		core.ScorerSpec{Name: "starts-good", Type: core.ScorerRegex, Pattern: "^GOOD", Required: true},
		core.ScorerSpec{Name: "exact-good", Type: core.ScorerExact, Value: "GOOD reply", Sufficient: true},
		core.ScorerSpec{Name: "has-reply", Type: core.ScorerContains, Value: "reply", Weight: 3},
		core.ScorerSpec{Name: "short", Type: core.ScorerLength, Max: &short},
	)
	run := e.Run(t, core.StartRun{Suite: "cascade", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	want := map[string]struct {
		score     float64
		decidedBy string
		scores    []string
	}{
		"c01": {1, "exact-good", []string{"starts-good", "exact-good"}},
		"c02": {0, "starts-good", []string{"starts-good"}},
		"c03": {0.75, "short", []string{"starts-good", "exact-good", "has-reply", "short"}},
	}
	results := e.Results(t, run.ID)
	if len(results) != len(want) {
		t.Fatalf("%d results, want %d", len(results), len(want))
	}
	for _, r := range results {
		w, ok := want[r.CaseID]
		if !ok {
			t.Fatalf("a result for case %s", r.CaseID)
		}
		if r.State != core.StateScored || r.Score == nil || *r.Score != w.score || r.DecidedBy != w.decidedBy {
			t.Errorf("case %s: state %s score %v decided by %q, want %v by %q", r.CaseID, r.State, r.Score, r.DecidedBy, w.score, w.decidedBy)
		}
		// Every scorer here is a code scorer: the code score is the score.
		if r.CodeScore == nil || *r.CodeScore != w.score {
			t.Errorf("case %s: code score %v, want %v", r.CaseID, r.CodeScore, w.score)
		}
		var names []string
		for _, s := range r.Scores {
			names = append(names, s.Name)
			if s.Source != core.ScoreSourceCode || s.State != core.StateScored || s.Value == nil || s.Reason == "" {
				t.Errorf("case %s: score %+v, want a scored code score with a reason", r.CaseID, s)
			}
		}
		slices.Sort(names)
		wantNames := slices.Sorted(slices.Values(w.scores))
		if !slices.Equal(names, wantNames) {
			t.Errorf("case %s: scores %v, want %v", r.CaseID, names, wantNames)
		}
	}
}
