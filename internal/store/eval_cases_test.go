// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// rcResult is one result of run r on caseID: scored with score; with score nil, a grader error when status is
// ok and a generation error when it is error.
func rcResult(r *core.EvalRun, caseID, cand string, repeat int, status string, score *float64) core.EvalResult {
	res := core.EvalResult{ID: core.ResultID(r.ID, caseID, cand, repeat), RunID: r.ID, Project: r.Project, CaseID: caseID,
		Candidate: cand, Repeat: repeat, Split: core.CaseSplit(caseID), Status: status}
	out := &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: caseID + " by " + cand}}, FinishReason: "stop"}
	switch {
	case status == core.ResultError:
		res.ErrorKind = "vendor_error"
	case score == nil:
		res.State, res.Output = core.StateGraderError, out
		res.Scores = []core.Score{{Name: "non-empty", Source: core.ScoreSourceCode, State: core.StateGraderError, Reason: "no answer"}}
	default:
		res.State, res.Score, res.Output = core.StateScored, score, out
		res.Scores = []core.Score{{Name: "non-empty", Source: core.ScoreSourceCode, State: core.StateScored, Value: score, Reason: "checked"}}
	}
	return res
}

// rcRun is runFixture (variant:default against the baseline stable, item_pass 0.5) with stable passing every case
// and variant:default: c01 1 and 1; c02 0 and 1 (mean 0.5, a pass); c03 0 and 0 (changed, failed); c04 a grader
// error and 1 (errors, a pass); c05 a generation error and 0 (changed, failed, errors); c09, held out, 0.
func rcRun(t *testing.T, st *store.PG, keys core.EvalKeys) *core.EvalRun {
	t.Helper()
	r := runFixture(t, st)
	one, zero := 1.0, 0.0
	var results []core.EvalResult
	for _, c := range []string{"c01", "c02", "c03", "c04", "c05", "c09"} {
		results = append(results, rcResult(r, c, "stable", 0, core.ResultOK, &one))
	}
	v := "variant:default"
	results = append(results,
		rcResult(r, "c01", v, 0, core.ResultOK, &one), rcResult(r, "c01", v, 1, core.ResultOK, &one),
		rcResult(r, "c02", v, 0, core.ResultOK, &zero), rcResult(r, "c02", v, 1, core.ResultOK, &one),
		rcResult(r, "c03", v, 0, core.ResultOK, &zero), rcResult(r, "c03", v, 1, core.ResultOK, &zero),
		rcResult(r, "c04", v, 0, core.ResultOK, nil), rcResult(r, "c04", v, 1, core.ResultOK, &one),
		rcResult(r, "c05", v, 0, core.ResultError, nil), rcResult(r, "c05", v, 1, core.ResultOK, &zero),
		rcResult(r, "c09", v, 0, core.ResultOK, &zero),
	)
	if _, err := st.PutResults(context.Background(), keys, results); err != nil {
		t.Fatal(err)
	}
	return r
}

func rcIDs(p core.RunCaseStatePage) []string {
	var ids []string
	for _, c := range p.Cases {
		ids = append(ids, c.CaseID)
	}
	return ids
}

