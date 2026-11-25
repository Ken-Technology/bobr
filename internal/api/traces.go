// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// One trace: its summary, spans, calls and steps. Observability task 41, then 47, fills it.

// traceSpan is a span of a trace's answer with the sums over its subtree. Task 41 leaves them 0; task 47 adds them.
type traceSpan struct {
	core.SpanRecord
	CostUSD          float64 `json:"cost_usd"`
	InputTokens      int64   `json:"input_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	Calls            int64   `json:"calls"`
}

// getTrace answers one trace with its spans in tree order and a summary built from them. Task 47 adds the
// call nodes, the subtree sums, the steps and the failing steps.
func (a *API) getTrace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("trace_id")
	if !traces.ValidTraceID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
		return
	}
	spans, err := a.p.Store.TraceSpans(r.Context(), principal(r).Project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(spans) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "trace "+id+" is not stored")
		return
	}
	ordered, _ := traces.Ordered(spans)
	out := make([]traceSpan, len(ordered))
	for i, s := range ordered {
		out[i] = traceSpan{SpanRecord: s}
	}
	writeJSON(w, http.StatusOK, map[string]any{"trace": spanSummary(id, ordered), "spans": out,
		"calls": []any{}, "steps": []any{}, "failing": []any{}})
}

// spanSummary is a trace's summary built from its spans alone (stale: the summary job has not run). spans
// are in tree order, the root first.
func spanSummary(id string, spans []core.SpanRecord) core.TraceSummary {
	root := spans[0]
	t := core.TraceSummary{TraceID: id, Name: root.Name, RootSpanID: root.SpanID, StartedAt: root.StartedAt,
		EndedAt: root.EndedAt, Status: core.SpanStatusOK, Spans: int64(len(spans)), Stale: true,
		UpdatedAt: time.Now().UTC(), Tags: []string{}, Metadata: map[string]string{}, Operations: []string{},
		Models: []string{}, Names: []string{}, Tools: []string{}, Agents: []string{}, FailedSteps: []string{}}
	for _, s := range spans {
		if s.StartedAt.Before(t.StartedAt) {
			t.StartedAt = s.StartedAt
		}
		if s.EndedAt.After(t.EndedAt) {
			t.EndedAt = s.EndedAt
		}
		if s.Status == core.SpanStatusError {
			t.Status, t.Errors = core.SpanStatusError, t.Errors+1
		}
		t.Sensitive = t.Sensitive || s.Sensitive
	}
	t.DurationMS = t.EndedAt.Sub(t.StartedAt).Milliseconds()
	return t
}
