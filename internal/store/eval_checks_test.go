// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRunCheckTotals sums a run's scores by candidate and check: a case's value is the mean over its scored repeats,
// a grader error on any repeat marks the case, and scores of another run do not count.
func TestRunCheckTotals(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	other := runFixture(t, st)
	ptr := func(v float64) *float64 { return &v }
	res := func(run *core.EvalRun, caseID, cand string, repeat int, scores ...core.Score) core.EvalResult {
		return core.EvalResult{ID: core.ResultID(run.ID, caseID, cand, repeat), RunID: run.ID, Project: run.Project, CaseID: caseID,
			Candidate: cand, Repeat: repeat, Split: core.SplitDev, Status: core.ResultOK, Score: ptr(1), State: core.StateScored,
			Output: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "an answer"}}, FinishReason: "stop"},
			Scores: scores}
	}
	code := func(v float64) core.Score {
		return core.Score{Name: "non-empty", Source: core.ScoreSourceCode, State: core.StateScored, Value: ptr(v)}
	}
	judge := func(v float64) core.Score {
		return core.Score{Name: "helpful", Criterion: "ok", Source: core.ScoreSourceJudge, Judge: "helpful", JudgeVersion: 2,
			State: core.StateScored, Choice: "yes", Value: ptr(v)}
	}
	graderError := core.Score{Name: "helpful", Criterion: "ok", Source: core.ScoreSourceJudge, Judge: "helpful", JudgeVersion: 2,
		State: core.StateGraderError, Reason: "no answer in the menu"}
	unscored := core.Score{Name: "non-empty", Source: core.ScoreSourceCode, State: core.StateUnscored, Reason: "no expected answer"}
	if _, err := st.PutResults(ctx, keys, []core.EvalResult{
		// c01: 1 then 0 over two repeats, a case value of 0.5, which passes at 0.5; the judge errs once.
		res(r, "c01", "variant:default", 0, code(1), judge(1)),
		res(r, "c01", "variant:default", 1, code(0), graderError),
		// c02: 0, which fails.
		res(r, "c02", "variant:default", 0, code(0), judge(0)),
		// c03: unscored: no case value.
		res(r, "c03", "variant:default", 0, unscored),
		res(r, "c01", "stable", 0, code(1)),
		res(other, "c01", "stable", 0, code(0)),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := st.RunCheckTotals(ctx, "demo", r.ID, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.RunCheckTotal{
		{Candidate: "stable", Name: "non-empty", Source: core.ScoreSourceCode, Cases: 1, Passed: 1, Mean: ptr(1)},
		{Candidate: "variant:default", Name: "helpful", Criterion: "ok", Source: core.ScoreSourceJudge, Cases: 2, Passed: 1, Errors: 1, Mean: ptr(0.5)},
		{Candidate: "variant:default", Name: "non-empty", Source: core.ScoreSourceCode, Cases: 2, Passed: 1, Mean: ptr(0.25)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunCheckTotals =\n%+v\nwant\n%+v", got, want)
	}
	if got, err := st.RunCheckTotals(ctx, "demo", r.ID, 0.6); err != nil || len(got) != 3 || got[2].Passed != 0 || got[1].Passed != 1 {
		t.Errorf("at item_pass 0.6 no case of variant:default passes the code check (0.5 and 0) and one passes the judge (1): %+v %v", got, err)
	}
	if got, err := st.RunCheckTotals(ctx, "other", r.ID, 0.5); err != nil || len(got) != 0 {
		t.Errorf("another project: %+v %v, want none", got, err)
	}
	if got, err := st.RunCheckTotals(ctx, "demo", "not-a-uuid", 0.5); err != nil || len(got) != 0 {
		t.Errorf("an id that is not a UUID: %+v %v, want none", got, err)
	}
}
