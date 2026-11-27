// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// moveEnv is evaltest's env with model small-2, which answers BAD reply on [q09], [q25], [q27] and [q28]
// and GOOD reply otherwise, as small-1 always does, each answer after delay; dataset gold of 40 cases (6
// held out); and suite support-quality, the default suite of support.reply, a required regex ^GOOD with
// the gate {min_n: 6, min: 0.5} and cap capUSD. Rules in first win.
func moveEnv(t *testing.T, delay time.Duration, capUSD float64, first ...fakevendor.Rule) (*evaltest.Env, *eval.Service) {
	t.Helper()
	e := evaltest.Start(t)
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	reply := func(text string) fakevendor.Reply { return fakevendor.Reply{Text: text, Delay: delay} }
	rules := first
	for _, q := range []string{"[q09]", "[q25]", "[q27]", "[q28]"} {
		rules = append(rules, fakevendor.Rule{Model: "small-2", Contains: q, Reply: reply("BAD reply")})
	}
	rules = append(rules, fakevendor.Rule{Model: "small-2", Reply: reply("GOOD reply")}, fakevendor.Rule{Model: "small-1", Reply: reply("GOOD reply")})
	e.Rules(rules...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(40)...)
	e.Put(t, core.KindSuite, "support-quality", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Default: true, CapUSD: capUSD,
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: 6, Min: new(0.5)}})
	return e, e.Srv.Parts.Evals.(*eval.Service)
}

func TestMoveEvaluatorHasTestSet(t *testing.T) {
	e, svc := moveEnv(t, 0, 0)
	ctx := context.Background()
	e.Put(t, core.KindOperation, "support.other", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Suite(t, "other-smoke", "gold", goodRegex) // on support.reply, not default
	for op, want := range map[string]bool{"support.reply": true, "support.other": false} {
		got, err := svc.HasTestSet(ctx, e.Srv.Project, op)
		if err != nil || got != want {
			t.Errorf("HasTestSet(%s) = %v %v, want %v", op, got, err, want)
		}
	}
}

func TestMoveEvaluatorFakeFamilyMove(t *testing.T) {
	// One slow answer keeps the run going while Result is first read.
	e, svc := moveEnv(t, 5*time.Millisecond, 0,
		fakevendor.Rule{Model: "small-2", Contains: "[q40]", Reply: fakevendor.Reply{Text: "GOOD reply", Delay: time.Second}})
	ctx := context.Background()
	res, err := svc.Compare(ctx, core.CompareRequest{Project: e.Srv.Project, Operation: "support.reply", From: "small-1", To: "small-2",
		Family: "acme/small", MoveID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID == "" || res.Done || res.Operation != "support.reply" || res.Cases != 6 || res.CapUSD != 5 ||
		res.From.Model != "small-1" || res.To.Model != "small-2" {
		t.Fatalf("Compare answered %+v", res)
	}
	run, err := e.Srv.Store.GetEvalRun(ctx, e.Srv.Project, res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.CreatedBy != "evals" || run.CreatedByKind != "key" || run.Baseline != "model:small-1" || len(run.Candidates) != 2 ||
		run.Candidates[1].Raw != "model:small-2" || run.Split != core.SplitHoldout || run.Suite != "support-quality" {
		t.Fatalf("the run: by %s (%s), baseline %s, candidates %+v, split %s, suite %s", run.CreatedBy, run.CreatedByKind,
			run.Baseline, run.Candidates, run.Split, run.Suite)
	}
	if got, err := svc.Result(ctx, e.Srv.Project, res.ID); err != nil || got.Done || got.Gate != "" {
		t.Fatalf("Result while running: %+v %v, want not done", got, err)
	}

	done := e.Wait(t, res.ID)
	got, err := svc.Result(ctx, e.Srv.Project, res.ID)
	if err != nil {
		t.Fatal(err)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.001 }
	switch {
	case !got.Done || got.Error != "" || got.Gate != core.GateRegression:
		t.Fatalf("Result after the run: %+v, want done with the answer regression", got)
	case got.From.Model != "small-1" || !near(got.From.Score, 1) || got.From.ScoreLow <= 0 || got.From.ScoreHigh != 1:
		t.Fatalf("from: %+v, want small-1 at 1.000 with an interval", got.From)
	case got.To.Model != "small-2" || !near(got.To.Score, 2.0/6) || got.To.ScoreLow <= 0 || got.To.ScoreHigh <= got.To.Score:
		t.Fatalf("to: %+v, want small-2 at 0.333 with an interval", got.To)
	case got.From.CostPerCallUSD <= 0 || got.To.CostPerCallUSD <= 0:
		t.Fatalf("costs per call %v and %v, want both above 0", got.From.CostPerCallUSD, got.To.CostPerCallUSD)
	case got.From.P50LatencyMS < 5 || got.To.P50LatencyMS < 5:
		t.Fatalf("p50 latencies %d and %d ms, want at least the fake's 5 ms", got.From.P50LatencyMS, got.To.P50LatencyMS)
	case got.SpendUSD <= 0 || got.SpendUSD != done.SpentUSD || got.Cases != 6 || got.CapUSD != done.CapUSD:
		t.Fatalf("spend %v of the run's %v, cases %d, cap %v", got.SpendUSD, done.SpentUSD, got.Cases, got.CapUSD)
	}

	// A failure's own text can name a held-out case: Error never carries it.
	done.Status, done.StopReason = core.RunFailed, "case c09: case.input does not open"
	if err := e.Srv.Store.UpdateRun(ctx, done, core.RunDone); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Result(ctx, e.Srv.Project, res.ID); err != nil || !got.Done || got.Error != "the run failed" {
		t.Fatalf("Result of a failed run: %+v %v, want done with the error %q", got, err, "the run failed")
	}
}

func TestMoveEvaluatorCap(t *testing.T) {
	e, svc := moveEnv(t, 0, 3)
	ctx := context.Background()
	compare := func(maxCap, want float64) {
		t.Helper()
		res, err := svc.Compare(ctx, core.CompareRequest{Project: e.Srv.Project, Operation: "support.reply", From: "small-1", To: "small-2",
			MaxCapUSD: maxCap})
		if err != nil {
			t.Fatal(err)
		}
		run := e.Wait(t, res.ID)
		if run.CapUSD != want || res.CapUSD != want {
			t.Errorf("MaxCapUSD %v: the run's cap %v, the answer's %v, want %v", maxCap, run.CapUSD, res.CapUSD, want)
		}
	}
	compare(1, 1) // the request's
	compare(0, 3) // the suite's
	e.Put(t, core.KindSettings, "project", core.SettingsSpec{Tests: &core.TestSettings{RunCapUSD: 2}})
	compare(0, 2) // tests.run_cap_usd
	compare(4, 2)

	// An operation with no default suite has nothing to compare on.
	if _, err := svc.Compare(ctx, core.CompareRequest{Project: e.Srv.Project, Operation: "support.other", From: "small-1", To: "small-2"}); err == nil {
		t.Error("Compare on an operation with no default suite answered no error")
	}
}
