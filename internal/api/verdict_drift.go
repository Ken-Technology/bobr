// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// verdictDrift is GET /admin/v1/verdicts/drift: per question and vendor of one operation of the key's project, each
// day's value against the 14 days before it and against the other vendors, computed from verdict_daily.
func (a *API) verdictDrift(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if msg := textFilters(q, "operation", "question"); msg != "" {
		bad(msg)
		return
	}
	op := q.Get("operation")
	if op == "" {
		bad("operation is required")
		return
	}
	o := verdict.DriftOptions{Days: 14, Min: 50, Threshold: 0.15}
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 90 {
			bad("days must be a whole number from 1 to 90")
			return
		}
		o.Days = n
	}
	if v := q.Get("min"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 1_000_000 {
			bad("min must be a whole number from 1 to 1000000")
			return
		}
		o.Min = n
	}
	if v := q.Get("threshold"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || f <= 0 || f > 1 {
			bad("threshold must be a number above 0 and at most 1")
			return
		}
		o.Threshold = f
	}
	now := a.p.Clock.Now().UTC()
	o.Today = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	first, last := verdict.DriftWindow(o)
	rows, err := a.p.Store.ListVerdictDaily(r.Context(), core.VerdictFilter{Project: principal(r).Project, Operation: op,
		Question: q.Get("question"), FirstDay: first, LastDay: last})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Rows []verdict.DriftRow `json:"rows"`
	}{verdict.Drift(rows, o)})
}
