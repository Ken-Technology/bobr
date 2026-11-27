// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The traces next to agentRun's T (traceT) in the trace list's tests.
const (
	listT2 = "1af7651916cd43dd8448eb211c80319c"
	listT3 = "2af7651916cd43dd8448eb211c80319c"
)

// rawTraceCursor is a trace list cursor written by hand, the way a client could tamper with one.
func rawTraceCursor(order, value, traceID string) string {
	b, _ := json.Marshal(map[string]string{"order": order, "value": value, "trace_id": traceID})
	return base64.RawURLEncoding.EncodeToString(b)
}

// listSpan is a span of trace traceID in project demo, n making its id unique.
func listSpan(traceID string, n int, spanID, parent, name string, start, end int) core.SpanRecord {
	s := sumSpan("demo", n, spanID, parent, name, start, end)
	s.TraceID = traceID
	return s
}

// listRow is a priced gateway call of trace traceID made inside span parent, n making its ids unique.
func listRow(traceID, parent string, n, start int, cost float64) core.CallRow {
	id := fmt.Sprintf("0190a000-0000-7000-8001-%012x", n)
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: sumAt(start), Operation: "support.reply",
		Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: "ok", CostUSD: cost, CostSource: core.CostPriceTable,
		LatencyMS: 20, TraceID: traceID, ParentSpanID: parent, CacheStatus: core.CacheOff, Lane: core.LaneSync,
		Payer: core.PayerOperator, Source: "gateway", Usage: core.Usage{InputTokens: 10, OutputTokens: 5}}
}

// listIDs answers the trace ids of one page of project's list, in the list's order.
func listIDs(t *testing.T, st *store.PG, project string, f core.TraceFilter) []string {
	t.Helper()
	page, _, err := st.ListTraces(context.Background(), project, f)
	if err != nil {
		t.Fatalf("ListTraces %+v: %v", f, err)
	}
	ids := make([]string, len(page))
	for i, s := range page {
		ids[i] = s.TraceID
	}
	return ids
}

// where parses a trace filter or fails the test.
func where(t *testing.T, q string) []core.Filter {
	t.Helper()
	f, err := traces.ParseWhere(q)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return f
}

// putListTraces stores T (agentRun), T2 and T3 in project demo and summarizes them:
//   - T: the agent run of user-7, session sess-42, staging, tags beta and vip, metadata plan=pro, tool spans
//     lookup_order and a failed refund, and priced rows.
//   - T2: user-7, session sess-42, a lookup_order tool span and a priced row, no failure, no environment.
//   - T3: user-8 in production, one span and no row.
func putListTraces(t *testing.T, st *store.PG) {
	t.Helper()
	spans, rows := agentRun("demo")
	root2 := listSpan(listT2, 0x101, "1000000000000001", "", "invoke_agent support-bot", 10000, 11000)
	root2.Type, root2.Agent, root2.UserID, root2.SessionID = core.SpanTypeAgent, "support-bot", "user-7", "sess-42"
	tool2 := listSpan(listT2, 0x102, "1000000000000002", root2.SpanID, "execute_tool lookup_order", 10100, 10300)
	tool2.Type, tool2.Tool, tool2.Operation = core.SpanTypeTool, "lookup_order", "execute_tool"
	root3 := listSpan(listT3, 0x103, "1000000000000003", "", "summarize", 20000, 20500)
	root3.UserID, root3.Environment = "user-8", "production"
	putTrace(t, st, append(spans, root2, tool2, root3), append(rows, listRow(listT2, root2.SpanID, 1, 10400, 0.00005)))
	refresh(t, st, 3)
}

