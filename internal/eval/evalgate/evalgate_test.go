// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evalgate_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// fakeStore answers LatestCalibration and GetEvalRun from maps, and CalibrationFor from history; every other method panics.
type fakeStore struct {
	core.Store
	cals    map[string]*core.Calibration // by judge "/" version
	history []*core.Calibration          // newest first, for CalibrationFor
	calErr  error
	runs    map[string]*core.EvalRun
}

// errNotBuilt is what the store answers for a calibration while task 15 is not merged.
var errNotBuilt = core.Errorf(core.ErrNotFound, "not built yet")

func (f *fakeStore) LatestCalibration(_ context.Context, _, judge string, version int64) (*core.Calibration, error) {
	if f.calErr != nil {
		return nil, f.calErr
	}
	if c, ok := f.cals[fmt.Sprintf("%s/%d", judge, version)]; ok {
		return c, nil
	}
	return nil, errNotBuilt
}

func (f *fakeStore) CalibrationFor(_ context.Context, _, judge string, version, rubricVersion, modelVersion int64) (*core.Calibration, error) {
	if f.calErr != nil {
		return nil, f.calErr
	}
	for _, c := range f.history {
		if c.Judge == judge && c.JudgeVersion == version && c.RubricVersion == rubricVersion && c.JudgeModelVersion == modelVersion {
			return c, nil
		}
	}
	return nil, errNotBuilt
}

func (f *fakeStore) GetEvalRun(_ context.Context, _, id string) (*core.EvalRun, error) {
	if r, ok := f.runs[id]; ok {
		return r, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "run %s", id)
}

func p(v float64) *float64 { return &v }

// nums are one reading of a summary: the candidate's score and interval, and its diff against the baseline.
type nums struct {
	score, lo, hi float64
	d, dlo, dhi   float64
	n             int
}

const (
	base = "variant:default"
	cand = "model:small-2"
)

// summary builds a summary with full the score and code the code score.
func summary(full, code nums) *core.RunSummary {
	side := func(name string, n nums, base bool) core.CandidateSummary {
		cs := core.CandidateSummary{Candidate: name, N: 6, Scored: 6, CodeScored: 6, Generated: 6,
			GenCostPerItemUSD: 0.0001, LatencyP50MS: 100, LatencyP95MS: 200,
			Score: p(n.score), Low: p(n.lo), High: p(n.hi), CodeScore: p(code.score), CodeLow: p(code.lo), CodeHigh: p(code.hi)}
		if base {
			cs.Score, cs.Low, cs.High = p(1), p(0.610), p(1)
			cs.CodeScore, cs.CodeLow, cs.CodeHigh = p(1), p(0.610), p(1)
		}
		return cs
	}
	diff := func(n nums) core.PairedDiff {
		return core.PairedDiff{Candidate: cand, Baseline: base, N: n.n, Diff: p(n.d), Low: p(n.dlo), High: p(n.dhi),
			Flips: []core.Flip{{CaseID: "c09", Split: core.SplitHoldout, Passes: base}}}
	}
	return &core.RunSummary{
		Candidates: []core.CandidateSummary{side(base, full, true), side(cand, full, false)},
		Diffs:      []core.PairedDiff{diff(full)},
		CodeDiffs:  []core.PairedDiff{diff(code)},
	}
}

var (
	passing    = nums{score: 1, lo: 0.610, hi: 1, d: 0, dlo: 0, dhi: 0, n: 6}
	regressing = nums{score: 0.333, lo: 0.097, hi: 0.700, d: -0.667, dlo: -1, dhi: -0.333, n: 6}
)

