// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The quality floor (floor.go): suites and runs written straight into the test store, then Clears asked directly.

const (
	floorSuite = "reply-quality"
	floorOp    = "support.reply"
)

// floorSuiteSpec is the suite the tests write: floorOp on dataset support-gold, one regex scorer (and, with judge, a
// judge scorer whose judge has no calibration), the given floor and gate min_n 20.
func floorSuiteSpec(op string, floor float64, judge bool) core.SuiteSpec {
	s := core.SuiteSpec{Operation: op, Dataset: "support-gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: 20}, Floor: floor}
	if judge {
		s.Scorers = append(s.Scorers, core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	}
	return s
}

// floorPutSuite writes suite name with the admin key.
func floorPutSuite(t *testing.T, srv *servertest.Server, name string, spec core.SuiteSpec) {
	t.Helper()
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/suite/"+url.PathEscape(name), `{"spec":`+string(b)+`}`, core.HeaderReason, "setup")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put suite %s: %d %s", name, resp.StatusCode, body)
	}
}

// floorSetup starts a server with suite floorSuite on floorOp at floor.
func floorSetup(t *testing.T, floor float64) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	floorPutSuite(t, srv, floorSuite, floorSuiteSpec(floorOp, floor, false))
	return srv
}

// floorNums is a candidate's numbers: n items, errors of them generation errors and the rest scored, with the score
// and the code score both at score [lo, hi].
func floorNums(n, errs int, score, lo, hi float64) core.CandidateSummary {
	f := func(v float64) *float64 { return &v }
	return core.CandidateSummary{N: n, Scored: n - errs, CodeScored: n - errs, Errors: errs, Generated: n - errs,
		Score: f(score), Low: f(lo), High: f(hi), Interval: "wilson", CodeScore: f(score), CodeLow: f(lo), CodeHigh: f(hi)}
}

// floorClearing is 25 items all passing: 1.0 [0.867, 1.0] (Wilson), no errors.
func floorClearing() core.CandidateSummary { return floorNums(25, 0, 1, 0.867, 1) }

// floorRun is a run floorSeed writes. Zero values: candidate model:tiny-1 against the baseline stable, executor
// server, status done, kind run, split holdout, the suite floorSuiteSpec(floorOp, 0.8, judge) copied.
type floorRun struct {
	candidate, executor, status, kind, split string
	judge                                    bool
	nums                                     core.CandidateSummary // the candidate's numbers; Candidate is filled in
}

// floorSeed writes the run into the store and answers it.
func floorSeed(t *testing.T, srv *servertest.Server, r floorRun) *core.EvalRun {
	t.Helper()
	cand, err := core.ParseCandidate(promoOr(r.candidate, "model:tiny-1"))
	if err != nil {
		t.Fatal(err)
	}
	suite := floorSuiteSpec(floorOp, 0.8, r.judge)
	base, nums := floorClearing(), r.nums
	base.Candidate, nums.Candidate = core.CandidateStable, cand.Raw
	now := time.Now().UTC()
	run := &core.EvalRun{ID: core.NewID(), Project: srv.Project, Kind: promoOr(r.kind, core.RunKindRun), Suite: floorSuite,
		Specs: core.RunSpecs{Suite: &suite}, Dataset: "support-gold", Split: promoOr(r.split, core.SplitHoldout), Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: core.CandidateStable}, cand}, Baseline: core.CandidateStable,
		Executor: promoOr(r.executor, core.ExecutorServer), Status: promoOr(r.status, core.RunDone), CapUSD: 1,
		Summary:   &core.RunSummary{Candidates: []core.CandidateSummary{base, nums}},
		CreatedBy: "admin", CreatedByKind: "key", FinishedAt: &now}
	if r.judge {
		run.Specs.Judges = map[string]core.RunJudge{"helpful": {Version: 1, RubricVersion: 1}}
	}
	if run.Status == core.RunStopped {
		run.StopReason = core.StopRequested
	}
	if err := srv.Store.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return run
}

