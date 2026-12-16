// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Runs and their results. Each handler answers a.notBuilt while no eval service is set. Held-out
// per-case detail (held-out result rows, held-out flips in a summary's diffs) is for callers that
// core.SeesHoldout only.

const (
	maxStartRunBody = 8 << 20 // a start request carries the text of its candidates' files
	maxListRuns     = 200
	maxListResults  = 1000
)

var (
	runKinds = []string{core.RunKindRun, core.RunKindCalibration, core.RunKindBackfill, core.RunKindOnline,
		core.RunKindRescore, core.RunKindImport, core.RunKindTraceBackfill, core.RunKindTraceOnline}
	runStatuses    = []string{core.RunRunning, core.RunPaused, core.RunDone, core.RunStopped, core.RunFailed}
	resultStatuses = []string{core.ResultOK, core.ResultError, core.ResultReused, core.ResultSkipped}
)

// evalLimit reads the query limit: def when absent, else a whole number from 1 to most. ok is false,
// with the answer written, for any other value.
func evalLimit(w http.ResponseWriter, r *http.Request, def, most int) (int, bool) {
	n, ok := queryLimit(r.URL.Query().Get("limit"), most)
	switch {
	case !ok:
		adminBadRequest(w, "limit must be 1 to "+strconv.Itoa(most))
		return 0, false
	case n == 0:
		return def, true
	}
	return n, true
}

// evalEnum reads a query value that must be "" or one of allowed. ok is false, with the answer
// written, for any other value.
func evalEnum(w http.ResponseWriter, r *http.Request, name string, allowed []string) (string, bool) {
	v := r.URL.Query().Get(name)
	if v != "" && !slices.Contains(allowed, v) {
		adminBadRequest(w, name+" must be one of "+evalJoinOr(allowed))
		return "", false
	}
	return v, true
}

// evalJoinOr writes a, b or c.
func evalJoinOr(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	out := words[0]
	for _, w := range words[1 : len(words)-1] {
		out += ", " + w
	}
	return out + " or " + words[len(words)-1]
}

func (a *API) listRuns(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	f := core.RunFilter{Suite: q.Get("suite"), Operation: q.Get("operation"), Tenant: q.Get("tenant"), Cursor: q.Get("cursor")}
	if f.Operation != "" && !core.ValidName(f.Operation) {
		adminBadRequest(w, "operation must be an operation name")
		return
	}
	if !core.ValidTenant(f.Tenant) {
		adminBadRequest(w, "tenant must be at most 256 bytes of plain text, with no space at either end")
		return
	}
	var ok bool
	if f.Kind, ok = evalEnum(w, r, "kind", runKinds); !ok {
		return
	}
	if f.Status, ok = evalEnum(w, r, "status", runStatuses); !ok {
		return
	}
	if f.Limit, ok = evalLimit(w, r, 0, maxListRuns); !ok {
		return
	}
	p := principal(r)
	// A run keeps the operation name its suite had when it ran: the filter follows the operation's former names, and
	// the list answers each run's operation under its current name. A former name a live operation holds again
	// stands for that operation (formerNamesOf), as in spend.
	snap, _ := a.p.Registry.Snapshot(p.Project) // nil when it cannot be read: names filter and answer as stored
	if f.Operation != "" {
		f.Operation, _ = snap.CurrentName(core.KindOperation, f.Operation)
		f.OperationFormers = formerNamesOf(snap, core.KindOperation, f.Operation)
	}
	runs, next, err := a.p.Store.ListEvalRuns(r.Context(), p.Project, f)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	items, err := runListItems(r.Context(), a.p.Store, runs, p)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	for i := range items {
		items[i].Operation, _ = snap.CurrentName(core.KindOperation, items[i].Operation)
	}
	writeJSON(w, http.StatusOK, struct {
		Runs       []core.RunListItem `json:"runs"`
		NextCursor string             `json:"next_cursor,omitempty"`
	}{items, next})
}

