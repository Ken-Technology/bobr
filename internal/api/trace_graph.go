// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// getTraceGraph answers a trace drawn as steps and edges: core.TraceGraph (observability task 71). It loads the trace
// as getTrace does, so it answers 404 exactly when getTrace would. It reads no text and logs nothing.
func (a *API) getTraceGraph(w http.ResponseWriter, r *http.Request) {
	ctx, id, project := r.Context(), r.PathValue("trace_id"), principal(r).Project
	if !traces.ValidTraceID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
		return
	}
	mode := cmp.Or(r.URL.Query().Get("mode"), core.GraphModeAggregated)
	if !slices.Contains(core.GraphModes, mode) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "mode must be aggregated or expanded")
		return
	}
	spans, err := a.p.Store.TraceSpans(ctx, project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	const graphRowCap = 50000
	var rows []core.CallRow
	rowsCut := false
	for cursor := ""; ; {
		page, next, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{TraceID: id, Limit: 500, Cursor: cursor})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		rows = append(rows, page...)
		if len(rows) >= graphRowCap {
			rowsCut, rows = next != "" || len(rows) > graphRowCap, rows[:graphRowCap]
			break
		}
		if next == "" {
			break
		}
		cursor = next
	}
	slices.SortFunc(rows, func(x, y core.CallRow) int {
		return cmp.Or(x.StartedAt.Compare(y.StartedAt), strings.Compare(x.ID, y.ID))
	})
	if len(spans) == 0 && len(rows) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "trace "+id+" is not stored")
		return
	}
	ts, err := traces.ProjectSettings(ctx, a.p.Store, project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	sum, err := a.p.Store.GetTrace(ctx, project, id)
	stale := errors.Is(err, core.ErrNotFound)
	if err != nil && !stale {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	ordered, depth := traces.Ordered(spans)
	if len(ordered) > ts.MaxSpansPerTrace {
		ordered, depth = ordered[:ts.MaxSpansPerTrace], depth[:ts.MaxSpansPerTrace]
	}
	root := ""
	if len(ordered) > 0 {
		root = ordered[0].SpanID
	}
	nodes, spanRows := traces.CallNodes(ordered, rows, root)
	g := traces.Graph(ordered, traces.Parents(ordered, depth), spanRows, nodes, mode)
	g.TraceID, g.Stale = id, stale
	// The trace reached max_spans_per_trace (as a summary built on the spot says it), was cut there, or past the row cap.
	g.Truncated = g.Truncated || len(spans) >= ts.MaxSpansPerTrace || rowsCut || (sum != nil && sum.Truncated)
	writeJSON(w, http.StatusOK, g)
}