// baseRun is a done run on holdout of a suite with one required regex scorer and the gate
// {split: holdout, max_drop: 0.05, min: 0.5, min_n: 6}; the summary passes.
func baseRun() *core.EvalRun {
	return &core.EvalRun{
		ID: "11111111-1111-4111-8111-111111111111", Project: "demo", Kind: core.RunKindRun, Suite: "support-quality",
		Specs: core.RunSpecs{Suite: &core.SuiteSpec{Operation: "support.reply", Dataset: "gold",
			Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
			Gate:    core.GateSpec{Split: core.SplitHoldout, MaxDrop: 0.05, Min: p(0.5), MinN: 6}}},
		Split: core.SplitHoldout, Status: core.RunDone, Baseline: base,
		Candidates: []core.Candidate{
			{Kind: core.CandidateVariant, Raw: base, Variant: "default"},
			{Kind: core.CandidateSettings, Raw: cand, Override: &core.Settings{Model: "small-2"}},
		},
		Summary: summary(passing, passing),
	}
}

// judgeRun is baseRun with a judge scorer helpful at version 2 after the regex scorer, whose full score
// regresses while the code score passes.
func judgeRun() *core.EvalRun {
	r := baseRun()
	r.Specs.Suite.Scorers = append(r.Specs.Suite.Scorers, core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	r.Specs.Judges = map[string]core.RunJudge{"helpful": {Version: 2, RubricVersion: 3, ModelVersions: map[string]int64{"judge-1": 4},
		Spec: core.JudgeSpec{Rubric: "tone", Kind: core.JudgeClassify, Model: "judge-1"}}}
	r.Summary = summary(regressing, passing)
	return r
}

// gateCal is a calibration of helpful v2 that matches judgeRun's copy.
func gateCal(status, reason string) map[string]*core.Calibration {
	return map[string]*core.Calibration{"helpful/2": {Judge: "helpful", JudgeVersion: 2, RubricVersion: 3, JudgeModelVersion: 4,
		Status: status, Reason: reason}}
}

func decide(t *testing.T, st core.Store, run *core.EvalRun) core.GateDecision {
	t.Helper()
	if st == nil {
		st = &fakeStore{}
	}
	d, err := evalgate.Decide(context.Background(), st, run)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	for _, r := range d.Reasons {
		if strings.Contains(r, "c09") {
			t.Errorf("a reason names a case id: %q", r)
		}
	}
	return d
}

func want(t *testing.T, d core.GateDecision, answer string, reasons ...string) {
	t.Helper()
	if d.Answer != answer {
		t.Errorf("answer %s, want %s; reasons %q", d.Answer, answer, d.Reasons)
	}
	for _, r := range reasons {
		if !slices.ContainsFunc(d.Reasons, func(got string) bool { return strings.Contains(got, r) }) {
			t.Errorf("reasons %q, want one holding %q", d.Reasons, r)
		}
	}
}

func TestDecidePass(t *testing.T) {
	d := decide(t, nil, baseRun())
	want(t, d, core.GatePass, "diff 0.000 [0.000, 0.000] on 6 cases, max_drop 0.050", "candidate 1.000 [0.610, 1.000], min 0.500")
	if d.NeedMore != 0 {
		t.Errorf("NeedMore %d, want 0", d.NeedMore)
	}
	if slices.Contains(d.Reasons, "decided on the code checks") {
		t.Errorf("a suite with no judge counts its score; reasons %q", d.Reasons)
	}
}

func TestDecideRegressionDiff(t *testing.T) {
	r := baseRun()
	r.Summary = summary(regressing, regressing)
	d := decide(t, nil, r)
	want(t, d, core.GateRegression, "diff -0.667 [-1.000, -0.333] on 6 cases, max_drop 0.050")
	if d.NeedMore != 0 {
		t.Errorf("NeedMore %d, want 0", d.NeedMore)
	}
}

func TestDecideRegressionMin(t *testing.T) {
	r := baseRun()
	low := nums{score: 0.3, lo: 0.1, hi: 0.45, d: 0, dlo: -0.04, dhi: 0.04, n: 6}
	r.Summary = summary(low, low)
	want(t, decide(t, nil, r), core.GateRegression, "candidate 0.300 [0.100, 0.450], min 0.500")
}

func TestDecideUndecidedInterval(t *testing.T) {
	for _, tc := range []struct {
		d, dlo, dhi float64
		need        int
	}{
		{-0.10, -0.30, 0.10, 90}, // h 0.2, gap 0.05: ceil(6 * 16) - 6
		{-0.05, -0.25, 0.15, 0},  // gap 0: no estimate
	} {
		r := baseRun()
		n := nums{score: 0.9, lo: 0.6, hi: 1, d: tc.d, dlo: tc.dlo, dhi: tc.dhi, n: 6}
		r.Summary = summary(n, n)
		d := decide(t, nil, r)
		want(t, d, core.GateUndecided)
		if d.NeedMore != tc.need {
			t.Errorf("diff %v [%v, %v]: NeedMore %d, want %d", tc.d, tc.dlo, tc.dhi, d.NeedMore, tc.need)
		}
	}
}

func TestDecideMinN(t *testing.T) {
	r := baseRun()
	n := passing
	n.n = 4
	r.Summary = summary(n, n)
	d := decide(t, nil, r)
	want(t, d, core.GateUndecided, "4 cases scored by both sides, fewer than min_n 6")
	if d.NeedMore < 2 {
		t.Errorf("NeedMore %d, want at least 2", d.NeedMore)
	}
}

func TestDecideJudgeUncalibrated(t *testing.T) {
	const reason = "judge helpful v2 is uncalibrated: its scores are shown, not counted"
	otherModel := gateCal(core.JudgeGate, "")
	otherModel["helpful/2"].JudgeModelVersion = 5
	otherRubric := gateCal(core.JudgeGate, "")
	otherRubric["helpful/2"].RubricVersion = 2
	for name, st := range map[string]*fakeStore{
		"not built":           {},
		"not found":           {calErr: core.Errorf(core.ErrNotFound, "no calibration")},
		"other model version": {cals: otherModel},
		"other rubric":        {cals: otherRubric},
	} {
		t.Run(name, func(t *testing.T) {
			d := decide(t, st, judgeRun())
			want(t, d, core.GatePass, reason)
			if len(d.Reasons) == 0 || d.Reasons[0] != "decided on the code checks" {
				t.Errorf("reasons %q, want decided on the code checks first", d.Reasons)
			}
			if !slices.Contains(d.Reasons, reason) {
				t.Errorf("reasons %q, want exactly %q", d.Reasons, reason)
			}
		})
	}
}

func TestDecideJudgeAdvisory(t *testing.T) {
	d := decide(t, &fakeStore{cals: gateCal(core.JudgeAdvisory, "model judge-1 changed")}, judgeRun())
	want(t, d, core.GatePass, "decided on the code checks")
	const reason = "judge helpful v2 is advisory (model judge-1 changed): its scores are shown, not counted"
	if !slices.Contains(d.Reasons, reason) {
		t.Errorf("reasons %q, want exactly %q", d.Reasons, reason)
	}
}

func TestDecideJudgeGate(t *testing.T) {
	st := &fakeStore{cals: gateCal(core.JudgeGate, "")}
	d := decide(t, st, judgeRun())
	want(t, d, core.GateRegression, "diff -0.667 [-1.000, -0.333]")
	if slices.Contains(d.Reasons, "decided on the code checks") {
		t.Errorf("the judge counts; reasons %q", d.Reasons)
	}

	// A pairwise scorer with no calibration is advisory only and changes nothing.
	r := judgeRun()
	r.Specs.Suite.Scorers = append(r.Specs.Suite.Scorers, core.ScorerSpec{Name: "pref", Type: core.ScorerPairwise, Judge: "pref"})
	r.Specs.Judges["pref"] = core.RunJudge{Version: 1, Spec: core.JudgeSpec{Rubric: "tone", Kind: core.JudgePairwise, Model: "judge-1"}}
	d = decide(t, st, r)
	want(t, d, core.GateRegression)
	for _, reason := range d.Reasons {
		if strings.Contains(reason, "pref") {
			t.Errorf("a pairwise judge gave a reason: %q", reason)
		}
	}
}

func TestDecideNoCodeScorer(t *testing.T) {
	r := judgeRun()
	r.Specs.Suite.Scorers = r.Specs.Suite.Scorers[1:]
	r.Summary.CodeDiffs = nil
	for i := range r.Summary.Candidates {
		c := &r.Summary.Candidates[i]
		c.CodeScored, c.CodeScore, c.CodeLow, c.CodeHigh = 0, nil, nil, nil
	}
	d := decide(t, nil, r)
	want(t, d, core.GateUndecided, "no score counts: the judges are not at status gate and the suite has no code scorer",
		"judge helpful v2 is uncalibrated: its scores are shown, not counted")
	if d.NeedMore != 0 {
		t.Errorf("NeedMore %d, want 0", d.NeedMore)
	}
}

func TestJudgesCount(t *testing.T) {
	ctx := context.Background()
	count, reasons, err := evalgate.JudgesCount(ctx, &fakeStore{}, judgeRun())
	if err != nil || count || !slices.Equal(reasons, []string{"judge helpful v2 is uncalibrated: its scores are shown, not counted"}) {
		t.Errorf("uncalibrated: %v %q %v", count, reasons, err)
	}
	count, reasons, err = evalgate.JudgesCount(ctx, &fakeStore{cals: gateCal(core.JudgeGate, "")}, judgeRun())
	if err != nil || !count || len(reasons) != 0 {
		t.Errorf("at gate: %v %q %v", count, reasons, err)
	}
	count, reasons, err = evalgate.JudgesCount(ctx, &fakeStore{}, baseRun())
	if err != nil || !count || len(reasons) != 0 {
		t.Errorf("no judge scorer: %v %q %v", count, reasons, err)
	}

	// A panel judge's model version is the sum of its models' versions, as its scores carry it.
	panel := judgeRun()
	rj := panel.Specs.Judges["helpful"]
	rj.Spec.Model, rj.Spec.Panel, rj.ModelVersions = "", []string{"judge-1", "judge-2"}, map[string]int64{"judge-1": 1, "judge-2": 3}
	panel.Specs.Judges["helpful"] = rj
	count, reasons, err = evalgate.JudgesCount(ctx, &fakeStore{cals: gateCal(core.JudgeGate, "")}, panel)
	if err != nil || !count || len(reasons) != 0 {
		t.Errorf("a panel at gate: %v %q %v", count, reasons, err)
	}
	rj.ModelVersions["judge-2"] = 4
	count, _, err = evalgate.JudgesCount(ctx, &fakeStore{cals: gateCal(core.JudgeGate, "")}, panel)
	if err != nil || count {
		t.Errorf("a panel whose model changed: %v %v, want uncalibrated", count, err)
	}
}

func TestGateOf(t *testing.T) {
	g := evalgate.GateOf(core.GateSpec{})
	if g.Split != core.SplitHoldout || g.MinN != 20 || *g.MaxGraderErrors != 0.1 || *g.MaxErrors != 0.1 {
		t.Errorf("GateOf filled %+v", g)
	}
	g = evalgate.GateOf(core.GateSpec{Split: core.SplitDev, MinN: 6})
	if g.Split != core.SplitDev || g.MinN != 6 {
		t.Errorf("GateOf kept %+v, want split dev and min_n 6", g)
	}
}

func TestJudgeStatus(t *testing.T) {
	ctx := context.Background()
	status, why, err := evalgate.JudgeStatus(ctx, &fakeStore{}, judgeRun(), "helpful")
	if err != nil || status != core.JudgeUncalibrated || why != "" {
		t.Errorf("no calibration: %s %q %v", status, why, err)
	}
	status, why, err = evalgate.JudgeStatus(ctx, &fakeStore{cals: gateCal(core.JudgeAdvisory, "kappa 0.41 below 0.6")}, judgeRun(), "helpful")
	if err != nil || status != core.JudgeAdvisory || why != "kappa 0.41 below 0.6" {
		t.Errorf("advisory: %s %q %v", status, why, err)
	}
	stale := gateCal(core.JudgeGate, "")
	stale["helpful/2"].RubricVersion = 2
	status, _, err = evalgate.JudgeStatus(ctx, &fakeStore{cals: stale}, judgeRun(), "helpful")
	if err != nil || status != core.JudgeUncalibrated {
		t.Errorf("a calibration on another rubric version: %s %v, want uncalibrated", status, err)
	}
	boom := errors.New("connection reset")
	if _, _, err := evalgate.JudgeStatus(ctx, &fakeStore{calErr: boom}, judgeRun(), "helpful"); !errors.Is(err, boom) {
		t.Errorf("store error: %v", err)
	}
}

// TestJudgeStatusHeldForAFinishedRun: a finished run reads the newest calibration of exactly the judge version, rubric
// version and model version it copied, so a newer row on another rubric or model version (a rubric rewording's copy,
// a model change's advisory row) leaves its status alone. A run that has not finished reads the newest row, as before,
// and a finished run whose newest row matches never asks for more.
func TestJudgeStatusHeldForAFinishedRun(t *testing.T) {
	ctx := context.Background()
	measured := gateCal(core.JudgeGate, "kappa 0.8")["helpful/2"]
	reworded := gateCal(core.JudgeGate, "kappa 0.8")["helpful/2"]
	reworded.RubricVersion = 4
	advisory := gateCal(core.JudgeAdvisory, "its model changed")["helpful/2"]
	advisory.JudgeModelVersion = 5
	at := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	finished := judgeRun()
	finished.FinishedAt = &at

	for name, newest := range map[string]*core.Calibration{"a rubric rewording": reworded, "a model change": advisory} {
		st := &fakeStore{cals: map[string]*core.Calibration{"helpful/2": newest}, history: []*core.Calibration{newest, measured}}
		if status, why, err := evalgate.JudgeStatus(ctx, st, finished, "helpful"); err != nil || status != core.JudgeGate || why != "kappa 0.8" {
			t.Errorf("after %s, the finished run: %s %q %v, want gate as it ran", name, status, why, err)
		}
		if status, why, err := evalgate.JudgeStatus(ctx, st, judgeRun(), "helpful"); err != nil || status != core.JudgeUncalibrated || why != "" {
			t.Errorf("after %s, a run still going: %s %q %v, want uncalibrated as today", name, status, why, err)
		}
	}
	// Nothing at the versions it ran: uncalibrated, as today.
	if status, _, err := evalgate.JudgeStatus(ctx, &fakeStore{cals: map[string]*core.Calibration{"helpful/2": reworded},
		history: []*core.Calibration{reworded}}, finished, "helpful"); err != nil || status != core.JudgeUncalibrated {
		t.Errorf("no calibration at the run's versions: %s %v, want uncalibrated", status, err)
	}
	// The newest row matches: answered from it, CalibrationFor is never asked (its history would say advisory).
	if status, _, err := evalgate.JudgeStatus(ctx, &fakeStore{cals: gateCal(core.JudgeGate, ""),
		history: []*core.Calibration{advisory}}, finished, "helpful"); err != nil || status != core.JudgeGate {
		t.Errorf("a matching newest row: %s %v, want gate", status, err)
	}
	boom := errors.New("connection reset")
	if _, _, err := evalgate.JudgeStatus(ctx, &fakeStore{calErr: boom}, finished, "helpful"); !errors.Is(err, boom) {
		t.Errorf("store error: %v", err)
	}
}

// TestJudgeStatusModelVersion: a calibration taken on another judge model version than the run's copy is
// uncalibrated with no reason; one that matches answers its status and reason as stored, gate included; a judge the
// run did not copy is uncalibrated; and JudgesCount still words an advisory judge with its reason.
func TestJudgeStatusModelVersion(t *testing.T) {
	ctx := context.Background()
	moved := gateCal(core.JudgeAdvisory, "kappa 0.41 below 0.6")
	moved["helpful/2"].JudgeModelVersion = 5
	if status, why, err := evalgate.JudgeStatus(ctx, &fakeStore{cals: moved}, judgeRun(), "helpful"); err != nil ||
		status != core.JudgeUncalibrated || why != "" {
		t.Errorf("a calibration on another model version: %s %q %v, want uncalibrated and no reason", status, why, err)
	}
	if status, why, err := evalgate.JudgeStatus(ctx, &fakeStore{cals: gateCal(core.JudgeGate, "kappa 0.8")}, judgeRun(), "helpful"); err != nil ||
		status != core.JudgeGate || why != "kappa 0.8" {
		t.Errorf("at gate: %s %q %v", status, why, err)
	}
	if status, why, err := evalgate.JudgeStatus(ctx, &fakeStore{cals: gateCal(core.JudgeGate, "")}, judgeRun(), "tone"); err != nil ||
		status != core.JudgeUncalibrated || why != "" {
		t.Errorf("a judge the run did not copy: %s %q %v", status, why, err)
	}
	_, reasons, err := evalgate.JudgesCount(ctx, &fakeStore{cals: gateCal(core.JudgeAdvisory, "kappa 0.41 below 0.6")}, judgeRun())
	if want := []string{"judge helpful v2 is advisory (kappa 0.41 below 0.6): its scores are shown, not counted"}; err != nil ||
		!slices.Equal(reasons, want) {
		t.Errorf("JudgesCount advisory: %q %v, want %q", reasons, err, want)
	}
}

func TestDecideStoreError(t *testing.T) {
	boom := errors.New("connection reset")
	if _, err := evalgate.Decide(context.Background(), &fakeStore{calErr: boom}, judgeRun()); !errors.Is(err, boom) {
		t.Fatalf("Decide answered %v, want the store's error", err)
	}
}

func TestDecideErrorShares(t *testing.T) {
	graderErr := func() *core.EvalRun {
		r := judgeRun()
		r.Summary = summary(passing, passing)
		r.Summary.Candidates[1].GraderErrors, r.Summary.Candidates[1].Scored = 1, 5
		return r
	}
	atGate := &fakeStore{cals: gateCal(core.JudgeGate, "")}
	want(t, decide(t, atGate, graderErr()), core.GateUndecided, "grader errors on model:small-2: 1 of 6, above max_grader_errors 0.100")
	want(t, decide(t, &fakeStore{}, graderErr()), core.GatePass)

	genErr := func() *core.EvalRun {
		r := graderErr()
		r.Summary.Candidates[1].GraderErrors = 0
		r.Summary.Candidates[0].Errors = 1
		return r
	}
	const reason = "generation errors on variant:default: 1 of 6, above max_errors 0.100"
	want(t, decide(t, atGate, genErr()), core.GateUndecided, reason)
	want(t, decide(t, &fakeStore{}, genErr()), core.GateUndecided, reason)

	// max_errors 0 allows none; 0.5 allows one of six.
	r := genErr()
	r.Specs.Suite.Gate.MaxErrors = p(0.5)
	want(t, decide(t, &fakeStore{}, r), core.GatePass)
}

func TestDecideLimits(t *testing.T) {
	r := baseRun()
	r.Specs.Suite.Gate.MaxCostUSD = 0.001
	r.Summary.Candidates[1].GenCostPerItemUSD = 0.002
	want(t, decide(t, nil, r), core.GateRegression, "cost per item 0.002 above max_cost_usd 0.001")

	r = baseRun()
	r.Specs.Suite.Gate.MaxLatencyMS = 500
	r.Summary.Candidates[1].LatencyP95MS = 800
	want(t, decide(t, nil, r), core.GateRegression, "latency p95 800 ms above max_latency_ms 500")

	r = baseRun()
	r.Specs.Suite.Gate.MaxCostUSD, r.Specs.Suite.Gate.MaxLatencyMS = 0.001, 500
	c := &r.Summary.Candidates[1]
	c.GenCostPerItemUSD, c.LatencyP95MS, c.Generated = 0, 0, 0
	want(t, decide(t, nil, r), core.GatePass, "cost and latency not measured: no output was generated in this run")

	// Under the limits, no limit reason.
	d := decide(t, nil, baseRun())
	for _, reason := range d.Reasons {
		if strings.Contains(reason, "cost") || strings.Contains(reason, "latency") {
			t.Errorf("no limit set, yet the reason %q", reason)
		}
	}
}

func TestDecideRunStates(t *testing.T) {
	resume := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		status, stop string
		resume       *time.Time
		answer       string
		reason       string
	}{
		{core.RunRunning, "", nil, core.GateUndecided, "the run is still running"},
		{core.RunPaused, core.StopDailyCap, &resume, core.GateUndecided, "the run is paused by the daily test cap until 2026-11-27T00:00:00Z"},
		{core.RunStopped, core.StopBudget, nil, core.GateUndecided, "the run's cap was reached before it finished"},
		{core.RunStopped, "person", nil, core.GateUndecided, "the run was stopped: person"},
		{core.RunFailed, "boom", nil, core.GateUndecided, "the run failed"},
		{core.RunDone, core.StopPrecision, nil, core.GatePass, "diff 0.000"},
	} {
		r := baseRun()
		r.Status, r.StopReason, r.ResumeAt = tc.status, tc.stop, tc.resume
		d := decide(t, nil, r)
		want(t, d, tc.answer, tc.reason)
		if d.NeedMore != 0 {
			t.Errorf("%s: NeedMore %d, want 0", tc.status, d.NeedMore)
		}
	}
}