func TestRunCaseStates(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := rcRun(t, st, keys)
	read := func(q core.RunCaseQuery) core.RunCaseStatePage {
		t.Helper()
		q.ItemPass = 0.5
		if q.Baseline == "" {
			q.Baseline = "stable"
		}
		page, err := st.RunCaseStates(ctx, "demo", r.ID, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	page := read(core.RunCaseQuery{Holdout: true})
	if want := (core.RunCaseCounts{All: 6, Changed: 3, Failed: 3, Errors: 2}); page.Counts != want {
		t.Errorf("counts %+v, want %+v", page.Counts, want)
	}
	if ids := rcIDs(page); !slices.Equal(ids, []string{"c01", "c02", "c03", "c04", "c05", "c09"}) || page.NextCursor != "" {
		t.Fatalf("cases %v cursor %q, want c01..c05 and c09 and no cursor", ids, page.NextCursor)
	}
	c02, c04, c05 := page.Cases[1], page.Cases[3], page.Cases[4]
	if c02.Changed || c02.Failed || c02.Errors || len(c02.Sides) != 2 || c02.Sides[0].Candidate != "stable" ||
		c02.Sides[1].Score == nil || *c02.Sides[1].Score != 0.5 {
		t.Errorf("c02 %+v, want variant:default's mean 0.5, a pass, after stable", c02)
	}
	if s := c04.Sides[1]; c04.Changed || c04.Failed || !c04.Errors || !s.GraderError || s.Errored || s.Status != core.ResultOK || *s.Score != 1 {
		t.Errorf("c04 %+v, want a grader error that still passes on its scored repeat", c04)
	}
	if s := c05.Sides[1]; !c05.Changed || !c05.Failed || !c05.Errors || !s.Errored || s.Status != core.ResultError || *s.Score != 0 {
		t.Errorf("c05 %+v, want an errored repeat 0 and a failing repeat 1", c05)
	}
	if page.Cases[5].Split != core.SplitHoldout {
		t.Errorf("c09 split %s, want holdout", page.Cases[5].Split)
	}

	hidden := read(core.RunCaseQuery{})
	if want := (core.RunCaseCounts{All: 5, Changed: 2, Failed: 2, Errors: 2, Hidden: 1}); hidden.Counts != want || slices.Contains(rcIDs(hidden), "c09") {
		t.Errorf("without held-out: counts %+v cases %v, want %+v and no c09", hidden.Counts, rcIDs(hidden), want)
	}

	for show, want := range map[string][]string{
		core.RunCasesChanged: {"c03", "c05", "c09"}, core.RunCasesFailed: {"c03", "c05", "c09"},
		core.RunCasesErrors: {"c04", "c05"}, core.RunCasesAll: {"c01", "c02", "c03", "c04", "c05", "c09"},
	} {
		if got := read(core.RunCaseQuery{Holdout: true, Show: show}); !slices.Equal(rcIDs(got), want) || got.Counts.All != 6 {
			t.Errorf("show %s: %v counts %+v, want %v and the counts of every case", show, rcIDs(got), got.Counts, want)
		}
	}

	first := read(core.RunCaseQuery{Holdout: true, Show: core.RunCasesFailed, Limit: 2})
	if !slices.Equal(rcIDs(first), []string{"c03", "c05"}) || first.NextCursor == "" {
		t.Fatalf("first page %v cursor %q, want c03 c05 and a cursor", rcIDs(first), first.NextCursor)
	}
	rest := read(core.RunCaseQuery{Holdout: true, Show: core.RunCasesFailed, Limit: 2, Cursor: first.NextCursor})
	if !slices.Equal(rcIDs(rest), []string{"c09"}) || rest.NextCursor != "" {
		t.Fatalf("next page %v cursor %q, want c09 and no cursor", rcIDs(rest), rest.NextCursor)
	}
	if _, err := st.RunCaseStates(ctx, "demo", r.ID, core.RunCaseQuery{ItemPass: 0.5, Cursor: "c03"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a cursor it did not write: %v, want invalid", err)
	}
	if none := read(core.RunCaseQuery{Holdout: true, Baseline: "variant:none"}); none.Counts.Changed != 0 {
		t.Errorf("a baseline with no result: %d changed, want 0", none.Counts.Changed)
	}
}

// A case with one held-out result is held out, so a caller that may not see held-out cases does not see it.
func TestRunCaseStatesHeldOutByAnyResult(t *testing.T) {
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	one := 1.0
	dev, held := rcResult(r, "c01", "stable", 0, core.ResultOK, &one), rcResult(r, "c01", "variant:default", 0, core.ResultOK, &one)
	dev.Split, held.Split = core.SplitDev, core.SplitHoldout
	if _, err := st.PutResults(context.Background(), keys, []core.EvalResult{dev, held}); err != nil {
		t.Fatal(err)
	}
	page, err := st.RunCaseStates(context.Background(), "demo", r.ID, core.RunCaseQuery{ItemPass: 0.5, Baseline: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.RunCaseCounts{Hidden: 1}); page.Counts != want || len(page.Cases) != 0 {
		t.Errorf("counts %+v cases %v, want %+v and no case", page.Counts, rcIDs(page), want)
	}
}

func TestRunCaseResults(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := rcRun(t, st, keys)
	got, err := st.RunCaseResults(ctx, keys, "demo", r.ID, []string{"c05", "c01"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, res := range got {
		names = append(names, res.CaseID+" "+res.Candidate)
		if res.Repeat != 0 {
			t.Errorf("%s %s repeat %d, want repeat 0 only", res.CaseID, res.Candidate, res.Repeat)
		}
	}
	if !slices.Equal(names, []string{"c01 stable", "c01 variant:default", "c05 stable", "c05 variant:default"}) {
		t.Fatalf("results %q, want repeat 0 of each side by case then candidate", names)
	}
	if c := got[0]; c.Output == nil || c.Output.Content[0].Text != "c01 by stable" || len(c.Scores) != 1 || c.Scores[0].Reason != "checked" {
		t.Errorf("c01 stable %+v, want its output and its score's reason opened", c)
	}
	if c := got[3]; c.Status != core.ResultError || c.ErrorKind != "vendor_error" || c.Output != nil || len(c.Scores) != 0 {
		t.Errorf("c05 variant:default %+v, want the error with no output and no score", c)
	}
	if none, err := st.RunCaseResults(ctx, keys, "demo", r.ID, nil); err != nil || len(none) != 0 {
		t.Errorf("no case ids: %v %v, want none", none, err)
	}
}

// TestRunCaseStatesOnTheCodeScore: with Measure code_score a side's mean is over its code scores, so a case whose judge
// pulled the full score under item_pass while its code checks pass is a pass, and a case whose code checks fail is a
// failure whatever its full score; a repeat with no code score is left out of the mean, a grader error included.
func TestRunCaseStatesOnTheCodeScore(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	scored := func(caseID, cand string, repeat int, full, code *float64, state string) core.EvalResult {
		res := rcResult(r, caseID, cand, repeat, core.ResultOK, full)
		res.CodeScore = code
		if state != "" {
			res.State = state
		}
		return res
	}
	one, zero, low := 1.0, 0.0, 0.2
	v := "variant:default"
	// variant:default: on c01 the judge fails it and the code checks pass; on c02 the code checks fail it; on c03
	// repeat 0 is a grader error with a code score and repeat 1 has no code score.
	results := []core.EvalResult{
		scored("c01", "stable", 0, &one, &one, ""), scored("c02", "stable", 0, &one, &one, ""), scored("c03", "stable", 0, &one, &one, ""),
		scored("c01", v, 0, &low, &one, ""), scored("c02", v, 0, &one, &zero, ""),
		scored("c03", v, 0, nil, &one, core.StateGraderError), scored("c03", v, 1, &one, nil, ""),
	}
	if _, err := st.PutResults(ctx, keys, results); err != nil {
		t.Fatal(err)
	}
	read := func(measure string) core.RunCaseStatePage {
		t.Helper()
		page, err := st.RunCaseStates(ctx, "demo", r.ID, core.RunCaseQuery{ItemPass: 0.5, Measure: measure, Baseline: "stable", Holdout: true})
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	full := read(core.MeasureScore)
	if want := (core.RunCaseCounts{All: 3, Changed: 1, Failed: 1, Errors: 1}); full.Counts != want || !full.Cases[0].Failed || full.Cases[1].Failed {
		t.Errorf("on the score: counts %+v cases %+v, want c01 failed and changed, c02 passed", full.Counts, full.Cases)
	}
	code := read(core.MeasureCodeScore)
	if want := (core.RunCaseCounts{All: 3, Changed: 1, Failed: 1, Errors: 1}); code.Counts != want {
		t.Errorf("on the code score: counts %+v, want %+v", code.Counts, want)
	}
	c01, c02, c03 := code.Cases[0], code.Cases[1], code.Cases[2]
	if s := c01.Sides[1]; c01.Failed || c01.Changed || s.Candidate != v || s.Score == nil || *s.Score != 1 {
		t.Errorf("c01 on the code score %+v, want a pass at 1 that did not change", c01)
	}
	if s := c02.Sides[1]; !c02.Failed || !c02.Changed || s.Score == nil || *s.Score != 0 {
		t.Errorf("c02 on the code score %+v, want a failure at 0 that changed", c02)
	}
	if s := c03.Sides[1]; c03.Failed || !c03.Errors || s.Score == nil || *s.Score != 1 {
		t.Errorf("c03 on the code score %+v, want the mean of the one code score, 1, and the grader error kept", c03)
	}
}

// TestRunCaseErrorsOnTheCodeScore: while the code score counts, a case errs only on a generation error or a code check
// that could not grade, as its answer lists them: a judge that could not grade is shown on the case, not counted.
// On the full score it counts.
func TestRunCaseErrorsOnTheCodeScore(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	one := 1.0
	v := "variant:default"
	// c01: the code check scored 1 and the judge could not grade, so the cascade's state is a grader error.
	judged := rcResult(r, "c01", v, 0, core.ResultOK, &one)
	judged.State, judged.Score, judged.CodeScore = core.StateGraderError, nil, &one
	judged.Scores = append(judged.Scores, core.Score{Name: "helpful", Source: core.ScoreSourceJudge, Judge: "helpful",
		State: core.StateGraderError, Reason: "the judge answered text that is not JSON"})
	// c02: the code check could not grade.
	results := []core.EvalResult{
		rcResult(r, "c01", "stable", 0, core.ResultOK, &one), rcResult(r, "c02", "stable", 0, core.ResultOK, &one),
		judged, rcResult(r, "c02", v, 0, core.ResultOK, nil),
	}
	if _, err := st.PutResults(ctx, keys, results); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		measure string
		errors  []string
	}{
		{core.MeasureCodeScore, []string{"c02"}},
		{core.MeasureScore, []string{"c01", "c02"}},
	} {
		page, err := st.RunCaseStates(ctx, "demo", r.ID, core.RunCaseQuery{ItemPass: 0.5, Measure: tc.measure, Baseline: "stable",
			Holdout: true, Show: core.RunCasesErrors})
		if err != nil {
			t.Fatal(err)
		}
		if page.Counts.Errors != len(tc.errors) || !slices.Equal(rcIDs(page), tc.errors) {
			t.Errorf("on %s: %d errors %v, want %v", tc.measure, page.Counts.Errors, rcIDs(page), tc.errors)
		}
	}
}

// TestRunCaseErrorsOnTheCodeScoreKeepGenerationErrors: while the code score counts, a generation error is still an
// error case, as it was before a judge's grader error stopped counting there.
func TestRunCaseErrorsOnTheCodeScoreKeepGenerationErrors(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	r := runFixture(t, st)
	one := 1.0
	v := "variant:default"
	results := []core.EvalResult{
		rcResult(r, "c01", "stable", 0, core.ResultOK, &one), rcResult(r, "c02", "stable", 0, core.ResultOK, &one),
		rcResult(r, "c01", v, 0, core.ResultError, nil), rcResult(r, "c02", v, 0, core.ResultOK, &one),
	}
	if _, err := st.PutResults(ctx, keys, results); err != nil {
		t.Fatal(err)
	}
	page, err := st.RunCaseStates(ctx, "demo", r.ID, core.RunCaseQuery{ItemPass: 0.5, Measure: core.MeasureCodeScore, Baseline: "stable",
		Holdout: true, Show: core.RunCasesErrors})
	if err != nil {
		t.Fatal(err)
	}
	if page.Counts.Errors != 1 || !slices.Equal(rcIDs(page), []string{"c01"}) {
		t.Errorf("on the code score: %d errors %v, want the generation error c01 alone", page.Counts.Errors, rcIDs(page))
	}
}
