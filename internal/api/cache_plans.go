// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cachePlansMaxBody is the largest body POST /admin/v1/cache/plans/compute reads.
const cachePlansMaxBody = 64 << 10

// cachePlans serves GET /admin/v1/cache/plans: the project's prompt-cache plans in force, or one operation's
// (?operation=). Not built while CachePlans is nil.
func (a *API) cachePlans(w http.ResponseWriter, r *http.Request) {
	if a.p.CachePlans == nil {
		a.notBuilt(w, r)
		return
	}
	operation := r.URL.Query().Get("operation")
	if operation != "" && !core.ValidName(operation) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation "+pickNameRule)
		return
	}
	rows, err := a.p.CachePlans.Active(r.Context(), principal(r).Project, operation)
	cachePlansWrite(a, w, rows, err)
}

// cachePlanHistory serves GET /admin/v1/cache/plans/history?operation=&variant=: an operation's plans, or one
// variant's, newest first, with how each ended. operation is required. Not built while CachePlans is nil.
func (a *API) cachePlanHistory(w http.ResponseWriter, r *http.Request) {
	if a.p.CachePlans == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	operation, variant := q.Get("operation"), q.Get("variant")
	switch {
	case operation == "":
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation is required")
		return
	case !core.ValidName(operation):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation "+pickNameRule)
		return
	case !utf8.ValidString(variant) || strings.ContainsRune(variant, 0):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "variant must be valid UTF-8 with no NUL byte")
		return
	}
	rows, err := a.p.CachePlans.History(r.Context(), principal(r).Project, operation, variant)
	cachePlansWrite(a, w, rows, err)
}

// cachePlansCompute serves POST /admin/v1/cache/plans/compute {operation, variant?}: it runs the planner now for
// the variant, or each variant of the operation, even within 7 days of a revert, and answers the operation's plans
// in force. A plan is derived state, so there is no reason, no dry run and no change row. Not built while
// CachePlans is nil.
func (a *API) cachePlansCompute(w http.ResponseWriter, r *http.Request) {
	if a.p.CachePlans == nil {
		a.notBuilt(w, r)
		return
	}
	var body struct {
		Operation string `json:"operation"`
		Variant   string `json:"variant"`
	}
	if err := readJSON(w, r, cachePlansMaxBody, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Operation == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation is required")
		return
	}
	rows, err := a.p.CachePlans.Compute(r.Context(), principal(r).Project, body.Operation, body.Variant)
	cachePlansWrite(a, w, rows, err)
}

// cachePlansWrite answers 200 {"plans": rows}, [] for none, or the error. A planner that ran past its time
// limit is 503: the plan in force stays.
func cachePlansWrite(a *API, w http.ResponseWriter, rows []core.CachePlanRecord, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, FormatAdmin, http.StatusServiceUnavailable, "unavailable",
			"the planner ran past its time limit; the plan in force stays")
		return
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rows == nil {
		rows = []core.CachePlanRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": rows})
}
