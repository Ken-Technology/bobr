// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The trace list. Observability task 46.

// maxTraceQ is the longest q the trace list takes, as api/openapi.yaml says.
const maxTraceQ = 2048

// listTraces answers one page of traces the trace filter q selects: GET /admin/v1/traces, TraceList.
func (a *API) listTraces(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	f := core.TraceFilter{Order: q.Get("order"), Cursor: q.Get("cursor")}
	s := q.Get("q")
	if len(s) > maxTraceQ {
		bad("q takes at most 2048 bytes")
		return
	}
	where, err := traces.ParseListWhere(s)
	if err != nil {
		bad(err.Error())
		return
	}
	f.Where = where
	project := principal(r).Project
	if traces.HasText(where) { // task 73: the text keys answer only while the project's search is on
		ts, err := traces.ProjectSettings(r.Context(), a.p.Store, project)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if !ts.SearchText {
			bad(traces.SearchOff(project).Error())
			return
		}
	}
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
	if !f.Since.IsZero() && !f.Until.IsZero() && !f.Since.Before(f.Until) {
		bad("since must be before until")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			bad("limit must be from 1 to 200")
			return
		}
		f.Limit = n
	}
	list, next, err := a.p.Store.ListTraces(r.Context(), project, f)
	if errors.Is(err, core.ErrTextSearchSlow) {
		writeError(w, FormatAdmin, http.StatusServiceUnavailable, "unavailable", err.Error())
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if list == nil {
		list = []core.TraceSummary{}
	}
	writeJSON(w, http.StatusOK, struct {
		Traces     []core.TraceSummary `json:"traces"`
		NextCursor string              `json:"next_cursor,omitempty"` // TraceList: absent on the last page
	}{list, next})
}
