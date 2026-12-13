// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// The analytics grains traces and spans (acceptance step 12), over three traces built here:
//
//   - T1: user-7, "invoke_agent support-bot"; a tool span lookup_order of 100 ms, a failed tool span refund of 300 ms,
//     a retriever span; two ledger rows of 0.002 and 0.0005.
//   - T2: user-7, "invoke_agent support-bot"; a tool span lookup_order of 200 ms; a row of 0.001.
//   - T3: user-8, "invoke_agent shop-agent"; no tool; a row of 0.004.

const tqProject = "demo"

// tqT0 is the start of the traces; tqWindow covers them with whole past hours.
var tqT0 = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

func tqWindow(q core.QuerySpec) core.QuerySpec {
	q.Since, q.Until = tqT0.Add(-time.Hour), tqT0.Add(3*time.Hour)
	return q
}

// tqSpan is span n of trace trace, starting start ms after tqT0 and lasting ms.
func tqSpan(trace string, n int, parent, name, typ string, start, ms int) core.SpanRecord {
	at := tqT0.Add(time.Duration(start) * time.Millisecond)
	return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8000-%012x", n), Project: tqProject, TraceID: trace,
		SpanID: fmt.Sprintf("%016x", n), ParentSpanID: parent, Name: name, Type: typ, Kind: "internal", StartedAt: at,
		EndedAt: at.Add(time.Duration(ms) * time.Millisecond), LatencyMS: int64(ms), Status: core.SpanStatusOK,
		Level: core.SpanLevelDefault, ReceivedAt: tqT0.Add(time.Minute)}
}

// tqTool is a tool span of tool under the root of trace.
func tqTool(trace string, n int, tool string, start, ms int, status string) core.SpanRecord {
	s := tqSpan(trace, n, fmt.Sprintf("%016x", n/10*10), "execute_tool "+tool, core.SpanTypeTool, start, ms)
	s.Tool, s.Operation, s.Status = tool, "execute_tool", status
	return s
}

// tqRoot is the root agent span of trace, span n*10, with its user.
func tqRoot(trace string, n int, agent, user string) core.SpanRecord {
	s := tqSpan(trace, n*10, "", "invoke_agent "+agent, core.SpanTypeAgent, 0, 2000)
	s.Agent, s.Operation, s.UserID = agent, "invoke_agent", user
	return s
}

// tqRow is a ledger row of trace costing cost.
func tqRow(trace string, start int, cost float64) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: tqProject, StartedAt: tqT0.Add(time.Duration(start) * time.Millisecond),
		Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: "ok", CostUSD: cost,
		CostSource: core.CostPriceTable, LatencyMS: 200, TraceID: trace, CacheStatus: core.CacheOff, Lane: core.LaneSync,
		Payer: core.PayerOperator, Source: "gateway", Usage: core.Usage{InputTokens: 10, OutputTokens: 5}}
}

const (
	tqT1 = "11111111111111111111111111111111"
	tqT2 = "22222222222222222222222222222222"
	tqT3 = "33333333333333333333333333333333"
)

// tqStore is a store holding the three traces, summarized.
func tqStore(t *testing.T) *store.PG {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	retriever := tqSpan(tqT1, 14, fmt.Sprintf("%016x", 10), "retrieve orders", core.SpanTypeRetriever, 50, 40)
	spans := []core.SpanRecord{
		tqRoot(tqT1, 1, "support-bot", "user-7"), tqTool(tqT1, 11, "lookup_order", 100, 100, core.SpanStatusOK),
		tqTool(tqT1, 12, "refund", 300, 300, core.SpanStatusError), retriever,
		tqRoot(tqT2, 2, "support-bot", "user-7"), tqTool(tqT2, 21, "lookup_order", 100, 200, core.SpanStatusOK),
		tqRoot(tqT3, 3, "shop-agent", "user-8"),
	}
	if _, err := st.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	rows := []core.CallRow{tqRow(tqT1, 600, 0.002), tqRow(tqT1, 900, 0.0005), tqRow(tqT2, 600, 0.001), tqRow(tqT3, 600, 0.004)}
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != 4 {
		t.Fatalf("insert: %d %v", n, err)
	}
	if n, err := st.RefreshTraces(ctx, 1000); err != nil || n != 3 {
		t.Fatalf("RefreshTraces: %d %v, want 3", n, err)
	}
	return st
}

func tqQuery(t *testing.T, st *store.PG, q core.QuerySpec) *core.QueryResult {
	t.Helper()
	res, err := st.Query(context.Background(), tqProject, q, time.Now())
	if err != nil {
		t.Fatalf("query %+v: %v", q, err)
	}
	return res
}

