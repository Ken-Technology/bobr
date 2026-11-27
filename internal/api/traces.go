// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// One trace, answered whole (observability tasks 41 and 47): its summary, its spans with their subtree sums, the
// gateway calls no span names as call nodes, the steps table and the failing steps, deepest first.

// The limits of a trace's answer.
const (
	traceRowCap    = 50000 // ledger rows read
	errorTextSteps = 50    // failing steps that get their error text
	textSteps      = 500   // steps whose text text=true reads
	stepTextChars  = 2000  // characters of an error text and of each side of a step's text
)

// traceSpan is a span of a trace's answer with the sums over its subtree, and its text with text=true.
type traceSpan struct {
	core.SpanRecord
	CostUSD          float64 `json:"cost_usd"`
	InputTokens      int64   `json:"input_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	Calls            int64   `json:"calls"`
	Input            *string `json:"input,omitempty"`
	Output           *string `json:"output,omitempty"`
}

// getTrace answers one trace: TraceDetail. 404 only when bobr holds no span and no row of it.
func (a *API) getTrace(w http.ResponseWriter, r *http.Request) {
	ctx, id, project := r.Context(), r.PathValue("trace_id"), principal(r).Project
	if !traces.ValidTraceID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
		return
	}
	withText := false
	if q := r.URL.Query(); q.Has("text") {
		v, err := strconv.ParseBool(q.Get("text"))
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "text must be true or false")
			return
		}
		withText = v
	}
	spans, err := a.p.Store.TraceSpans(ctx, project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var rows []core.CallRow
	capped := false
	for cursor := ""; ; {
		page, next, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{TraceID: id, Limit: 500, Cursor: cursor})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		rows = append(rows, page...)
		if len(rows) >= traceRowCap {
			capped, rows = next != "" || len(rows) > traceRowCap, rows[:traceRowCap]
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
	var sum core.TraceSummary
	switch stored, err := a.p.Store.GetTrace(ctx, project, id); {
	case errors.Is(err, core.ErrNotFound):
		sum, _ = traces.Summarize(project, id, spans, rows, ts.MaxSpansPerTrace, a.p.Clock.Now())
		sum.Stale = true
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	default:
		sum = *stored
	}
	sum.Truncated = sum.Truncated || capped // past the row cap the sums below are partial, whichever summary answers

	ordered, depth := traces.Ordered(spans)
	if len(ordered) > ts.MaxSpansPerTrace {
		ordered, depth, sum.Truncated = ordered[:ts.MaxSpansPerTrace], depth[:ts.MaxSpansPerTrace], true
	}
	root := ""
	if len(ordered) > 0 {
		root = ordered[0].SpanID
	}
	nodes, spanRows := traces.CallNodes(ordered, rows, root)
	sub := traces.Rollups(ordered, traces.Parents(ordered, depth), spanRows, nodes)
	out := make([]traceSpan, len(ordered))
	for i, s := range ordered {
		x := sub[i]
		out[i] = traceSpan{SpanRecord: s, CostUSD: x.CostUSD, InputTokens: x.InputTokens, CacheReadTokens: x.CacheReadTokens,
			CacheWriteTokens: x.CacheWriteTokens, ReasoningTokens: x.ReasoningTokens, OutputTokens: x.OutputTokens, Calls: x.Calls}
	}
	failing := traces.Failing(ordered, depth, nodes)
	a.fillErrorText(ctx, project, failing, ordered, spanRows, nodes)
	if withText {
		a.fillStepText(ctx, project, out, nodes)
	}
	writeJSON(w, http.StatusOK, map[string]any{"trace": sum, "spans": out, "calls": nodes,
		"steps": traces.Steps(ordered, spanRows, nodes), "failing": failing})
}

// fillErrorText sets the error text of the first errorTextSteps failing steps that are not sensitive: a call node's
// last error message; a model-call span's row's; another span's first exception message, else its status message,
// from its text. It is never logged.
func (a *API) fillErrorText(ctx context.Context, project string, failing []traces.FailingStep, spans []core.SpanRecord,
	spanRows map[string][]core.CallRow, nodes []traces.CallNode) {
	for i := range failing[:min(len(failing), errorTextSteps)] {
		f := &failing[i]
		text := ""
		if f.Kind == "call" {
			if j := slices.IndexFunc(nodes, func(n traces.CallNode) bool { return n.NodeID == f.ID }); j >= 0 && !nodes[j].Sensitive {
				text = nodes[j].ErrorMessage
			}
		} else if j := slices.IndexFunc(spans, func(s core.SpanRecord) bool { return s.SpanID == f.ID }); j >= 0 && !spans[j].Sensitive {
			s := spans[j]
			switch rows := spanRows[s.SpanID]; {
			case s.CallID != "":
				if len(rows) > 0 && !rows[len(rows)-1].Sensitive {
					text = rows[len(rows)-1].ErrorMessage
				}
			case s.HasText:
				if _, output, ok := a.stepText(ctx, project, s.ID); ok {
					text = spanErrorText(output)
				}
			}
		}
		f.ErrorText = cutRunes(text, stepTextChars)
	}
}

// spanErrorText is a span's error text from the output side of its stored text: exceptions[0].message, else
// status_message; "" when neither is a string.
func spanErrorText(output []byte) string {
	var side struct {
		StatusMessage any `json:"status_message"`
		Exceptions    []struct {
			Message any `json:"message"`
		} `json:"exceptions"`
	}
	if json.Unmarshal(output, &side) != nil {
		return ""
	}
	if len(side.Exceptions) > 0 {
		if m, ok := side.Exceptions[0].Message.(string); ok && m != "" {
			return m
		}
	}
	m, _ := side.StatusMessage.(string)
	return m
}

// fillStepText sets input and output, each cut to 2,000 characters, on the first textSteps steps that may have text:
// spans in tree order (not sensitive, with text kept), then call nodes in order (not sensitive).
func (a *API) fillStepText(ctx context.Context, project string, spans []traceSpan, nodes []traces.CallNode) {
	read := 0
	for i := range spans {
		s := &spans[i]
		if read == textSteps {
			return
		}
		if s.Sensitive || !s.HasText {
			continue
		}
		read++
		if in, out, ok := a.stepText(ctx, project, cmp.Or(s.CallID, s.ID)); ok {
			s.Input, s.Output = cutText(in), cutText(out)
		}
	}
	for i := range nodes {
		n := &nodes[i]
		if read == textSteps {
			return
		}
		if n.Sensitive {
			continue
		}
		read++
		if in, out, ok := a.stepText(ctx, project, n.CallID); ok {
			n.Input, n.Output = cutText(in), cutText(out)
		}
	}
}

// stepText reads a step's capture: a span's under its id (its call id, for a model-call span), a call node's under
// its call id. Any error (none stored, expired, cannot open) answers ok false and is not an error of the request.
func (a *API) stepText(ctx context.Context, project, id string) (input, output []byte, ok bool) {
	rd, ok := a.p.Capturer.(captureReader)
	if !ok {
		return nil, nil, false
	}
	input, output, _, err := rd.Read(ctx, project, id)
	return input, output, err == nil
}
