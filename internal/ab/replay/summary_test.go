// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/replay"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/store"
)

func f64(v float64) *float64 { return &v }

// replayRow is the stored replay of phase 2 by run-1, started at at.
func replayRow(at time.Time) *core.ReplaySummary {
	return &core.ReplaySummary{RunID: "run-1", Dataset: "ab.draft-concise.p2-1764000000", StartedAt: at, Phase: 2}
}

// doneRun is run-1 done on draft-quality: concise against default, with a paired diff of -1 [-1, -1] over 7 cases.
func doneRun(t *testing.T) *core.EvalRun {
	t.Helper()
	var suite core.SuiteSpec
	if err := json.Unmarshal([]byte(suiteSpec), &suite); err != nil {
		t.Fatal(err)
	}
	var cands []core.Candidate
	for _, raw := range []string{"variant:default", "variant:concise"} {
		c, err := core.ParseCandidate(raw)
		if err != nil {
			t.Fatal(err)
		}
		cands = append(cands, c)
	}
	return &core.EvalRun{ID: "run-1", Project: "demo", Kind: core.RunKindRun, Suite: "draft-quality", Specs: core.RunSpecs{Suite: &suite},
		Dataset: "ab.draft-concise.p2-1764000000", Split: core.SplitAll, Repeats: 1, Candidates: cands, Baseline: "variant:default",
		Status: core.RunDone, Summary: &core.RunSummary{
			Candidates: []core.CandidateSummary{
				{Candidate: "variant:default", N: 10, Scored: 10, Passed: 10, Score: f64(1), Low: f64(0.72), High: f64(1), Generated: 10},
				{Candidate: "variant:concise", N: 10, Scored: 7, Errors: 3, Score: f64(0), Low: f64(0), High: f64(0.35), Generated: 7},
			},
			Diffs: []core.PairedDiff{{Candidate: "variant:concise", Baseline: "variant:default", N: 7, Diff: f64(-1), Low: f64(-1), High: f64(-1)}},
		}}
}

// summaryOf decodes a replay's Summary.
func summaryOf(t *testing.T, r *core.ReplaySummary) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Summary, &m); err != nil {
		t.Fatalf("summary %s: %v", r.Summary, err)
	}
	return m
}

// phase2 is the demo's phase 2 as Latest's callers pass it.
var phase2 = core.Phase{Number: 2, Start: t2}

func latest(t *testing.T, st *fakeStore) *core.ReplaySummary {
	t.Helper()
	r, err := replay.Latest(context.Background(), st, "demo", "draft-concise", phase2)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	return r
}

func TestLatestWithNoReplayIsNil(t *testing.T) {
	st := demoStore()
	if r := latest(t, st); r != nil {
		t.Fatalf("latest with no replay = %+v, want nil", r)
	}
	st.replayEr = store.ErrNotBuilt
	if r := latest(t, st); r != nil {
		t.Fatalf("latest with the store not built = %+v, want nil", r)
	}
	st.replayEr = errors.New("connection refused")
	if r, err := replay.Latest(context.Background(), st, "demo", "draft-concise", phase2); err == nil || r != nil {
		t.Fatalf("latest with a store error = %+v, %v; want the error", r, err)
	}
}

// TestLatestBeforeThePhase: a replay that started before the phase is one of an earlier experiment of the same name.
func TestLatestBeforeThePhase(t *testing.T) {
	st := demoStore()
	st.replay = replayRow(t2.Add(-time.Minute))
	st.runs["run-1"] = doneRun(t)
	if r := latest(t, st); r != nil {
		t.Fatalf("latest of a replay before phase 2's start = %+v, want nil", r)
	}
}

func TestLatestReadsTheRun(t *testing.T) {
	st := demoStore()
	st.replay = replayRow(now)
	st.runs["run-1"] = doneRun(t)
	r := latest(t, st)
	if r == nil || r.RunID != "run-1" || r.Dataset != "ab.draft-concise.p2-1764000000" || !r.StartedAt.Equal(now) || r.Phase != 2 {
		t.Fatalf("latest = %+v", r)
	}
	want := map[string]any{"status": "done", "diffs": []any{
		map[string]any{"variant": "concise", "diff": -1.0, "low": -1.0, "high": -1.0, "n": 7.0},
	}}
	if got := summaryOf(t, r); !reflect.DeepEqual(got, want) {
		t.Fatalf("summary %s, want %v", r.Summary, want)
	}
	gate, err := evalgate.Decide(context.Background(), st, st.runs["run-1"])
	if err != nil {
		t.Fatal(err)
	}
	wantGate, _ := json.Marshal(gate)
	if string(r.Gate) != string(wantGate) || gate.Answer == "" {
		t.Fatalf("gate %s, want %s", r.Gate, wantGate)
	}
	var decoded core.GateDecision
	if err := json.Unmarshal(r.Gate, &decoded); err != nil || decoded.Answer != gate.Answer {
		t.Fatalf("gate %s does not decode as a GateDecision: %v", r.Gate, err)
	}
}

func TestLatestWhileRunning(t *testing.T) {
	st := demoStore()
	st.replay = replayRow(now)
	run := doneRun(t)
	run.Status, run.Summary = core.RunRunning, nil
	st.runs["run-1"] = run
	r := latest(t, st)
	if r == nil || r.RunID != "run-1" || r.Gate != nil {
		t.Fatalf("latest = %+v, want run-1 with no gate", r)
	}
	if got := summaryOf(t, r); !reflect.DeepEqual(got, map[string]any{"status": "running"}) {
		t.Fatalf("summary %s, want status running and no diffs", r.Summary)
	}
}

func TestLatestWithAMissingRun(t *testing.T) {
	st := demoStore()
	st.replay = replayRow(now)
	r := latest(t, st)
	if r == nil || r.RunID != "run-1" || r.Gate != nil {
		t.Fatalf("latest = %+v, want run-1 with no gate", r)
	}
	if got := summaryOf(t, r); !reflect.DeepEqual(got, map[string]any{"status": "missing"}) {
		t.Fatalf("summary %s, want status missing", r.Summary)
	}
}

func TestLatestSaysChangedAtTheReplayTime(t *testing.T) {
	st := demoStore()
	st.runs["run-1"] = doneRun(t)
	// After the stop: no phase starts, but concise now runs another model.
	st.put(core.KindOperation, "support.draft", t4, opSpec(50, 50, "small-2"))

	st.replay = replayRow(t4.Add(time.Minute))
	if r := latest(t, st); !slices.Equal(r.Changed, []string{"concise"}) {
		t.Fatalf("a replay after the change: changed %v, want [concise]", r.Changed)
	}
	st.replay = replayRow(t4.Add(-time.Minute))
	if r := latest(t, st); len(r.Changed) != 0 {
		t.Fatalf("a replay before the change: changed %v, want none", r.Changed)
	}
}