// floorAsk answers qf's Clears for model on floorOp in srv's project, failing the test on an error.
func floorAsk(t *testing.T, qf core.QualityFloor, srv *servertest.Server, model string) bool {
	t.Helper()
	ok, err := qf.Clears(context.Background(), srv.Project, floorOp, model)
	if err != nil {
		t.Fatalf("Clears %s: %v", model, err)
	}
	return ok
}

func TestFloorNoSuiteClears(t *testing.T) {
	srv := servertest.Start(t)
	qf := eval.QualityFloor(srv.Store)
	if !floorAsk(t, qf, srv, "tiny-1") {
		t.Error("with no suite, tiny-1 does not clear")
	}
	// A suite with a floor on another operation sets none on this one.
	floorPutSuite(t, srv, "promo-quality", floorSuiteSpec("support.promo", 0.8, false))
	if !floorAsk(t, qf, srv, "tiny-1") {
		t.Error("with a floor only on another operation, tiny-1 does not clear")
	}
}

func TestFloorZeroFloorClears(t *testing.T) {
	srv := floorSetup(t, 0)
	if !floorAsk(t, eval.QualityFloor(srv.Store), srv, "tiny-1") {
		t.Error("a suite with floor 0 sets no floor, but tiny-1 with no run does not clear")
	}
}

func TestFloorRunClears(t *testing.T) {
	srv := floorSetup(t, 0.8)
	floorSeed(t, srv, floorRun{nums: floorClearing()})
	qf := eval.QualityFloor(srv.Store)
	if !floorAsk(t, qf, srv, "tiny-1") {
		t.Error("tiny-1 at 1.0 [0.867, 1.0] on 25 does not clear floor 0.8")
	}
	if floorAsk(t, qf, srv, "tiny-2") {
		t.Error("tiny-2 with no run clears")
	}
}

func TestFloorLowerBoundDecides(t *testing.T) {
	srv := floorSetup(t, 0.8)
	// 22 of 25 (Wilson): the point estimate clears 0.8, the lower bound does not.
	floorSeed(t, srv, floorRun{nums: floorNums(25, 0, 0.88, 0.700, 0.958)})
	if floorAsk(t, eval.QualityFloor(srv.Store), srv, "tiny-1") {
		t.Error("0.88 [0.700, 0.958] clears floor 0.8 on its point estimate")
	}
}

func TestFloorTooFewCases(t *testing.T) {
	srv := floorSetup(t, 0.8)
	floorSeed(t, srv, floorRun{nums: floorNums(19, 0, 1, 0.832, 1)})
	if floorAsk(t, eval.QualityFloor(srv.Store), srv, "tiny-1") {
		t.Error("19 scored items, fewer than min_n 20, clear")
	}
}

func TestFloorTooManyErrors(t *testing.T) {
	srv := floorSetup(t, 0.8)
	floorSeed(t, srv, floorRun{nums: floorNums(30, 5, 1, 0.867, 1)})
	if floorAsk(t, eval.QualityFloor(srv.Store), srv, "tiny-1") {
		t.Error("5 errors of 30 items, above max_errors 0.1, clear")
	}
}

func TestFloorNewestRunDecides(t *testing.T) {
	srv := floorSetup(t, 0.8)
	failing := floorNums(25, 0, 0.6, 0.407, 0.766)
	// tiny-1: an older clearing run, then a newer failing one. tiny-2: the other way round.
	floorSeed(t, srv, floorRun{candidate: "model:tiny-1", nums: floorClearing()})
	floorSeed(t, srv, floorRun{candidate: "model:tiny-2", nums: failing})
	floorSeed(t, srv, floorRun{candidate: "model:tiny-1", nums: failing})
	floorSeed(t, srv, floorRun{candidate: "model:tiny-2", nums: floorClearing()})
	qf := eval.QualityFloor(srv.Store)
	if floorAsk(t, qf, srv, "tiny-1") {
		t.Error("tiny-1 clears on an older run although its newest run fails")
	}
	if !floorAsk(t, qf, srv, "tiny-2") {
		t.Error("tiny-2 does not clear although its newest run clears")
	}
}