func TestDecideSplit(t *testing.T) {
	r := baseRun()
	r.Split = core.SplitDev
	want(t, decide(t, nil, r), core.GateUndecided, "the run is on split dev; the gate reads holdout")
}

func TestDecideImported(t *testing.T) {
	r := baseRun()
	r.Kind = core.RunKindImport
	want(t, decide(t, nil, r), core.GateUndecided, "an imported run never decides a gate")

	imported := &core.EvalRun{ID: "22222222-2222-4222-8222-222222222222", Kind: core.RunKindImport}
	recorded := "recorded:" + imported.ID + "/x"
	r = baseRun()
	r.Baseline = recorded
	r.Candidates[0] = core.Candidate{Kind: core.CandidateRecordedRun, Raw: recorded, RecordedRun: imported.ID, RecordedCandidate: "x"}
	for i := range r.Summary.Diffs {
		r.Summary.Diffs[i].Baseline, r.Summary.CodeDiffs[i].Baseline = recorded, recorded
	}
	r.Summary.Candidates[0].Candidate = recorded
	st := &fakeStore{runs: map[string]*core.EvalRun{imported.ID: imported}}
	want(t, decide(t, st, r), core.GateUndecided, "the baseline "+recorded+" is an imported run")

	// The same baseline naming a run that is not an import decides.
	imported.Kind = core.RunKindRun
	want(t, decide(t, st, r), core.GatePass)
}