// startRun serves POST /admin/v1/eval/runs: it starts a run, or with dry_run=true answers what the run would be
// (previewRun) and starts nothing.
func (a *API) startRun(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	dryRun, err := queryBool(r, "dry_run")
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var in core.StartRun
	if err := readJSON(w, r, maxStartRunBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p := principal(r)
	if dryRun {
		a.previewRun(w, r, p, in)
		return
	}
	run, err := a.p.Evals.Start(r.Context(), p, in)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, redactRun(run, p))
}

func (a *API) getRun(w http.ResponseWriter, r *http.Request) {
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
	tested, err := a.runTested(r.Context(), run)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	// A run keeps the operation name it ran under; operation_now names the operation as it is now, so the run page's
	// actions (Make it the default, Add to a dataset) read it under the name it answers to.
	if tested != nil && tested.Operation != "" {
		snap, _ := a.p.Registry.Snapshot(p.Project) // nil when it cannot be read: no current name, as listRuns
		if cur, renamed := snap.CurrentName(core.KindOperation, tested.Operation); renamed {
			tested.OperationNow = cur
		}
	}
	verdicts, err := a.runVerdicts(r.Context(), run)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, core.EvalRunDetail{EvalRun: *redactRun(run, p), Tested: tested, Verdicts: verdicts})
}

func (a *API) stopRun(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	p, id := principal(r), r.PathValue("id")
	if err := a.p.Evals.Stop(r.Context(), p, p.Project, id); err != nil {
		a.writeEvalError(w, err)
		return
	}
	run, err := a.p.Store.GetEvalRun(r.Context(), p.Project, id)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, redactRun(run, p))
}

func (a *API) listResults(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	p, id := principal(r), r.PathValue("id")
	if _, err := a.p.Store.GetEvalRun(r.Context(), p.Project, id); err != nil {
		a.writeEvalError(w, err)
		return
	}
	q := r.URL.Query()
	f := core.EvalResultFilter{RunID: id, Candidate: q.Get("candidate"), Cursor: q.Get("cursor")}
	var ok bool
	if f.Split, ok = evalEnum(w, r, "split", []string{core.SplitDev, core.SplitHoldout, core.SplitAll}); !ok {
		return
	}
	if f.Split == core.SplitAll {
		f.Split = ""
	}
	if f.Status, ok = evalEnum(w, r, "status", resultStatuses); !ok {
		return
	}
	// An absent limit answers a page of the most results, never a whole run at once.
	if f.Limit, ok = evalLimit(w, r, maxListResults, maxListResults); !ok {
		return
	}
	sees := core.SeesHoldout(p)
	if !sees && f.Split == core.SplitHoldout {
		a.writeEvalError(w, core.Errorf(core.ErrForbidden, "held-out case"))
		return
	}
	results, next, err := a.p.Store.ListResults(r.Context(), p.Project, f)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if !sees {
		results = slices.DeleteFunc(results, func(res core.EvalResult) bool { return res.Split == core.SplitHoldout })
	}
	writeJSON(w, http.StatusOK, struct {
		Results    []core.EvalResult `json:"results"`
		NextCursor string            `json:"next_cursor,omitempty"`
	}{results, next})
}

// redactRun drops, for a caller that does not see held-out detail, every held-out flip from the run's
// summary diffs; HoldoutFlips keeps their count. It answers run.
func redactRun(run *core.EvalRun, p core.Principal) *core.EvalRun {
	if core.SeesHoldout(p) || run.Summary == nil {
		return run
	}
	for _, diffs := range [][]core.PairedDiff{run.Summary.Diffs, run.Summary.CodeDiffs} {
		for i := range diffs {
			d := &diffs[i]
			kept := make([]core.Flip, 0, len(d.Flips))
			for _, f := range d.Flips {
				if f.Split != core.SplitHoldout {
					kept = append(kept, f)
				}
			}
			if dropped := len(d.Flips) - len(kept); dropped > 0 {
				d.HoldoutFlips = max(d.HoldoutFlips, dropped)
			}
			if len(kept) == 0 {
				kept = nil
			}
			d.Flips = kept
		}
	}
	return run
}
