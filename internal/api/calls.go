// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// maxCallQ is the longest q the call list takes, as api/openapi.yaml says.
const maxCallQ = 2048

// listCalls is GET /admin/v1/calls: one page of ledger rows, newest first.
func (a *API) listCalls(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := core.CallFilter{Operation: q.Get("operation"), Group: q.Get("group"), Model: q.Get("model"),
		Vendor: q.Get("vendor"), Status: q.Get("status"), Tenant: q.Get("tenant"), Cursor: q.Get("cursor")}
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	// observability: q is the filter grammar of the query's where, ANDed with every other parameter.
	if s := q.Get("q"); s != "" {
		if len(s) > maxCallQ {
			bad(fmt.Sprintf("q must be at most %d bytes", maxCallQ))
			return
		}
		where, err := analytics.ParseWhere(s)
		if err != nil {
			bad(err.Error())
			return
		}
		f.Where = where
	}
	if msg := textFilters(q, "operation", "group", "model", "vendor", "tenant"); msg != "" {
		bad(msg)
		return
	}
	switch f.Status {
	case "", "ok", "error", "refused":
	default:
		bad("status must be ok, error or refused")
		return
	}
	var ok bool
	if f.Payer, ok = payerFilter(q); !ok {
		bad("payer must be operator or tenant")
		return
	}
	seam, msg := seamFilters(q, "run", "source", "experiment", "lane", "job_id", "trace_id", "tagged")
	if msg != "" {
		bad(msg)
		return
	}
	f.Run, f.Source, f.Experiment, f.Lane = seam.Run, seam.Source, seam.Experiment, seam.Lane
	f.JobID, f.TraceID, f.Tagged = seam.JobID, seam.TraceID, seam.Tagged
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				bad(p.name + " must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
				return
			}
			*p.dst = t
		}
	}
	if v := q.Get("tier"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			bad("tier must be a whole number, 0 or more")
			return
		}
		f.Tier = &n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			bad("limit must be a whole number from 1 to 500")
			return
		}
		f.Limit = n
	}
	f.FormerNames = a.formerNames(principal(r).Project)
	rows, next, err := a.p.Store.ListCalls(r.Context(), principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rows == nil {
		rows = []core.CallRow{}
	}
	writeJSON(w, http.StatusOK, struct {
		Calls      []core.CallRow `json:"calls"`
		NextCursor string         `json:"next_cursor"`
	}{rows, next})
}

// payerFilter reads the payer query: "" (no filter), operator or tenant. ok is false for any other value.
func payerFilter(q url.Values) (payer string, ok bool) {
	switch v := q.Get("payer"); v {
	case "", core.PayerOperator, core.PayerTenant:
		return v, true
	}
	return "", false
}

// getCall is GET /admin/v1/calls/{id}: every attempt of one call, by its call id.
func (a *API) getCall(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rows, _, err := a.p.Store.ListCalls(r.Context(), principal(r).Project, core.CallFilter{CallID: id, Limit: 500})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "call "+id+" not found")
		return
	}
	slices.SortStableFunc(rows, func(x, y core.CallRow) int { return x.Attempt - y.Attempt })
	writeJSON(w, http.StatusOK, struct {
		CallID   string         `json:"call_id"`
		Attempts []core.CallRow `json:"attempts"`
	}{id, rows})
}
