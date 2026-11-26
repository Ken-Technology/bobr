// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/replay"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The replay route.

// maxReplayBody is the largest replayExperiment body.
const maxReplayBody = 4 << 10

// replayExperiment answers POST /admin/v1/experiments/{name}/replay: replays a phase's arms on an eval suite. It
// creates a dataset from the phase's captured calls, a share per arm, with the request's reason, and starts an evals
// run of the suite on it under the replay's cap. With dry_run=true it answers what it would do and writes nothing.
func (a *API) replayExperiment(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Suite  string `json:"suite"`
		Phase  int    `json:"phase"`
		Sample int    `json:"sample"`
	}
	if err := readJSON(w, r, maxReplayBody, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	env := replay.Env{
		Store:  a.p.Store,
		Runner: a.p.Evals,
		CreateDataset: func(ctx context.Context, p core.Principal, audit core.Audit, name, operation string) error {
			_, _, err := a.createCasesDataset(ctx, p.Project, core.Dataset{Name: name, Operation: operation}, audit, false)
			return err
		},
		AddFromCalls: func(ctx context.Context, p core.Principal, audit core.Audit, dataset string, f replay.FromCalls) (core.CaseCounts, error) {
			out, err := a.casesFromCalls(ctx, p.Project, dataset, fromCallsInput{
				Operation: f.Operation, Variant: f.Variant, Experiment: f.Experiment, Since: f.Since, Until: f.Until, Sample: f.Sample,
			}, audit, false)
			return core.CaseCounts{Added: out.Added, Changed: out.Changed, Unchanged: out.Unchanged}, err
		},
		Now: time.Now,
	}
	out, err := replay.Start(r.Context(), env, replay.Input{
		Project: p.Project, Principal: p, Audit: core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf},
		Experiment: r.PathValue("name"), Phase: body.Phase, Suite: body.Suite, Sample: body.Sample, DryRun: dryRun,
	})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