// tqRows is each row's keys joined by "/" -> its values.
func tqRows(res *core.QueryResult) map[string][]float64 {
	out := map[string][]float64{}
	for _, r := range res.Rows {
		var vs []float64
		for _, v := range r.Values {
			x := math.NaN()
			if v != nil {
				x = *v
			}
			vs = append(vs, x)
		}
		out[strings.Join(r.Keys, "/")] = vs
	}
	return out
}

func tqNear(got []float64, want ...float64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			return false
		}
	}
	return true
}

func TestQueryTracesGrain(t *testing.T) {
	st := tqStore(t)
	res := tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"traces", "trace_cost_usd", "cost_per_trace_usd"}, By: []string{"user"}}))
	rows := tqRows(res)
	if len(rows) != 2 || !tqNear(rows["user-7"], 2, 0.0035, 0.00175) || !tqNear(rows["user-8"], 1, 0.004, 0.004) {
		t.Fatalf("by user: %v", rows)
	}
	if res.Rows[0].Keys[0] != "user-7" || res.Source != analytics.SourceRaw {
		t.Fatalf("first row %v, source %s; want user-7 first (most traces), raw", res.Rows[0].Keys, res.Source)
	}
	// The sum is the summaries' cost, which is the rows' to the nano-dollar.
	if got := *res.Totals.Values[1]; math.Abs(got-0.0075) > 1e-9 {
		t.Fatalf("total trace_cost_usd %.12f, want 0.0075", got)
	}
	want := []core.Column{{Name: "user", Kind: "key"}, {Name: "traces", Kind: "measure", Unit: core.UnitCount, Additive: true},
		{Name: "trace_cost_usd", Kind: "measure", Unit: core.UnitUSD, Additive: true},
		{Name: "cost_per_trace_usd", Kind: "measure", Unit: core.UnitUSD}}
	if fmt.Sprint(res.Columns) != fmt.Sprint(want) {
		t.Fatalf("columns %+v, want %+v", res.Columns, want)
	}

	res = tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"failed_traces", "trace_error_rate", "users", "steps_per_trace",
		"trace_input_tokens"}}))
	if got := tqRows(res)[""]; !tqNear(got, 1, 1.0/3, 2, 7.0/3, 40) {
		t.Fatalf("failed_traces, trace_error_rate, users, steps_per_trace, trace_input_tokens: %v", got)
	}

	res = tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"traces", "trace_cost_usd"}, Where: "user:user-7 status:error"}))
	if got := tqRows(res)[""]; !tqNear(got, 1, 0.0025) || len(res.Filters) != 2 || res.Filters[0].Key != "user" {
		t.Fatalf("where user:user-7 status:error: %v, filters %+v; want T1 only", got, res.Filters)
	}
	res = tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"traces"}, Where: "tool:refund"}))
	if got := tqRows(res)[""]; !tqNear(got, 1) {
		t.Fatalf("where tool:refund: %v, want T1 only", got)
	}

	_, err := st.Query(context.Background(), tqProject, tqWindow(core.QuerySpec{Measures: []string{"traces"}, Where: "colour:red"}), time.Now())
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "unknown key colour; the keys are ") ||
		!strings.Contains(err.Error(), "session") {
		t.Fatalf("where colour:red: %v, want invalid listing the keys", err)
	}
	// Another project's traces are not read.
	res, err = st.Query(context.Background(), "other", tqWindow(core.QuerySpec{Measures: []string{"traces"}}), time.Now())
	if err != nil || !tqNear(tqRows(res)[""], 0) {
		t.Fatalf("other project: %v %v", res, err)
	}
}