func TestDecideNoCandidate(t *testing.T) {
	r := baseRun()
	r.Candidates = r.Candidates[:1]
	r.Summary = &core.RunSummary{Candidates: r.Summary.Candidates[:1]}
	d := decide(t, nil, r)
	want(t, d, core.GateUndecided, "the run has no candidate besides its baseline")
}

func TestDecideNoSummary(t *testing.T) {
	r := baseRun()
	r.Summary = nil
	want(t, decide(t, nil, r), core.GateUndecided, "the run has no summary yet")

	// A summary with no code diff of the pair (every item errored) has 0 cases scored by both sides.
	r = judgeRun()
	r.Summary.CodeDiffs = nil
	d := decide(t, nil, r)
	want(t, d, core.GateUndecided, "decided on the code checks", "0 cases scored by both sides, fewer than min_n 6")
	if slices.ContainsFunc(d.Reasons, func(s string) bool { return strings.Contains(s, "no summary") }) || d.NeedMore != 0 {
		t.Errorf("reasons %q, NeedMore %d: want no word of a missing summary and NeedMore 0", d.Reasons, d.NeedMore)
	}
}

func TestDecideDefaults(t *testing.T) {
	r := baseRun()
	r.Specs.Suite.Gate = core.GateSpec{}
	d := decide(t, nil, r)
	want(t, d, core.GateUndecided, "6 cases scored by both sides, fewer than min_n 20", "max_drop 0.000")
	if d.NeedMore != 14 {
		t.Errorf("NeedMore %d, want 14", d.NeedMore)
	}
	for _, reason := range d.Reasons {
		if strings.Contains(reason, "cost") || strings.Contains(reason, "latency") || strings.Contains(reason, "min ") {
			t.Errorf("a zero gate checks no limit and no minimum, yet the reason %q", reason)
		}
	}

	r.Split = core.SplitDev
	want(t, decide(t, nil, r), core.GateUndecided, "the gate reads holdout")

	// max_errors nil means 0.1: 2 of 20 is not above it, 3 of 20 is.
	r = baseRun()
	r.Specs.Suite.Gate = core.GateSpec{}
	n := passing
	n.n = 20
	r.Summary = summary(n, n)
	r.Summary.Candidates[1].N, r.Summary.Candidates[1].Errors = 20, 2
	want(t, decide(t, nil, r), core.GatePass)
	r.Summary.Candidates[1].Errors = 3
	want(t, decide(t, nil, r), core.GateUndecided, "generation errors on model:small-2: 3 of 20, above max_errors 0.100")
}

