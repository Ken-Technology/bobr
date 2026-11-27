// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/fromtraces"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// addCasesFromTraces adds a dataset's cases from traces or sessions: one case of each trace, or of each session on
// a session dataset, holding its sealed transcript. Every check answers 400 invalid before anything is read.
func (a *API) addCasesFromTraces(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body core.TraceCaseSource
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	in, err := fromTracesInput(body)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	d, err := a.p.Store.GetDataset(ctx, project, name)
	switch {
	case err != nil:
		a.writeEvalError(w, err)
		return
	case d.Kind == core.DatasetLabels:
		a.writeEvalError(w, core.Errorf(core.ErrInvalid, "dataset %s is written only by the label queue and label import", name))
		return
	case d.Subject == core.SubjectCall || d.Subject == "":
		a.writeEvalError(w, core.Errorf(core.ErrInvalid, "dataset %s holds call cases: use from-calls", name))
		return
	}
	rd, ok := a.p.Capturer.(core.CaptureReader)
	if !ok {
		a.writeEvalError(w, core.Errorf(core.ErrInvalid, "captures are off on this server"))
		return
	}
	in.Subject = d.Subject
	cases, skipped, err := fromtraces.Collect(ctx, a.p.Store, rd, project, in)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	out := core.TraceCaseCounts{Skipped: skipped}
	if len(cases) > 0 {
		counts, _, err := a.p.Store.PutCases(ctx, a.p.EvalKeys, project, name, cases, audit, dryRun)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		out.Added, out.Changed, out.Unchanged = counts.Added, counts.Changed, counts.Unchanged
	}
	writeJSON(w, http.StatusOK, out)
}

// fromTracesInput checks addCasesFromTraces' body and turns it into fromtraces' input. Each refusal wraps
// core.ErrInvalid.
func fromTracesInput(b core.TraceCaseSource) (fromtraces.Input, error) {
	in := fromtraces.Input{TraceIDs: b.TraceIDs, Since: b.Since, Until: b.Until, Sample: b.Sample, Expected: b.Expected == "recorded"}
	switch {
	case len(b.TraceIDs) > 0 && b.Where != "":
		return in, core.Errorf(core.ErrInvalid, "set trace_ids or where, not both")
	case len(b.TraceIDs) == 0 && b.Where == "":
		return in, core.Errorf(core.ErrInvalid, "set trace_ids or where")
	case len(b.TraceIDs) > core.FromTracesMaxIDs:
		return in, core.Errorf(core.ErrInvalid, "at most %d trace_ids", core.FromTracesMaxIDs)
	}
	for i, id := range b.TraceIDs {
		if !traces.ValidTraceID(id) {
			return in, core.Errorf(core.ErrInvalid, "trace_ids[%d] must be 32 lowercase hex characters, not all zeros", i)
		}
	}
	switch {
	case b.Where != "" && b.Since.IsZero():
		return in, core.Errorf(core.ErrInvalid, "since is required with where")
	case !b.Until.IsZero() && !b.Until.After(b.Since):
		return in, core.Errorf(core.ErrInvalid, "since must be before until")
	case b.Sample < 0 || b.Sample > core.FromTracesMaxSample:
		return in, core.Errorf(core.ErrInvalid, "sample must be from 0 to %d", core.FromTracesMaxSample)
	case b.Expected != "" && b.Expected != "recorded":
		return in, core.Errorf(core.ErrInvalid, "expected must be empty or recorded")
	}
	if b.Where != "" {
		where, err := traces.ParseWhere(b.Where)
		if err != nil {
			return in, err
		}
		in.Where = where
	}
	if in.Sample == 0 {
		in.Sample = core.FromTracesMaxSample
	}
	return in, nil
}