func TestQuerySpansGrain(t *testing.T) {
	st := tqStore(t)
	res := tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"tool_calls", "tool_error_rate"}, By: []string{"tool"}}))
	rows := tqRows(res)
	if !tqNear(rows["refund"], 1, 1) || !tqNear(rows["lookup_order"], 2, 0) || res.Rows[0].Keys[0] != "lookup_order" {
		t.Fatalf("tool_calls, tool_error_rate by tool: %v", rows)
	}
	if got := tqRows(tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"retrievals", "spans", "failed_spans"}})))[""]; !tqNear(got, 1, 7, 1) {
		t.Fatalf("retrievals, spans, failed_spans: %v, want 1, 7, 1", got)
	}

	// percentile_cont(0.95) over 100, 200 and 300 sits at position 0.95 * (3 - 1) = 1.9 of the sorted values (from 0):
	// 200 + 0.9 * (300 - 200) = 290.
	pos := 0.95 * 2
	p95 := 200 + (pos-1)*(300-200)
	res = tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"step_latency_p95_ms"}, By: []string{"span_type"}}))
	rows = tqRows(res)
	if len(rows) != 3 || !tqNear(rows["tool"], p95) || !tqNear(rows["agent"], 2000) || !tqNear(rows["retriever"], 40) {
		t.Fatalf("step_latency_p95_ms by span_type: %v, want tool %v, agent 2000, retriever 40", rows, p95)
	}
	if res.Source != analytics.SourceRaw {
		t.Fatalf("source %s over whole past hours, want raw", res.Source)
	}

	res = tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"tool_calls", "tool_error_rate"}, By: []string{"tool"},
		Where: "tool:refund"}))
	if rows := tqRows(res); len(rows) != 1 || !tqNear(rows["refund"], 1, 1) {
		t.Fatalf("where tool:refund: %v, want refund only", rows)
	}
	if got := tqRows(tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"spans"}, Where: "user:user-7"})))[""]; !tqNear(got, 2) {
		t.Fatalf("spans where user:user-7: %v, want the two root spans that carry it", got)
	}

	_, err := st.Query(context.Background(), tqProject, core.QuerySpec{Measures: []string{"spans"}, By: []string{"tool"},
		Since: tqT0.Add(-401 * 24 * time.Hour), Until: tqT0}, time.Now())
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "a query covers at most 400 days (31 with interval hour); this one covers 401 days" {
		t.Fatalf("401 days at the spans grain: %v", err)
	}
}

func TestQueryTraceGrainsMixed(t *testing.T) {
	st := tqStore(t)
	_, err := st.Query(context.Background(), tqProject, tqWindow(core.QuerySpec{Measures: []string{"traces", "tool_calls"}}), time.Now())
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "traces reads traces and tool_calls reads spans; one query reads one grain" {
		t.Fatalf("traces,tool_calls: %v", err)
	}
	_, err = st.Query(context.Background(), tqProject, tqWindow(core.QuerySpec{Measures: []string{"traces"}, Grain: core.GrainCalls}), time.Now())
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "traces reads traces, not calls" {
		t.Fatalf("traces --calls: %v", err)
	}
	// The ledger answers over the same rows as before.
	res := tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"cost_usd", "calls"}, By: []string{"operation"}}))
	if rows := tqRows(res); len(rows) != 1 || !tqNear(rows["support.reply"], 0.0075, 4) {
		t.Fatalf("cost_usd, calls by operation: %v", rows)
	}
}

func TestQueryTraceTopNAndCompare(t *testing.T) {
	st := tqStore(t)
	res := tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"traces"}, By: []string{"trace_name"}, Limit: 1}))
	if len(res.Rows) != 2 || res.Rows[0].Keys[0] != "invoke_agent support-bot" || res.Rows[1].Keys[0] != "_other" ||
		*res.Rows[0].Values[0] != 2 || *res.Rows[1].Values[0] != 1 || *res.Totals.Values[0] != 3 {
		t.Fatalf("traces by trace_name, limit 1: %+v", res.Rows)
	}
	res = tqQuery(t, st, tqWindow(core.QuerySpec{Measures: []string{"traces", "trace_cost_usd"}, By: []string{"trace_name"},
		Compare: analytics.ComparePrevious, Interval: "hour"}))
	if len(res.Rows) != 2 || res.Rows[0].Previous == nil || res.Rows[0].Delta == nil || *res.Rows[0].Delta[0] != 2 ||
		*res.Rows[0].Previous[0] != 0 || res.Totals.Delta == nil || *res.Totals.Delta[0] != 3 || len(res.Rows[0].Keys) != 2 {
		t.Fatalf("traces by trace_name, compare previous, hourly: %+v", res.Rows)
	}
}

func TestTracePresetsRun(t *testing.T) {
	st := testdb.Store(t)
	for _, name := range []string{"cost-per-trace-by-name", "tool-errors-by-tool", "slowest-steps-by-name"} {
		v, ok := analytics.Preset(name)
		if !ok {
			t.Fatalf("preset %s is missing", name)
		}
		q := v.Query
		q.Since = time.Now().Add(-time.Hour)
		if _, err := st.Query(context.Background(), tqProject, q, time.Now()); err != nil {
			t.Errorf("preset %s: %v", name, err)
		}
	}
}
