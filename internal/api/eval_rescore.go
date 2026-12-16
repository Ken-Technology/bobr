// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The rescore: a new run of kind rescore that scores a run's kept outputs again with the suite's
// scorers as they are now, calling no candidate. The eval service checks the parent and plans the items.

const maxRescoreBody = 1 << 10

// rescoreRun answers POST /admin/v1/eval/runs/{id}/rescore, body {"fresh": false, "cap_usd": 0}, both
// optional: it starts the rescore of the run as the caller, on the run's suite name, split, sample,
// repeats, candidates and baseline, and answers the new run as startRun does. With dry_run=true it answers
// the rescore's preview (previewRun) and starts nothing.
func (a *API) rescoreRun(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	dryRun, err := queryBool(r, "dry_run")
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var in struct {
		Fresh  bool    `json:"fresh"`
		CapUSD float64 `json:"cap_usd"`
	}
	if err := readBatchBody(w, r, maxRescoreBody, true, &in); err != nil {
		a.writeEvalError(w, err)
		return
	}
	p := principal(r)
	parent, err := a.p.Store.GetEvalRun(r.Context(), p.Project, r.PathValue("id"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if parent.Kind != core.RunKindRun && parent.Kind != core.RunKindRescore {
		a.writeEvalError(w, core.Errorf(core.ErrInvalid, "only runs of kind run or rescore can be re-scored"))
		return
	}
	start := core.StartRun{Kind: core.RunKindRescore, Suite: parent.Suite, Baseline: parent.Baseline, Split: parent.Split,
		Repeats: parent.Repeats, CapUSD: in.CapUSD, Sample: parent.SampleN, Seed: parent.SampleSeed, Fresh: in.Fresh, Parent: parent.ID}
	for _, c := range parent.Candidates {
		if c.Raw != parent.Baseline { // Start puts the baseline first again
			start.Candidates = append(start.Candidates, c.Raw)
		}
		// A settings:<file> candidate is given its file again, as the parent read it.
		if c.Kind == core.CandidateSettings && c.File != "" && c.Override != nil {
			text, err := json.Marshal(c.Override)
			if err != nil {
				a.writeEvalError(w, err)
				return
			}
			if start.Files == nil {
				start.Files = map[string]string{}
			}
			start.Files[c.File] = string(text)
		}
	}
	if dryRun {
		a.previewRun(w, r, p, start)
		return
	}
	run, err := a.p.Evals.Start(r.Context(), p, start)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, redactRun(run, p))
}
