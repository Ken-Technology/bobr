// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The experiment list and history routes. Both read stored reports only: neither computes one.

// listExperiments answers GET /admin/v1/experiments: every experiment, by name, with its current phase and the
// summary of its newest stored report. Query operation and state filter.
func (a *API) listExperiments(w http.ResponseWriter, r *http.Request) {
	ctx, project := r.Context(), principal(r).Project
	q := r.URL.Query()
	op, state := q.Get("operation"), core.ExperimentState(q.Get("state"))
	if op != "" && !core.ValidName(op) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation must be an operation name")
		return
	}
	switch state {
	case "", core.ExperimentDraft, core.ExperimentRunning, core.ExperimentStopped, core.ExperimentConcluded:
	default:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "state must be draft, running, stopped or concluded")
		return
	}
	objs, err := a.p.Store.ListObjects(ctx, project, core.KindExperiment) // by name
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	finder := phase.New(a.p.Store)
	out := []core.ExperimentSummary{}
	for _, o := range objs {
		var spec core.ExperimentSpec
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		st := spec.WithDefaults().State
		if (op != "" && spec.Operation != op) || (state != "" && st != state) {
			continue
		}
		sum := core.ExperimentSummary{Name: o.Name, Version: o.Version, Spec: spec}
		var phases []core.Phase
		if st != core.ExperimentDraft {
			if phases, err = finder.Phases(ctx, project, o.Name, spec); err != nil {
				a.writeStoreError(w, FormatAdmin, err)
				return
			}
			if len(phases) > 0 {
				current := phases[len(phases)-1]
				sum.Phase = &current
			}
		}
		last, err := a.p.Store.LatestReport(ctx, project, o.Name, 0)
		switch {
		case err == nil:
			// Only a report of one of this run's phases: not one of an earlier experiment of the same name.
			if last.Phase >= 1 && last.Phase <= len(phases) && last.Start.Equal(phases[last.Phase-1].Start) {
				computed, verdict := last.ComputedAt, last.Verdict
				sum.ReportPhase, sum.ComputedAt, sum.Split, sum.Verdict = last.Phase, &computed, last.SplitCheck.Status, &verdict
				primary := spec.WithDefaults().Primary.Metric
				if i := slices.IndexFunc(last.Metrics, func(m core.MetricResult) bool { return m.Metric == primary }); i >= 0 {
					sum.Primary = &last.Metrics[i]
				}
			}
		case !errors.Is(err, core.ErrNotFound):
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		out = append(out, sum)
	}
	archived, err := a.p.Store.CountABArchive(ctx, project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"experiments": out, "archived": archived})
}

// getExperimentHistory answers GET /admin/v1/experiments/{name}/history: one metric's hourly values over a phase,
// oldest first. Query metric is required; phase is the phase (the current one when left out).
func (a *API) getExperimentHistory(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	q := r.URL.Query()
	metric := q.Get("metric")
	switch {
	case metric == "":
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "metric is required")
		return
	case !core.ValidMetricName(metric):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "metric must be a metric name")
		return
	}
	n := 0
	if q.Has("phase") {
		v, err := strconv.Atoi(q.Get("phase"))
		if err != nil || v < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "phase must be a whole number of at least 1")
			return
		}
		n = v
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
	phases, err := phase.New(a.p.Store).Phases(ctx, project, name, spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(phases) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "experiment "+name+" has not started")
		return
	}
	if n == 0 {
		n = len(phases)
	}
	if n > len(phases) {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("experiment %s has no phase %d", name, n))
		return
	}
	points, err := a.p.Store.ReportHistory(ctx, project, name, n, metric)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// A point computed before the phase's start is of an earlier experiment of the same name.
	start := phases[n-1].Start
	points = slices.DeleteFunc(points, func(p core.ReportPoint) bool { return p.ComputedAt.Before(start) })
	if points == nil {
		points = []core.ReportPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}
