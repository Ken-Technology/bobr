// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/replay"
	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The experiment report route.

// getExperimentReport answers GET /admin/v1/experiments/{name}/report: the report of one phase. Query phase is
// the phase (the current one when left out), fresh is true or false. A plain read answers the newest stored report
// of the phase, marked stale when the report job has fallen behind. With fresh=true, or with no stored report that
// holds the phase (one of an ended phase computed before its end), it computes the report now and stores it. So
// the first read of an ended phase stores its final report, and later reads answer it from the store, with the
// phase's newest replay read at each read.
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
	fresh := false
	if q.Has("fresh") {
		f := q.Get("fresh")
		if f != "true" && f != "false" {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "fresh must be true or false")
			return
		}
		fresh = f == "true"
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	spec, ok := snap.Experiments[name]
	if !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "experiment "+name+" does not exist")
		return
	}

	// A plain read answers the stored report when one holds the phase.
	if !fresh {
		phases, err := phase.New(a.p.Store).Phases(ctx, project, name, spec)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		k := n
		if k == 0 {
			k = len(phases)
		}
		if 1 <= k && k <= len(phases) {
			ph := phases[k-1]
			stored, err := a.p.Store.LatestReport(ctx, project, name, k)
			switch {
			case err == nil:
				// Not one of an earlier experiment of the same name, and computed after the phase's end when it has one.
				if stored.Start.Equal(ph.Start) && (ph.End == nil || stored.End != nil) {
					stored.Stale = report.Stale(stored, snap.Settings.AB.ReportEvery(), a.p.Clock.Now())
					// The experiment can have moved on since: its phase count and state are read now.
					stored.Phases, stored.State = len(phases), spec.WithDefaults().State
					// A replay can start or finish after the report was stored: read the newest one now. The
					// verdict never reads it.
					if stored.Replay, err = replay.Latest(ctx, a.p.Store, project, name, ph); err != nil {
						a.writeStoreError(w, FormatAdmin, err)
						return
					}
					writeJSON(w, http.StatusOK, stored)
					return
				}
			case !errors.Is(err, core.ErrNotFound):
				a.writeStoreError(w, FormatAdmin, err)
				return
			}
		}
	}

	// Compute it now and store it. No hook runs here: the report job calls them.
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
	if err := report.CarryAlerts(ctx, a.p.Store, rep); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if err := a.p.Store.SaveReport(ctx, project, rep); err != nil {
		a.p.Log.Warn("ab report: storing the report failed", "project", project, "experiment", name, "err", err)
	}
	writeJSON(w, http.StatusOK, rep)
}
