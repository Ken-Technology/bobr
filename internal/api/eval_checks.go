// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// runChecks answers GET /admin/v1/eval/runs/{id}/checks: the run's results by check. The answer names no case and
// holds no case text, so it has no held-out rule.
func (a *API) runChecks(w http.ResponseWriter, r *http.Request) {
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
	itemPass := 0.5
	if s := run.Specs.Suite; s != nil {
		itemPass = s.ItemPassOrDefault()
	}
	totals, err := a.p.Store.RunCheckTotals(r.Context(), p.Project, run.ID, itemPass)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runCheckRows(run, itemPass, totals))
}

// checkKey names one check: a scorer's name, its criterion ("" for a code check) and the scores' source.
type checkKey struct{ name, criterion, source string }

// runCheckRows lays the totals out: the suite's checks in suite order, a judge's or pairwise scorer's criteria in
// the order of the rubric the run copied, each listed even with no score; then every other check the results carry,
// by name, criterion and source. Each row has one side per candidate in run order; a total of a candidate the run
// does not have is left out.
func runCheckRows(run *core.EvalRun, itemPass float64, totals []core.RunCheckTotal) core.RunCheckResults {
	byKey := map[checkKey]map[string]core.RunCheckTotal{}
	for _, t := range totals {
		k := checkKey{t.Name, t.Criterion, t.Source}
		if byKey[k] == nil {
			byKey[k] = map[string]core.RunCheckTotal{}
		}
		byKey[k][t.Candidate] = t
	}
	var keys []checkKey
	seen := map[checkKey]bool{}
	add := func(k checkKey) {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	if s := run.Specs.Suite; s != nil {
		for _, sc := range s.Scorers {
			if sc.Type != core.ScorerJudge && sc.Type != core.ScorerPairwise {
				add(checkKey{sc.Name, "", core.ScoreSourceCode})
				continue
			}
			for _, c := range run.Specs.Judges[sc.Judge].Rubric.Criteria {
				add(checkKey{sc.Name, c.Name, core.ScoreSourceJudge})
			}
		}
	}
	var rest []checkKey
	for k := range byKey {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	slices.SortFunc(rest, func(a, b checkKey) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.criterion, b.criterion), cmp.Compare(a.source, b.source))
	})
	keys = append(keys, rest...)

	out := core.RunCheckResults{Run: run.ID, ItemPass: itemPass, Checks: make([]core.RunCheckRow, 0, len(keys))}
	for _, k := range keys {
		row := core.RunCheckRow{Name: k.name, Criterion: k.criterion, Kind: checkKindOf(k.source),
			Sides: make([]core.RunCheckSide, 0, len(run.Candidates))}
		for _, c := range run.Candidates {
			t := byKey[k][c.Raw]
			row.Sides = append(row.Sides, core.RunCheckSide{Candidate: c.Raw, Cases: t.Cases, Passed: t.Passed, Errors: t.Errors, Mean: t.Mean})
		}
		out.Checks = append(out.Checks, row)
	}
	return out
}

// checkKindOf answers the check kind of a score source: people for people's labels, else the source's own name.
func checkKindOf(source string) string {
	switch source {
	case core.ScoreSourceHuman:
		return core.CheckKindPeople
	case core.ScoreSourceJudge:
		return core.CheckKindJudge
	case core.ScoreSourceFeedback:
		return core.CheckKindFeedback
	case core.ScoreSourceImported:
		return core.CheckKindImported
	}
	return core.CheckKindCode
}
