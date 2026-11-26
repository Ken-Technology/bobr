// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A case's explanation and a run's diff. Held-out detail (a held-out case's results, held-out flips) is
// for callers that core.SeesHoldout only. This package never imports internal/eval, so diffRun repeats
// the one rule of the summary it needs: which held-out cases flip.

// caseExplain is explainResult's answer.
type caseExplain struct {
	Case    core.Case         `json:"case"`
	Results []core.EvalResult `json:"results"`
}

// runDiff is diffRun's answer.
type runDiff struct {
	RunID    string                 `json:"run_id"`
	Diffs    []core.PairedDiff      `json:"diffs"`
	Pairwise []core.PairwiseSummary `json:"pairwise"`
}

func (a *API) explainResult(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	ctx := r.Context()
	p, id, caseID := principal(r), r.PathValue("id"), r.PathValue("case")
	run, err := a.p.Store.GetEvalRun(ctx, p.Project, id)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	list, _, err := a.p.Store.ListResults(ctx, p.Project, core.EvalResultFilter{RunID: id, CaseID: caseID})
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if len(list) == 0 {
		a.writeEvalError(w, core.Errorf(core.ErrNotFound, "case %s has no result in run %s", caseID, id))
		return
	}
	if !core.SeesHoldout(p) && slices.ContainsFunc(list, func(res core.EvalResult) bool { return res.Split == core.SplitHoldout }) {
		a.writeEvalError(w, core.Errorf(core.ErrForbidden, "held-out case"))
		return
	}
	// GetResult opens the output and the scores' reasons; an output never stored stays absent. One past its
	// expiry is gone before the expire loop clears it: it and the reasons, the fields ExpireOutputs clears.
	now := a.p.Clock.Now()
	results := make([]core.EvalResult, 0, len(list))
	for _, res := range list {
		full, err := a.p.Store.GetResult(ctx, a.p.EvalKeys, p.Project, res.ID)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		if full.OutputExpiresAt != nil && !full.OutputExpiresAt.After(now) {
			full.Output = nil
			for i := range full.Scores {
				full.Scores[i].Reason = ""
			}
		}
		results = append(results, *full)
	}
	c, err := a.explainCase(ctx, run, caseID, list[0].Split)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, caseExplain{Case: c, Results: results})
}

// explainCase answers the case as the run's dataset held it at the run's dataset time. A run with no
// dataset, or a case its dataset no longer has, answers the case's id and split only.
func (a *API) explainCase(ctx context.Context, run *core.EvalRun, caseID, split string) (core.Case, error) {
	bare := core.Case{ID: caseID, Split: split}
	if run.Dataset == "" || run.DatasetAsOf == nil {
		return bare, nil
	}
	cases, _, err := a.p.Store.ListCases(ctx, a.p.EvalKeys, run.Project, run.Dataset,
		core.CaseFilter{AsOf: *run.DatasetAsOf, IDs: []string{caseID}})
	switch {
	case errors.Is(err, core.ErrNotFound):
		return bare, nil
	case err != nil:
		return core.Case{}, err
	case len(cases) == 0:
		return bare, nil
	}
	return cases[0], nil
}

func (a *API) diffRun(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	p := principal(r)
	run, err := a.p.Store.GetEvalRun(r.Context(), p.Project, r.PathValue("id"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	ans := runDiff{RunID: run.ID, Diffs: []core.PairedDiff{}, Pairwise: []core.PairwiseSummary{}}
	if run.Summary != nil {
		redactRun(run, p) // the stored diffs list no held-out flip; this keeps it so for a summary that did
		if len(run.Summary.Diffs) > 0 {
			ans.Diffs = run.Summary.Diffs
		}
		if len(run.Summary.Pairwise) > 0 {
			ans.Pairwise = run.Summary.Pairwise
		}
	}
	if core.SeesHoldout(p) && len(ans.Diffs) > 0 {
		if err := a.addHoldoutFlips(r.Context(), run, ans.Diffs); err != nil {
			a.writeEvalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, ans)
}

// addHoldoutFlips lists each diff's held-out flips, read from the run's held-out results by the summary's
// rule: a case's score is the mean of its scored repeats, a side passes at the suite's item_pass or above,
// and a case both sides scored flips when one side passes and the other does not. The flips end in case
// id order.
func (a *API) addHoldoutFlips(ctx context.Context, run *core.EvalRun, diffs []core.PairedDiff) error {
	results, _, err := a.p.Store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ID, Split: core.SplitHoldout})
	if err != nil {
		return err
	}
	itemPass := 0.5
	if run.Specs.Suite != nil {
		itemPass = run.Specs.Suite.ItemPassOrDefault()
	}
	type sum struct {
		total float64
		n     int
	}
	scores := map[string]map[string]*sum{} // candidate, then case id
	for _, res := range results {
		if res.State != core.StateScored || res.Score == nil {
			continue
		}
		byCase := scores[res.Candidate]
		if byCase == nil {
			byCase = map[string]*sum{}
			scores[res.Candidate] = byCase
		}
		s := byCase[res.CaseID]
		if s == nil {
			s = &sum{}
			byCase[res.CaseID] = s
		}
		s.total += *res.Score
		s.n++
	}
	for i := range diffs {
		d := &diffs[i]
		listed := map[string]bool{}
		for _, f := range d.Flips {
			listed[f.CaseID] = true
		}
		base := scores[d.Baseline]
		for caseID, sa := range scores[d.Candidate] {
			sb := base[caseID]
			if sb == nil || listed[caseID] {
				continue
			}
			passA, passB := sa.total/float64(sa.n) >= itemPass, sb.total/float64(sb.n) >= itemPass
			if passA == passB {
				continue
			}
			passes := d.Baseline
			if passA {
				passes = d.Candidate
			}
			d.Flips = append(d.Flips, core.Flip{CaseID: caseID, Split: core.SplitHoldout, Passes: passes})
		}
		slices.SortStableFunc(d.Flips, func(x, y core.Flip) int { return strings.Compare(x.CaseID, y.CaseID) })
	}
	return nil
}