// TestListTracesFilters: the trace filter over summaries built from spans and rows (acceptance step 10 over the
// store).
func TestListTracesFilters(t *testing.T) {
	st := testdb.Store(t)
	putListTraces(t, st)
	for _, c := range []struct {
		q    string
		want []string // newest first
	}{
		{"", []string{listT3, listT2, traceT}},
		{"status:error tool:refund failed:refund env:staging tag:vip meta.plan:pro", []string{traceT}},
		{"user:user-7 cost:>0", []string{listT2, traceT}},
		{"tool:nope", []string{}},
		{"env:default", []string{listT2}},
		{"env:production,staging", []string{listT3, traceT}},
		{"-tag:vip", []string{listT3, listT2}},
		{"type:tool user:user-8", []string{}},
		{"type:tool", []string{listT2, traceT}},
		{"-type:tool", []string{listT3}},
		{"step:execute_tool*", []string{listT2, traceT}},
		{`failed:"execute_tool refund"`, []string{traceT}},
		{"meta.plan:p*", []string{traceT}},
		{"meta.plan:team", []string{}},
		{"-meta.plan:pro", []string{listT3, listT2}},
		{"name:invoke*", []string{listT2, traceT}},
		{"session:sess-42 calls:>=1 steps:<3", []string{listT2}},
		{"tokens:>15 duration:>=2000", []string{traceT}},
		{"agent:support-bot model:small-1 operation:support.reply", []string{listT2, traceT}},
		{"trace_id:" + listT3 + " sensitive:false", []string{listT3}},
		{"sensitive:true", []string{}},
	} {
		if got := listIDs(t, st, "demo", core.TraceFilter{Where: where(t, c.q)}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
}

// TestListTracesOrderAndPages: pages of 2 following next_cursor return every trace once, in each order, ties
// broken by the trace id; the last page has no cursor; a cursor answers only the list and the order it came from.
func TestListTracesOrderAndPages(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	durations := []int{300, 500, 100, 400, 200}
	costs := []float64{0.000002, 0.000005, 0.000001, 0.123456789, 0.000003}
	errs := []int{1, 0, 2, 0, 1} // ties, so the trace id decides
	var spans []core.SpanRecord
	var rows []core.CallRow
	ids := make([]string, 5)
	for i := range 5 {
		ids[i] = fmt.Sprintf("%032x", 0xa00+i)
		start := 10000 * i
		root := listSpan(ids[i], 0x200+10*i, fmt.Sprintf("%016x", 0x200+10*i), "", "run", start, start+durations[i])
		spans = append(spans, root)
		for e := range errs[i] {
			failed := listSpan(ids[i], 0x201+10*i+e, fmt.Sprintf("%016x", 0x201+10*i+e), root.SpanID, "step", start+1, start+2)
			failed.Status = core.SpanStatusError
			spans = append(spans, failed)
		}
		rows = append(rows, listRow(ids[i], root.SpanID, 0x10+i, start+10, costs[i]))
	}
	putTrace(t, st, spans, rows)
	refresh(t, st, 5)

	sums := make([]core.TraceSummary, 5)
	for i, id := range ids {
		sums[i] = getTrace(t, st, "demo", id)
	}
	for order, value := range map[string]func(core.TraceSummary) float64{
		"-started_at":  func(s core.TraceSummary) float64 { return -float64(s.StartedAt.UnixMicro()) },
		"started_at":   func(s core.TraceSummary) float64 { return float64(s.StartedAt.UnixMicro()) },
		"-cost_usd":    func(s core.TraceSummary) float64 { return -s.CostUSD },
		"-duration_ms": func(s core.TraceSummary) float64 { return -float64(s.DurationMS) },
		"-errors":      func(s core.TraceSummary) float64 { return -float64(s.Errors) },
	} {
		want := slices.Clone(sums)
		slices.SortFunc(want, func(a, b core.TraceSummary) int {
			c := cmp.Compare(value(a), value(b))
			if c == 0 && strings.HasPrefix(order, "-") {
				return strings.Compare(b.TraceID, a.TraceID)
			}
			return cmp.Or(c, strings.Compare(a.TraceID, b.TraceID))
		})
		var got []string
		cursor := ""
		for page := 0; ; page++ {
			list, next, err := st.ListTraces(ctx, "demo", core.TraceFilter{Order: order, Limit: 2, Cursor: cursor})
			if err != nil || len(list) > 2 || page > 3 {
				t.Fatalf("%s page %d: %d traces, %v", order, page, len(list), err)
			}
			for _, s := range list {
				got = append(got, s.TraceID)
			}
			if next == "" {
				if page != 2 {
					t.Errorf("%s: the last page is page %d, want 2", order, page)
				}
				break
			}
			cursor = next
		}
		var wantIDs []string
		for _, s := range want {
			wantIDs = append(wantIDs, s.TraceID)
		}
		if !reflect.DeepEqual(got, wantIDs) {
			t.Errorf("%s: %v, want %v", order, got, wantIDs)
		}
	}

	_, costCursor, err := st.ListTraces(ctx, "demo", core.TraceFilter{Order: "-cost_usd", Limit: 2})
	if err != nil || costCursor == "" {
		t.Fatalf("-cost_usd: cursor %q %v", costCursor, err)
	}
	for _, c := range []struct {
		f    core.TraceFilter
		want string
	}{
		{core.TraceFilter{Cursor: costCursor}, "cursor was made for order -cost_usd, not -started_at"},
		{core.TraceFilter{Cursor: "abc"}, "cursor is not one this list gave"},
		// Values Go parses and Postgres refuses: a hex float, NaN, and a NUL in the trace id.
		{core.TraceFilter{Order: "-cost_usd", Cursor: rawTraceCursor("-cost_usd", "0x1p-2", sums[0].TraceID)}, "cursor is not one this list gave"},
		{core.TraceFilter{Order: "-cost_usd", Cursor: rawTraceCursor("-cost_usd", "NaN", sums[0].TraceID)}, "cursor is not one this list gave"},
		{core.TraceFilter{Cursor: rawTraceCursor("-started_at", "2026-01-01T00:00:00Z", "ab\x00cd")}, "cursor is not one this list gave"},
		{core.TraceFilter{Order: "cost"}, "order must be one of -started_at, started_at, -cost_usd, -duration_ms, -errors"},
		{core.TraceFilter{Where: []core.Filter{{Key: "colour", Op: core.FilterEq, Values: []string{"red"}}}}, "unknown key colour"},
	} {
		if _, _, err := st.ListTraces(ctx, "demo", c.f); !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%+v: %v, want an ErrInvalid %q", c.f, err, c.want)
		}
	}
}

// TestListTracesLimits: limit 0 answers 50, 200 answers 200 with a cursor, and 201 or -1 is refused.
func TestListTracesLimits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	spans := make([]core.SpanRecord, 201)
	for i := range spans {
		spans[i] = listSpan(fmt.Sprintf("%032x", 0xb000+i), 0x1000+i, fmt.Sprintf("%016x", 0x1000+i), "", "run", i, i+1)
	}
	putTrace(t, st, spans, nil)
	refresh(t, st, 201)
	for _, c := range []struct{ limit, n int }{{0, 50}, {200, 200}, {1, 1}} {
		list, next, err := st.ListTraces(ctx, "demo", core.TraceFilter{Limit: c.limit})
		if err != nil || len(list) != c.n || next == "" {
			t.Errorf("limit %d: %d traces, cursor %q, %v; want %d and a cursor", c.limit, len(list), next, err, c.n)
		}
	}
	for _, limit := range []int{201, -1} {
		if _, _, err := st.ListTraces(ctx, "demo", core.TraceFilter{Limit: limit}); !errors.Is(err, core.ErrInvalid) ||
			err.Error() != "limit must be from 1 to 200" {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
	// An empty list is [] and no cursor.
	if list, next, err := st.ListTraces(ctx, "nobody", core.TraceFilter{}); err != nil || list == nil || len(list) != 0 || next != "" {
		t.Errorf("an empty project: %v %q %v", list, next, err)
	}
}

// TestListTracesWindow: since (inclusive) and until (exclusive) bound the trace's start.
func TestListTracesWindow(t *testing.T) {
	st := testdb.Store(t)
	putListTraces(t, st) // T starts at sumAt(0), T2 at sumAt(10000), T3 at sumAt(20000)
	for _, c := range []struct {
		since, until int // seconds after spanT0; -1 is open
		want         []string
	}{
		{10, 20, []string{listT2}},
		{10, -1, []string{listT3, listT2}},
		{-1, 10, []string{traceT}},
		{1, 10, []string{}},
		{-1, -1, []string{listT3, listT2, traceT}},
	} {
		var f core.TraceFilter
		if c.since >= 0 {
			f.Since = spanT0.Add(time.Duration(c.since) * time.Second)
		}
		if c.until >= 0 {
			f.Until = spanT0.Add(time.Duration(c.until) * time.Second)
		}
		if got := listIDs(t, st, "demo", f); !reflect.DeepEqual(got, c.want) {
			t.Errorf("since %d until %d: %v, want %v", c.since, c.until, got, c.want)
		}
	}
}

// TestListTracesProject: a trace of another project never shows, whatever the filter.
func TestListTracesProject(t *testing.T) {
	st := testdb.Store(t)
	spans, rows := agentRun("other") // T, in project other
	root2 := listSpan(listT2, 0x101, "1000000000000001", "", "invoke_agent support-bot", 10000, 11000)
	root2.UserID = "user-7"
	putTrace(t, st, append(spans, root2), rows)
	refresh(t, st, 2)
	for _, q := range []string{"", "status:error", "user:user-7", "tool:refund", "meta.plan:pro", "trace_id:" + traceT, "type:tool"} {
		for _, id := range listIDs(t, st, "demo", core.TraceFilter{Where: where(t, q)}) {
			if id == traceT {
				t.Errorf("%q: project demo lists project other's trace", q)
			}
		}
	}
	if got := listIDs(t, st, "other", core.TraceFilter{Where: where(t, "type:tool")}); !reflect.DeepEqual(got, []string{traceT}) {
		t.Errorf("project other: %v", got)
	}
}

// TestListTracesTimeout: a page that runs past the statement timeout (15 seconds; shortened here) answers an
// ErrInvalid that says so.
func TestListTracesTimeout(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	store.SetQueryTimeout(t, 100*time.Millisecond)
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK TABLE traces IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	_, _, err = st.ListTraces(ctx, "demo", core.TraceFilter{})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "the trace list ran past 15 seconds; narrow the window or the filter" {
		t.Fatalf("a page held up by a lock: %v", err)
	}
}
