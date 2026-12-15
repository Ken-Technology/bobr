// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// testedStore answers calibrations from a map and fixed case counts.
type testedStore struct {
	core.Store
	cals     map[string]*core.Calibration // by judge "/" version
	runCases int
	dsCases  int
	dsErr    error
}

func (f *testedStore) LatestCalibration(_ context.Context, _, judge string, version int64) (*core.Calibration, error) {
	if c, ok := f.cals[fmt.Sprintf("%s/%d", judge, version)]; ok {
		return c, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "no calibration")
}

func (f *testedStore) CountRunCases(context.Context, string, string) (int, error) {
	return f.runCases, nil
}

func (f *testedStore) CountDatasetCases(context.Context, string, string, string, *time.Time) (int, error) {
	return f.dsCases, f.dsErr
}

// testedRun is a done run of suite smoke on support.reply: a required regex check and the judge helpful v2 on
// large-1, the baseline stable listed second.
func testedRun() *core.EvalRun {
	asOf := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	minScore := 0.8
	return &core.EvalRun{
		ID: "11111111-1111-4111-8111-111111111111", Project: "demo", Kind: core.RunKindRun, Suite: "smoke", SuiteVersion: 3,
		Specs: core.RunSpecs{
			Suite: &core.SuiteSpec{Operation: "support.reply", Dataset: "gold", ItemPass: 0.6,
				Scorers: []core.ScorerSpec{
					{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"},
					{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"},
				},
				Gate: core.GateSpec{MaxDrop: 0.02, Min: &minScore}},
			Judges: map[string]core.RunJudge{"helpful": {Version: 2, RubricVersion: 3, ModelVersions: map[string]int64{"large-1": 4},
				Spec: core.JudgeSpec{Rubric: "tone", Kind: core.JudgeClassify, Model: "large-1"},
				Rubric: core.RubricSpec{Criteria: []core.Criterion{{Name: "answers", Question: "Does the reply answer the question?",
					Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no"}}}}}}},
		},
		Dataset: "gold", DatasetAsOf: &asOf, Split: core.SplitDev, Repeats: 1, Baseline: "stable", Status: core.RunDone,
		Candidates: []core.Candidate{
			{Kind: core.CandidateSettings, Raw: "model:large-1", Override: &core.Settings{Model: "large-1"}},
			{Kind: core.CandidateStable, Raw: "stable", Ran: &core.CandidateRan{Source: core.RanGateway, Model: "small-1"}},
		},
	}
}

func TestTestedOf(t *testing.T) {
	ctx := context.Background()
	st := &testedStore{runCases: 33, dsCases: 120, cals: map[string]*core.Calibration{"helpful/2": {Judge: "helpful",
		JudgeVersion: 2, RubricVersion: 3, JudgeModelVersion: 4, Status: core.JudgeAdvisory, Reason: "kappa 0.41 below 0.6"}}}
	got, err := testedOf(ctx, st, testedRun())
	if err != nil {
		t.Fatal(err)
	}
	if got.Operation != "support.reply" || got.Dataset != "gold" || got.Split != core.SplitDev || got.Cases != 33 ||
		got.DatasetCases == nil || *got.DatasetCases != 120 || got.Repeats != 1 || got.ItemPass != 0.6 ||
		got.SuiteVersion != 3 || got.DatasetAsOf == nil {
		t.Errorf("tested %+v", got)
	}
	if g := got.Gate; g == nil || g.Split != core.SplitHoldout || g.MinN != 20 || g.MaxDrop != 0.02 || g.Min == nil ||
		*g.Min != 0.8 || g.MaxGraderErrors == nil || *g.MaxGraderErrors != 0.1 {
		t.Errorf("gate %+v, want the suite's gate with its defaults filled", g)
	}
	if len(got.Checks) != 2 {
		t.Fatalf("checks %+v, want 2", got.Checks)
	}
	if c := got.Checks[0]; c.Name != "good" || c.Type != core.ScorerRegex || c.Kind != core.CheckKindCode || !c.Required ||
		!c.Counts || c.Says != `the answer matches "^GOOD"` || c.Judge != "" || c.JudgeStatus != "" {
		t.Errorf("code check %+v", c)
	}
	if c := got.Checks[1]; c.Kind != core.CheckKindJudge || c.Judge != "helpful" || c.JudgeVersion != 2 ||
		c.JudgeStatus != core.JudgeAdvisory || c.Counts || !slices.Equal(c.JudgeModels, []string{"large-1"}) ||
		len(c.Criteria) != 1 || c.Says != "judge helpful asks: Does the reply answer the question?" {
		t.Errorf("judge check %+v", c)
	}
	want := []core.RunSide{
		{Candidate: "model:large-1", Role: core.SideCandidate, Kind: core.CandidateSettings},
		{Candidate: "stable", Role: core.SideBaseline, Kind: core.CandidateStable, Ran: &core.CandidateRan{Source: core.RanGateway, Model: "small-1"}},
	}
	gotJSON, _ := json.Marshal(got.Sides)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("sides %s, want %s", gotJSON, wantJSON)
	}

	// At gate, the judge counts.
	st.cals["helpful/2"].Status = core.JudgeGate
	got, err = testedOf(ctx, st, testedRun())
	if err != nil || !got.Checks[1].Counts || got.Checks[1].JudgeStatus != core.JudgeGate {
		t.Errorf("a judge at gate: %+v %v, want it counted", got.Checks[1], err)
	}

	// A dataset deleted since leaves dataset_cases out; any other store error fails.
	st.dsErr = core.Errorf(core.ErrNotFound, "dataset gold not found")
	if got, err = testedOf(ctx, st, testedRun()); err != nil || got.DatasetCases != nil || got.Cases != 33 {
		t.Errorf("a deleted dataset: %+v %v", got, err)
	}
	st.dsErr = errors.New("connection reset")
	if _, err = testedOf(ctx, st, testedRun()); err == nil {
		t.Error("a store error was not answered")
	}
}

// TestTestedOfPlainRuns: a run with no suite has no gate and no check, a run with no dataset no dataset count, and a
// run with no candidate an empty list of sides.
func TestTestedOfPlainRuns(t *testing.T) {
	ctx := context.Background()
	st := &testedStore{runCases: 4, dsCases: 9}
	run := testedRun()
	run.Specs.Suite, run.Kind, run.Dataset = nil, core.RunKindImport, ""
	got, err := testedOf(ctx, st, run)
	if err != nil || got.Gate != nil || got.Operation != "" || got.ItemPass != 0.5 || got.Checks == nil || len(got.Checks) != 0 ||
		len(got.Sides) != 2 || got.Cases != 4 || got.DatasetCases != nil {
		t.Errorf("no suite and no dataset: %+v %v", got, err)
	}
	run.Candidates = nil
	if got, err = testedOf(ctx, st, run); err != nil || got.Sides == nil || len(got.Sides) != 0 {
		t.Errorf("no candidate: %+v %v", got, err)
	}
}

func TestCheckSays(t *testing.T) {
	num := func(v float64) *float64 { return &v }
	count := func(n int) *int { return &n }
	ms := int64(30000)
	judge := &core.RunJudge{Rubric: core.RubricSpec{Criteria: []core.Criterion{
		{Name: "answers", Question: "Does the reply answer the question?"}, {Name: "tone", Question: "Is it polite?"}}}}
	for _, c := range []struct {
		sc   core.ScorerSpec
		rj   *core.RunJudge
		want string
	}{
		{core.ScorerSpec{Type: core.ScorerRegex, Pattern: `^GOOD\b`}, nil, `the answer matches "^GOOD\b"`},
		{core.ScorerSpec{Type: core.ScorerExact, Value: "refund"}, nil, `the answer is "refund", ignoring spaces at either end`},
		{core.ScorerSpec{Type: core.ScorerExact}, nil, "the answer is the case's expected answer, ignoring spaces at either end"},
		{core.ScorerSpec{Type: core.ScorerContains, Value: "order"}, nil, `the answer contains "order"`},
		{core.ScorerSpec{Type: core.ScorerContains}, nil, "the answer contains the case's expected answer"},
		{core.ScorerSpec{Type: core.ScorerJSONValid}, nil, "the answer is valid JSON"},
		{core.ScorerSpec{Type: core.ScorerJSONSchema}, nil, "the answer is JSON that matches the check's schema"},
		{core.ScorerSpec{Type: core.ScorerJSONFields, Fields: []string{"intent", "urgent"}}, nil,
			"the answer's JSON has the expected values of intent, urgent; it scores the share that match"},
		{core.ScorerSpec{Type: core.ScorerJSONFields}, nil,
			"the answer's JSON has the expected value of every field of the expected answer; it scores the share that match"},
		{core.ScorerSpec{Type: core.ScorerNumeric, Min: num(1), Max: num(5)}, nil, "the answer is a number from 1 to 5"},
		{core.ScorerSpec{Type: core.ScorerNumeric, Min: num(0.5)}, nil, "the answer is a number of at least 0.5"},
		{core.ScorerSpec{Type: core.ScorerNumeric, Max: num(5)}, nil, "the answer is a number of at most 5"},
		{core.ScorerSpec{Type: core.ScorerNumeric}, nil, "the answer is a number"},
		{core.ScorerSpec{Type: core.ScorerLength, Min: num(10), Max: num(400)}, nil, "the answer is from 10 to 400 characters long"},
		{core.ScorerSpec{Type: core.ScorerLength, Min: num(10)}, nil, "the answer is at least 10 characters long"},
		{core.ScorerSpec{Type: core.ScorerLength, Max: num(400)}, nil, "the answer is at most 400 characters long"},
		{core.ScorerSpec{Type: core.ScorerLength}, nil, "the answer's length is counted, with no bound"},
		{core.ScorerSpec{Type: core.ScorerJudge, Judge: "helpful"}, judge, "judge helpful asks: Does the reply answer the question? (and 1 more question)"},
		{core.ScorerSpec{Type: core.ScorerJudge, Judge: "helpful"}, nil, "judge helpful grades the answer"},
		{core.ScorerSpec{Type: core.ScorerPairwise, Judge: "versus"}, judge,
			"judge versus compares the answer with the baseline's, asking: Does the reply answer the question? (and 1 more question)"},
		{core.ScorerSpec{Type: core.ScorerTraceTools, Tools: []string{"lookup_order", "refund"}}, nil, "every one of these tools ran: lookup_order, refund"},
		{core.ScorerSpec{Type: core.ScorerTraceTools, Match: core.ToolMatchSubset, Tools: []string{"lookup_order"}}, nil, "no tool ran outside these: lookup_order"},
		{core.ScorerSpec{Type: core.ScorerTraceTools, Match: core.ToolMatchUnordered, Tools: []string{"a", "b"}}, nil, "the tools that ran are exactly these, in any order: a, b"},
		{core.ScorerSpec{Type: core.ScorerTraceTools, Match: core.ToolMatchStrict, Tools: []string{"a", "b"}}, nil, "the tools that ran are exactly these, in this order: a, b"},
		{core.ScorerSpec{Type: core.ScorerTraceTools, Match: core.ToolMatchInOrder, Tools: []string{"a", "b"}}, nil, "these tools ran in this order, others allowed between: a, b"},
		{core.ScorerSpec{Type: core.ScorerTraceTools, Match: core.ToolMatchNone, Tools: []string{"delete_account"}}, nil, "none of these tools ran: delete_account"},
		{core.ScorerSpec{Type: core.ScorerTraceLoops}, nil, "no step ran more than 9 times under one parent or more than 4 times in a row"},
		{core.ScorerSpec{Type: core.ScorerTraceLoops, Limits: &core.TraceLimits{MaxInParent: count(3), MaxInARow: count(2)}}, nil,
			"no step ran more than 3 times under one parent or more than 2 times in a row"},
		{core.ScorerSpec{Type: core.ScorerTraceLimits, Limits: &core.TraceLimits{MaxSteps: count(20), MaxCalls: count(5),
			MaxErrors: count(0), MaxCostUSD: num(0.05), MaxDurationMS: &ms}}, nil,
			"the trace has at most 20 steps, at most 5 calls, at most 0 failed steps, a cost of at most $0.05 and a duration of at most 30000 ms"},
		{core.ScorerSpec{Type: core.ScorerTraceLimits}, nil, "the trace is held to no limit"},
		{core.ScorerSpec{Type: "future_check"}, nil, "a future_check check"},
	} {
		if got := checkSays(c.sc, c.rj); got != c.want {
			t.Errorf("checkSays(%s %+v) =\n %q\nwant\n %q", c.sc.Type, c.sc, got, c.want)
		}
	}
}

// TestTestedOfPairwise: a pairwise check is a judge check that never counts, even with every judge at gate, and a
// panel judge names its panel's models.
func TestTestedOfPairwise(t *testing.T) {
	ctx := context.Background()
	run := testedRun()
	run.Specs.Suite.Scorers = append(run.Specs.Suite.Scorers, core.ScorerSpec{Name: "versus", Type: core.ScorerPairwise, Judge: "versus"})
	run.Specs.Judges["versus"] = core.RunJudge{Version: 1, RubricVersion: 1,
		Spec: core.JudgeSpec{Rubric: "tone", Kind: core.JudgePairwise, Panel: []string{"large-1", "small-1"}}}
	st := &testedStore{runCases: 3, dsCases: 3, cals: map[string]*core.Calibration{
		"helpful/2": {Judge: "helpful", JudgeVersion: 2, RubricVersion: 3, JudgeModelVersion: 4, Status: core.JudgeGate},
		"versus/1":  {Judge: "versus", JudgeVersion: 1, RubricVersion: 1, Status: core.JudgeGate},
	}}
	got, err := testedOf(ctx, st, run)
	if err != nil || len(got.Checks) != 3 {
		t.Fatalf("tested %+v %v, want 3 checks", got, err)
	}
	if c := got.Checks[1]; !c.Counts || c.JudgeStatus != core.JudgeGate {
		t.Errorf("the judge at gate: %+v, want it counted", c)
	}
	if c := got.Checks[2]; c.Kind != core.CheckKindJudge || c.Type != core.ScorerPairwise || c.Counts ||
		c.JudgeStatus != core.JudgeGate || c.JudgeVersion != 1 || !slices.Equal(c.JudgeModels, []string{"large-1", "small-1"}) ||
		c.Says != "judge versus compares the answer with the baseline's" {
		t.Errorf("the pairwise check %+v, want a judge check that never counts, on the panel's models", c)
	}
}

// TestCheckSaysNumbers: a bound is written as a person reads it, never in exponent notation.
func TestCheckSaysNumbers(t *testing.T) {
	num := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		sc   core.ScorerSpec
		want string
	}{
		{core.ScorerSpec{Type: core.ScorerNumeric, Min: num(0), Max: num(1000000)}, "the answer is a number from 0 to 1000000"},
		{core.ScorerSpec{Type: core.ScorerLength, Max: num(2000000)}, "the answer is at most 2000000 characters long"},
		{core.ScorerSpec{Type: core.ScorerTraceLimits, Limits: &core.TraceLimits{MaxCostUSD: num(0.00005)}}, "the trace has a cost of at most $0.00005"},
	} {
		if got := checkSays(c.sc, nil); got != c.want {
			t.Errorf("checkSays(%s) = %q, want %q", c.sc.Type, got, c.want)
		}
	}
}
