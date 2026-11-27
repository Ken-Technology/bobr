// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// verdictDrift is GET /admin/v1/verdicts/drift: per question and vendor of one operation of the key's project, each
// day's value against the 14 days before it and against the other vendors, computed from verdict_daily.
func (a *API) verdictDrift(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if msg := textFilters(q, "operation"); msg != "" {
		bad(msg)
		return
	}
	// A question id is what an evaluation request held, as stored: up to 128 characters of any kind, where the store
	// turned a NUL into U+FFFD. So a stored id never holds a NUL, and Postgres text takes none.
	question := q.Get("question")
	if utf8.RuneCountInString(question) > core.MaxEvalIDLen || !utf8.ValidString(question) || strings.ContainsRune(question, 0) {
		bad("question must be at most 128 characters of UTF-8, with no NUL")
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
		Question: question, FirstDay: first, LastDay: last})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	report, err := verdict.Drift(rows, o)
	if err != nil { // too many series
		bad(err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Rows []verdict.DriftRow `json:"rows"`
	}{report})
}