func TestFloorRunsThatDoNotCount(t *testing.T) {
	srv := floorSetup(t, 0.8)
	// Each model has one clearing run that differs from a run that counts in one way; m-ok and m-rescore count.
	for _, c := range []struct {
		model string
		run   floorRun
		want  bool
	}{
		{"m-ok", floorRun{}, true},
		{"m-rescore", floorRun{kind: core.RunKindRescore}, true},
		{"m-client", floorRun{executor: core.ExecutorClient}, false},
		{"m-dev", floorRun{split: core.SplitDev}, false},
		{"m-stopped", floorRun{status: core.RunStopped}, false},
		{"m-import", floorRun{kind: core.RunKindImport}, false},
		{"m-think", floorRun{candidate: "model:m-think,thinking=low"}, false},
	} {
		c.run.candidate = promoOr(c.run.candidate, "model:"+c.model)
		c.run.nums = floorClearing()
		floorSeed(t, srv, c.run)
		if got := floorAsk(t, eval.QualityFloor(srv.Store), srv, c.model); got != c.want {
			t.Errorf("%s: clears %v, want %v", c.model, got, c.want)
		}
	}
}

func TestFloorCodeScoreWhenJudgesDoNotCount(t *testing.T) {
	// The suite's judge must exist, with its rubric and model: evaltest has model small-1.
	e := evaltest.Start(t)
	srv := e.Srv
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful", Question: "Does the reply answer the question?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "small-1"})
	floorPutSuite(t, srv, floorSuite, floorSuiteSpec(floorOp, 0.8, true))
	nums := floorClearing()
	score, lo, hi := 0.48, 0.3, 0.665
	nums.Score, nums.Low, nums.High = &score, &lo, &hi
	floorSeed(t, srv, floorRun{judge: true, nums: nums})
	if !floorAsk(t, eval.QualityFloor(srv.Store), srv, "tiny-1") {
		t.Error("with an uncalibrated judge, tiny-1 does not clear on its code score 1.0 [0.867, 1.0]")
	}
}

// floorFailingStore is the store with ListEvalRuns failing.
type floorFailingStore struct{ core.Store }

var errFloorStore = errors.New("the runs cannot be read")

func (floorFailingStore) ListEvalRuns(context.Context, string, core.RunFilter) ([]core.EvalRun, string, error) {
	return nil, "", errFloorStore
}

func TestFloorStoreErrorNotCleared(t *testing.T) {
	srv := floorSetup(t, 0.8)
	floorSeed(t, srv, floorRun{nums: floorClearing()})
	ok, err := eval.QualityFloor(floorFailingStore{srv.Store}).Clears(context.Background(), srv.Project, floorOp, "tiny-1")
	if ok || !errors.Is(err, errFloorStore) {
		t.Errorf("with ListEvalRuns failing: %v %v, want false and the store's error", ok, err)
	}
}

func TestFloorContextEnds(t *testing.T) {
	srv := floorSetup(t, 0.8)
	floorSeed(t, srv, floorRun{nums: floorClearing()})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ok, err := eval.QualityFloor(srv.Store).Clears(ctx, srv.Project, floorOp, "tiny-1")
	if ok || err != context.Canceled {
		t.Errorf("with the context ended: %v %v, want false and context.Canceled", ok, err)
	}
}

func TestFloorWired(t *testing.T) {
	srv := servertest.Start(t)
	qf := srv.Parts.QualityFloor
	if qf == nil {
		t.Fatal("Parts.QualityFloor is nil")
	}
	for _, p := range [][3]string{{srv.Project, floorOp, "tiny-1"}, {srv.Project, "support.promo", "small-2"}, {"other", "x.y", "z"}} {
		if ok, err := qf.Clears(context.Background(), p[0], p[1], p[2]); !ok || err != nil {
			t.Errorf("with no suite, %v answers %v %v, want true", p, ok, err)
		}
	}
	// It is the evals check: a floor with no run does not clear.
	floorPutSuite(t, srv, floorSuite, floorSuiteSpec(floorOp, 0.8, false))
	if floorAsk(t, qf, srv, "tiny-1") {
		t.Error("the wired floor clears tiny-1 with no run")
	}
}
