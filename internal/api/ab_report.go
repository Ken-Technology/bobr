// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The experiment report route.

// getExperimentReport answers GET /admin/v1/experiments/{name}/report: the report of one phase. Query phase is
// the phase (the current one when left out), fresh is true or false. Until the report job stores reports
// (task 06), both values of fresh compute the report now, and nothing is stored.
func (a *API) getExperimentReport(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	q := r.URL.Query()
	n := 0
	if q.Has("phase") {
		v, err := strconv.Atoi(q.Get("phase"))
		if err != nil || v < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "phase must be a whole number of at least 1")
			return
		}
		n = v
	}
	if q.Has("fresh") {
		if f := q.Get("fresh"); f != "true" && f != "false" {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "fresh must be true or false")
			return
		}
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	env := report.Env{Store: a.p.Store, Phases: phase.New(a.p.Store), Metrics: metrics.Default, Now: a.p.Clock.Now}
	rep, err := report.Compute(ctx, env, snap, name, n)
	switch {
	case errors.Is(err, core.ErrReportTimeout):
		writeError(w, FormatAdmin, http.StatusServiceUnavailable, "unavailable", "the report query ran past its 60-second limit; try again later")
		return
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
