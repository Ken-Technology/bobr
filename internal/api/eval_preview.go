// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// runPreviewer is the eval service's preview of a start.
type runPreviewer interface {
	Preview(ctx context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error)
}

// previewRun answers POST /admin/v1/eval/runs?dry_run=true: the run as it would start (id ""), what it would test,
// with the cases it would score, its items and its notes. It writes nothing.
func (a *API) previewRun(w http.ResponseWriter, r *http.Request, p core.Principal, in core.StartRun) {
	pv, ok := a.p.Evals.(runPreviewer)
	if !ok {
		a.notBuilt(w, r)
		return
	}
	ctx := r.Context()
	run, err := pv.Preview(ctx, p, in)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	// The run still has the id prepare gave it while runTested reads it, so its count of results answers 0 and
	// never meets an empty id; the answer clears it.
	var tested core.RunTested
	t, err := a.runTested(ctx, run)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if t != nil {
		tested = *t
	}
	if tested.Cases, err = a.plannedCases(ctx, run); err != nil {
		a.writeEvalError(w, err)
		return
	}
	run.ID = ""
	writeJSON(w, http.StatusOK, core.EvalRunPreview{Run: *redactRun(run, p), Tested: tested,
		Items: tested.Cases * len(run.Candidates) * run.Repeats, Notes: previewNotes(in, run, tested)})
}

// previewNotes are what a person should know before starting run, which in asked for: that a run that named no
// split runs on all because its dataset has no case on the split its gate reads, and that the run will read
// undecided because its split is not the gate's, because it scores fewer cases than the gate's min_n, or because
// no check of its suite counts. tested is what it would test, with the cases it would score; the last two are for
// a run or a rescore with cases, the kinds the gate reads. A run with no suite has no gate, and none.
func previewNotes(in core.StartRun, run *core.EvalRun, tested core.RunTested) []string {
	if run.Specs.Suite == nil {
		return nil
	}
	var notes []string
	g := evalgate.GateOf(run.Specs.Suite.Gate)
	gate := g.Split
	if in.Split == "" && run.Kind == core.RunKindRun && run.Split == core.SplitAll && gate != core.SplitAll {
		notes = append(notes, fmt.Sprintf("dataset %s has no case on the %s split, so this run is on the all split", run.Dataset, gate))
	}
	if run.Split != gate {
		notes = append(notes, fmt.Sprintf("this run is on the %s split, and the result reads the %s split: the run will read undecided", run.Split, gate))
	}
	if (run.Kind != core.RunKindRun && run.Kind != core.RunKindRescore) || tested.Cases == 0 {
		return notes
	}
	if tested.Cases < g.MinN {
		noun := "cases"
		if tested.Cases == 1 {
			noun = "case"
		}
		notes = append(notes, fmt.Sprintf("this run scores %d %s, fewer than the %d its gate needs (min_n): the run will read undecided", tested.Cases, noun, g.MinN))
	}
	if !slices.ContainsFunc(tested.Checks, func(c core.RunCheck) bool { return c.Counts }) {
		notes = append(notes, "no score counts: no judge is trusted yet and the suite has no code check, so the run will read undecided")
	}
	return notes
}

// plannedCases answers how many cases run would score: its dataset's cases on its split at its dataset_as_of, at
// most its sample. Only a run, a rescore and a calibration read a dataset: any other kind, such as a backfill or
// online run, scores calls or traces and answers 0, even though it keeps its suite's dataset name.
func (a *API) plannedCases(ctx context.Context, run *core.EvalRun) (int, error) {
	switch run.Kind {
	case core.RunKindRun, core.RunKindRescore, core.RunKindCalibration:
	default:
		return 0, nil
	}
	if run.Dataset == "" {
		return 0, nil
	}
	n, err := a.p.Store.CountDatasetCases(ctx, run.Project, run.Dataset, run.Split, run.DatasetAsOf)
	if err != nil {
		return 0, err
	}
	if run.SampleN > 0 {
		n = min(n, run.SampleN)
	}
	return n, nil
}