func TestDecideCandidate(t *testing.T) {
	r := baseRun()
	d, err := evalgate.DecideCandidate(context.Background(), &fakeStore{}, r, cand)
	if err != nil || d.Answer != core.GatePass {
		t.Fatalf("DecideCandidate %s: %+v %v", cand, d, err)
	}
	for _, c := range []string{base, "variant:other"} {
		if _, err := evalgate.DecideCandidate(context.Background(), &fakeStore{}, r, c); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("DecideCandidate %s: %v, want invalid", c, err)
		}
	}
}

// TestDecideNearTheLine: a reading so close to its line that settling it takes more than a million cases has no
// estimate, where it used to overflow; a reading further away keeps its estimate.
func TestDecideNearTheLine(t *testing.T) {
	for _, tc := range []struct {
		d    float64
		need int
	}{
		{-0.049, 239994},   // h 0.2, gap 0.001: ceil(6 * 40000) - 6
		{-0.0499, 0},       // 23999994 more: past a million, no estimate
		{-0.05 + 1e-13, 0}, // the estimate would overflow an int
	} {
		r := baseRun()
		n := nums{score: 0.9, lo: 0.6, hi: 1, d: tc.d, dlo: -0.25, dhi: 0.15, n: 6}
		r.Summary = summary(n, n)
		d := decide(t, nil, r)
		want(t, d, core.GateUndecided)
		if d.NeedMore != tc.need {
			t.Errorf("diff %v [-0.25, 0.15]: NeedMore %d, want %d", tc.d, d.NeedMore, tc.need)
		}
	}

	// A lone candidate 1e-13 above its min, with an interval across it: no estimate either.
	r := baseRun()
	r.Candidates = r.Candidates[:1]
	r.Summary = &core.RunSummary{Candidates: r.Summary.Candidates[:1]}
	r.Summary.Candidates[0].Score, r.Summary.Candidates[0].Low, r.Summary.Candidates[0].High = p(0.6+1e-13), p(0.5), p(0.9)
	r.Specs.Suite.Gate.Min = p(0.6)
	if v := verdicts(t, nil, r)[0]; v.Result != core.RunResultUndecided || v.NeedMore != 0 {
		t.Errorf("lone, a hair above min 0.6: %s, NeedMore %d, want undecided and 0", v.Result, v.NeedMore)
	}
}
