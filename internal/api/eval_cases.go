// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// A run's cases, one row each, for the cases table: GET /admin/v1/eval/runs/{id}/cases. Held-out cases are for
// callers that core.SeesHoldout only; the others get how many are hidden. Pass and fail read the score the run's
// verdicts read (measure): the code score while a judge does not count.

const (
	defaultRunCases = 50
	maxRunCases     = 200
)

var runCaseShows = []string{core.RunCasesAll, core.RunCasesChanged, core.RunCasesFailed, core.RunCasesErrors}

func (a *API) listRunCases(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	ctx := r.Context()
	p, id := principal(r), r.PathValue("id")
	run, err := a.p.Store.GetEvalRun(ctx, p.Project, id)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	show, ok := evalEnum(w, r, "show", runCaseShows)
	if !ok {
		return
	}
	limit, ok := evalLimit(w, r, defaultRunCases, maxRunCases)
	if !ok {
		return
	}
	itemPass, base := 0.5, ""
	if run.Specs.Suite != nil {
		itemPass = run.Specs.Suite.ItemPassOrDefault()
	}
	if len(run.Candidates) > 0 {
		base = cmp.Or(run.Baseline, run.Candidates[0].Raw)
	}
	measure, err := caseMeasure(ctx, a.p.Store, run)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	page, err := a.p.Store.RunCaseStates(ctx, p.Project, id, core.RunCaseQuery{ItemPass: itemPass, Measure: measure, Baseline: base,
		Show: show, Holdout: core.SeesHoldout(p), Cursor: r.URL.Query().Get("cursor"), Limit: limit})
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	ids := make([]string, len(page.Cases))
	for i, c := range page.Cases {
		ids[i] = c.CaseID
	}
	results, err := a.p.Store.RunCaseResults(ctx, a.p.EvalKeys, p.Project, id, ids)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	cases, err := a.runCaseInputs(ctx, run, ids)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	out := runCasePage(run, page, results, cases, itemPass, measure, a.p.Clock.Now())
	out.Measure = measure
	writeJSON(w, http.StatusOK, out)
}

// caseMeasure is the score a run's cases pass or fail on, as its verdicts read it: the code score while a judge
// does not count and the suite has a code check, else the full score.
func caseMeasure(ctx context.Context, st core.Store, run *core.EvalRun) (string, error) {
	if run.Specs.Suite == nil || !evalgate.HasCodeScorer(*run.Specs.Suite) {
		return core.MeasureScore, nil
	}
	count, _, err := evalgate.JudgesCount(ctx, st, run)
	if err != nil || count {
		return core.MeasureScore, err
	}
	return core.MeasureCodeScore, nil
}

// runCaseInputs answers the cases ids as the run's dataset held them at the run's dataset time, by id; none for
// a run with no dataset or a dataset that is gone, as explainCase answers.
func (a *API) runCaseInputs(ctx context.Context, run *core.EvalRun, ids []string) (map[string]core.Case, error) {
	out := map[string]core.Case{}
	if run.Dataset == "" || run.DatasetAsOf == nil || len(ids) == 0 {
		return out, nil
	}
	cases, _, err := a.p.Store.ListCases(ctx, a.p.EvalKeys, run.Project, run.Dataset, core.CaseFilter{AsOf: *run.DatasetAsOf, IDs: ids})
	switch {
	case errors.Is(err, core.ErrNotFound):
		return out, nil
	case err != nil:
		return nil, err
	}
	for _, c := range cases {
		out[c.ID] = c
	}
	return out, nil
}

// runCasePage builds the answer: each case of the page with its question, its expected answer and each side's
// answer, in the run's candidate order.
func runCasePage(run *core.EvalRun, page core.RunCaseStatePage, results []core.EvalResult, cases map[string]core.Case,
	itemPass float64, measure string, now time.Time) core.RunCasePage {
	first := make(map[[2]string]*core.EvalResult, len(results)) // by case id and candidate
	for i := range results {
		first[[2]string{results[i].CaseID, results[i].Candidate}] = &results[i]
	}
	out := core.RunCasePage{Counts: page.Counts, Cases: make([]core.RunCaseRow, 0, len(page.Cases)), NextCursor: page.NextCursor}
	for _, st := range page.Cases {
		row := core.RunCaseRow{Case: st.CaseID, Split: st.Split, Changed: st.Changed, Answers: []core.CaseAnswer{}}
		if c, ok := cases[st.CaseID]; ok {
			row.Input, row.Expected = core.RequestLine(c.Input), core.ExpectedLine(c.Expected)
		}
		for _, cand := range run.Candidates {
			if i := slices.IndexFunc(st.Sides, func(s core.RunCaseSide) bool { return s.Candidate == cand.Raw }); i >= 0 {
				row.Answers = append(row.Answers, caseAnswer(st.Sides[i], first[[2]string{st.CaseID, cand.Raw}], itemPass, measure, now))
			}
		}
		out.Cases = append(out.Cases, row)
	}
	return out
}

// caseAnswer is one side's answer to a case: its score and pass from all its repeats, the rest from repeat 0
// (res, nil when the store has none). failed lists the counted checks scored below item_pass, grader_errors those
// that could not grade; while the code score counts (measure), a judge's checks are in neither. Past its expiry, the
// output and the judges' reasons are left out, as explain leaves them out.
func caseAnswer(side core.RunCaseSide, res *core.EvalResult, itemPass float64, measure string, now time.Time) core.CaseAnswer {
	a := core.CaseAnswer{Candidate: side.Candidate, Status: side.Status, Score: side.Score}
	if side.Errored {
		a.Status = core.ResultError
	}
	if side.Score != nil {
		passed := *side.Score >= itemPass
		a.Passed = &passed
	}
	if res == nil {
		return a
	}
	a.Result, a.Error = res.ID, res.ErrorKind
	expired := res.OutputExpiresAt != nil && !res.OutputExpiresAt.After(now)
	if !expired && res.Status != core.ResultError { // a failed generation has no answer, whatever a client posted with it
		a.FirstLine = core.ResponseLine(res.Output)
	}
	for _, sc := range res.Scores {
		if sc.Source != core.ScoreSourceCode && sc.Source != core.ScoreSourceJudge {
			continue // people's, feedback and imported scores are not the suite's checks
		}
		name := sc.Name
		if sc.Criterion != "" {
			name += "/" + sc.Criterion
		}
		switch {
		case measure == core.MeasureCodeScore && sc.Source == core.ScoreSourceJudge:
			// While the code score counts, a judge's check is shown, not counted: it neither fails the answer nor
			// leaves it ungraded. Its reason is still listed below.
		case sc.State == core.StateGraderError:
			if !slices.Contains(a.GraderErrors, name) {
				a.GraderErrors = append(a.GraderErrors, name)
			}
		case sc.State == core.StateScored && sc.Value != nil && *sc.Value < itemPass:
			if !slices.Contains(a.Failed, name) {
				a.Failed = append(a.Failed, name)
			}
		}
		if sc.Source == core.ScoreSourceJudge && sc.Reason != "" && !expired {
			a.Reasons = append(a.Reasons, core.JudgeReason{Judge: sc.Judge, Criterion: sc.Criterion, Choice: sc.Choice, Reason: sc.Reason})
		}
	}
	return a
}
