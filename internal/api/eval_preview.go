// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// runPreviewer is the eval service's preview of a start.
type runPreviewer interface {
	Preview(ctx context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error)
}

// previewRun answers POST /admin/v1/eval/runs?dry_run=true: the run as it would start (id ""), what it would test,
// with the cases it would score, and its items. It writes nothing.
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
		Items: tested.Cases * len(run.Candidates) * run.Repeats})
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
