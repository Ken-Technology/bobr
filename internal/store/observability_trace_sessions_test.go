// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The traces of the session tests.
const (
	sessT1 = "5a000000000000000000000000000001"
	sessT2 = "5a000000000000000000000000000002"
	sessT3 = "5a000000000000000000000000000003"
)

// sessSpan is a span of trace traceID in project demo, n making its record id unique.
func sessSpan(traceID string, n int, parent string, start, end int) core.SpanRecord {
	s := sumSpan("demo", n, fmt.Sprintf("%016x", 0x5a00+n), parent, "invoke_agent support-bot", start, end)
	s.TraceID = traceID
	return s
}

// sessRow is attempt attempt of call n, in session session and trace traceID, made inside span parent.
func sessRow(n, attempt int, session, traceID, parent, status string, start int, cost float64) core.CallRow {
	return core.CallRow{ID: fmt.Sprintf("0190a000-0000-7000-8005-%08x%04x", n, attempt),
		CallID: fmt.Sprintf("0190a000-0000-7000-8005-%08x0000", n), Attempt: attempt, Project: "demo", StartedAt: sumAt(start),
		Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: status, CostUSD: cost,
		CostSource: core.CostPriceTable, LatencyMS: 100, TraceID: traceID, ParentSpanID: parent, SessionID: session,
		CacheStatus: core.CacheOff, Lane: core.LaneSync, Payer: core.PayerOperator, Source: "gateway"}
}

// putSessions stores sessions A and B in project demo and summarizes their traces:
//   - A: trace T1 (0 to 2s: the root with session A, user u1, staging and tag vip; a failed child; and a model-call
//     span with no parent whose otel row, 0.1, has no parent span either), trace T2 (10s to 11s: the root with A and
//     u1 in production, and a gateway row of 0.2 made inside it), and a call outside traces of two attempts, error
//     0.001 then ok 0.002, ending at 12.5s.
//   - B: a call outside traces whose only attempt, 0.004 at 20s, failed.
func putSessions(t *testing.T, st *store.PG) (t1, t2 core.TraceSummary) {
	t.Helper()
	ctx := context.Background()
	root1 := sessSpan(sessT1, 1, "", 0, 2000)
	root1.SessionID, root1.UserID, root1.Environment, root1.Tags = "A", "u1", "staging", []string{"vip"}
	failed := sessSpan(sessT1, 2, root1.SpanID, 100, 300)
	failed.Status = core.SpanStatusError
	model := sessSpan(sessT1, 3, "", 400, 700)
	model.Type, model.Model, model.CallID = core.SpanTypeGeneration, "small-1", "0190a000-0000-7000-8005-000000a10000"
	model.ID = model.CallID
	otel := sessRow(0xa1, 1, "A", sessT1, "", "ok", 400, 0.1)
	otel.ID, otel.Source, otel.LatencyMS = model.CallID, "otel", 300

	root2 := sessSpan(sessT2, 4, "", 10000, 11000)
	root2.SessionID, root2.UserID, root2.Environment = "A", "u1", "production"
	inT2 := sessRow(0xa2, 1, "A", sessT2, root2.SpanID, "ok", 10100, 0.2)

	outside := fmt.Sprintf("%032x", 0xa3) // a gateway call's own trace id: no span has it
	first := sessRow(0xa3, 1, "A", outside, "", "error", 12000, 0.001)
	second := sessRow(0xa3, 2, "A", outside, "", "ok", 12200, 0.002)
	second.LatencyMS = 300
	b := sessRow(0xb1, 1, "B", fmt.Sprintf("%032x", 0xb1), "", "error", 20000, 0.004)

	putTrace(t, st, []core.SpanRecord{root1, failed, model, root2}, []core.CallRow{otel, inT2, first, second, b})
	if _, err := st.RefreshTraces(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	return getTrace(t, st, "demo", sessT1), getTrace(t, st, "demo", sessT2)
}

// sessionIDs answers the session ids of one page, in the list's order.
func sessionIDs(t *testing.T, st *store.PG, f core.ListFilter) []string {
	t.Helper()
	page, _, err := st.ListSessions(context.Background(), "demo", f)
	if err != nil {
		t.Fatalf("ListSessions %+v: %v", f, err)
	}
	ids := []string{}
	for _, s := range page {
		ids = append(ids, s.SessionID)
	}
	return ids
}

func sessionLine(t *testing.T, st *store.PG, f core.ListFilter, id string) core.SessionSummary {
	t.Helper()
	page, _, err := st.ListSessions(context.Background(), "demo", f)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range page {
		if s.SessionID == id {
			return s
		}
	}
	t.Fatalf("no session %s in %+v", id, page)
	return core.SessionSummary{}
}

func nearCost(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// TestListSessions: a session's numbers are its traces' plus its calls outside traces; a call of a summarized trace
// counts in that trace only, even with no parent span; the money is a sum of rows to the nano-dollar.
func TestListSessions(t *testing.T) {
	st := testdb.Store(t)
	t1, t2 := putSessions(t, st)
	if t1.SessionID != "A" || t1.Calls != 1 || t1.Errors != 1 || !nearCost(t1.CostUSD, 0.1) || t2.Calls != 1 || t2.Errors != 0 {
		t.Fatalf("the summaries: %+v %+v", t1, t2)
	}
	if got := sessionIDs(t, st, core.ListFilter{}); !reflect.DeepEqual(got, []string{"B", "A"}) {
		t.Fatalf("order: %v, want [B A]", got)
	}
	a := sessionLine(t, st, core.ListFilter{}, "A")
	want := core.SessionSummary{SessionID: "A", FirstAt: t1.StartedAt, LastAt: sumAt(12500), Traces: 2,
		Calls: t1.Calls + t2.Calls + 1, Errors: t1.Errors + t2.Errors, UserID: "u1"}
	if !nearCost(a.CostUSD, 0.303) {
		t.Errorf("A costs %v, want 0.303", a.CostUSD)
	}
	a.CostUSD = 0
	if a != want {
		t.Errorf("A = %+v\nwant %+v", a, want)
	}
	b := sessionLine(t, st, core.ListFilter{}, "B")
	if b.Traces != 0 || b.Calls != 1 || b.Errors != 1 || !nearCost(b.CostUSD, 0.004) || b.UserID != "" ||
		!b.FirstAt.Equal(sumAt(20000)) || !b.LastAt.Equal(sumAt(20100)) {
		t.Errorf("B = %+v", b)
	}
}

// TestListSessionsFilter: user and cost read the line; env and tag hold when a trace of the session has them.
func TestListSessionsFilter(t *testing.T) {
	st := testdb.Store(t)
	putSessions(t, st)
	for q, want := range map[string][]string{
		"user:u1":      {"A"},
		"env:staging":  {"A"},
		"env:prod*":    {"A"},
		"tag:vip":      {"A"},
		"tag:v*":       {"A"},
		"-tag:vip":     {"B"},
		"cost:>0.2":    {"A"},
		"cost:<=0.004": {"B"},
		"env:default":  {},
		"user:u2":      {},
	} {
		f, err := traces.ParseSessionWhere(q)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		if got := sessionIDs(t, st, core.ListFilter{Where: f}); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}

// TestListSessionsPagesAndLimits: pages of one follow the cursor through every session once, the latest last_at
// first; a cursor this list did not give and a limit past 200 are ErrInvalid.
func TestListSessionsPagesAndLimits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	putSessions(t, st)
	c := sessRow(0xc1, 1, "C", fmt.Sprintf("%032x", 0xc1), "", "ok", 30000, 0.000000001)
	if _, err := st.InsertCalls(ctx, []core.CallRow{c}); err != nil {
		t.Fatal(err)
	}
	var got []string
	cursor := ""
	for range 4 {
		page, next, err := st.ListSessions(ctx, "demo", core.ListFilter{Limit: 1, Cursor: cursor})
		if err != nil || len(page) != 1 {
			t.Fatalf("page %d: %+v %v", len(got), page, err)
		}
		got = append(got, page[0].SessionID)
		if cursor = next; cursor == "" {
			break
		}
	}
	if !reflect.DeepEqual(got, []string{"C", "B", "A"}) {
		t.Fatalf("pages: %v, want [C B A] then no cursor", got)
	}
	if page, next, err := st.ListSessions(ctx, "demo", core.ListFilter{Limit: 200}); len(page) != 3 || next != "" || err != nil {
		t.Fatalf("a page of 200: %d %q %v", len(page), next, err)
	}
	for _, f := range []struct {
		f    core.ListFilter
		want string
	}{
		{core.ListFilter{Cursor: "not-a-cursor"}, "cursor is not one this list gave"},
		{core.ListFilter{Cursor: "e30"}, "cursor is not one this list gave"}, // {}
		{core.ListFilter{Limit: 201}, "limit must be from 1 to 200"},
		{core.ListFilter{Limit: -1}, "limit must be from 1 to 200"},
	} {
		if _, _, err := st.ListSessions(ctx, "demo", f.f); !errors.Is(err, core.ErrInvalid) || err.Error() != f.want {
			t.Errorf("sessions %+v: %v, want %q", f.f, err, f.want)
		}
		if _, _, err := st.ListUsers(ctx, "demo", f.f); !errors.Is(err, core.ErrInvalid) || err.Error() != f.want {
			t.Errorf("users %+v: %v, want %q", f.f, err, f.want)
		}
	}
}

// TestListSessionsWindow: the window selects traces and calls by their start; a call of a trace left out of the
// window does not come back as a call outside traces.
func TestListSessionsWindow(t *testing.T) {
	st := testdb.Store(t)
	putSessions(t, st)
	a := sessionLine(t, st, core.ListFilter{Since: sumAt(1)}, "A")
	if a.Traces != 1 || a.Calls != 2 || !nearCost(a.CostUSD, 0.203) || !a.FirstAt.Equal(sumAt(10000)) || a.Errors != 0 {
		t.Fatalf("A since T1's start: %+v", a)
	}
	if got := sessionIDs(t, st, core.ListFilter{Since: sumAt(1), Until: sumAt(12000)}); !reflect.DeepEqual(got, []string{"A"}) {
		t.Fatalf("10s to 12s: %v", got)
	}
	a = sessionLine(t, st, core.ListFilter{Until: sumAt(12000)}, "A")
	if a.Traces != 2 || a.Calls != 2 || !nearCost(a.CostUSD, 0.3) || !a.LastAt.Equal(sumAt(11000)) {
		t.Fatalf("A until 12s: %+v", a)
	}
}

// TestGetSession: a session's line over all time and its traces in start order; an unknown session is not found.
func TestGetSession(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	putSessions(t, st)
	sum, list, err := st.GetSession(ctx, "demo", "A")
	if err != nil {
		t.Fatal(err)
	}
	if line := sessionLine(t, st, core.ListFilter{}, "A"); *sum != line {
		t.Errorf("GetSession: %+v, the list: %+v", *sum, line)
	}
	if len(list) != 2 || list[0].TraceID != sessT1 || list[1].TraceID != sessT2 || list[0].Tags[0] != "vip" {
		t.Errorf("traces: %+v", list)
	}
	if sum, list, err := st.GetSession(ctx, "demo", "B"); err != nil || sum.Calls != 1 || list == nil || len(list) != 0 {
		t.Errorf("B: %+v %v %v", sum, list, err)
	}
	if _, _, err := st.GetSession(ctx, "demo", "nope"); !errors.Is(err, core.ErrNotFound) || err.Error() != "session nope is not stored" {
		t.Errorf("nope: %v", err)
	}
	if _, _, err := st.GetSession(ctx, "other", "A"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("another project: %v", err)
	}
	// No id is no session: not the newest session and the traces that have none.
	if sum, list, err := st.GetSession(ctx, "demo", ""); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an empty id: %+v %d traces, %v; want not found", sum, len(list), err)
	}
}

// TestUsers: a user's line from its trace summaries; the user list takes no filter; pages follow the cursor.
func TestUsers(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t1, t2 := putSessions(t, st)
	list, next, err := st.ListUsers(ctx, "demo", core.ListFilter{})
	if err != nil || next != "" || len(list) != 1 {
		t.Fatalf("ListUsers: %+v %q %v", list, next, err)
	}
	u := list[0]
	if u.UserID != "u1" || u.Traces != 2 || u.Sessions != 1 || !nearCost(u.CostUSD, t1.CostUSD+t2.CostUSD) ||
		u.Errors != t1.Errors+t2.Errors || !u.FirstAt.Equal(t1.StartedAt) || !u.LastAt.Equal(t2.EndedAt) {
		t.Fatalf("u1 = %+v", u)
	}
	where, _ := traces.ParseSessionWhere("user:u1")
	if _, _, err := st.ListUsers(ctx, "demo", core.ListFilter{Where: where}); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "the user list takes no filter" {
		t.Errorf("a filter: %v", err)
	}
	if got, err := st.GetUser(ctx, "demo", "u1"); err != nil || *got != u {
		t.Errorf("GetUser: %+v %v, want %+v", got, err, u)
	}
	if _, err := st.GetUser(ctx, "demo", "nope"); !errors.Is(err, core.ErrNotFound) || err.Error() != "user nope is not stored" {
		t.Errorf("nope: %v", err)
	}
	if got, err := st.GetUser(ctx, "demo", ""); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an empty id: %+v %v; want not found", got, err)
	}
	if list, _, err := st.ListUsers(ctx, "demo", core.ListFilter{Since: sumAt(1)}); err != nil || len(list) != 1 || list[0].Traces != 1 {
		t.Errorf("since T1's start: %+v %v", list, err)
	}

	// A second user, later: pages of one answer u2 then u1.
	root := sessSpan(sessT3, 9, "", 40000, 41000)
	root.UserID = "u2"
	putTrace(t, st, []core.SpanRecord{root}, nil)
	if _, err := st.RefreshTraces(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	var got []string
	cursor := ""
	for range 3 {
		page, next, err := st.ListUsers(ctx, "demo", core.ListFilter{Limit: 1, Cursor: cursor})
		if err != nil || len(page) != 1 {
			t.Fatalf("page %d: %+v %v", len(got), page, err)
		}
		got = append(got, page[0].UserID)
		if cursor = next; cursor == "" {
			break
		}
	}
	if !reflect.DeepEqual(got, []string{"u2", "u1"}) {
		t.Fatalf("pages: %v, want [u2 u1]", got)
	}
	if u2, err := st.GetUser(ctx, "demo", "u2"); err != nil || u2.Sessions != 0 || u2.Traces != 1 {
		t.Errorf("u2, with no session: %+v %v", u2, err)
	}
}

// TestSessionsTimeout: a read held up past the statement limit answers ErrInvalid with its message.
func TestSessionsTimeout(t *testing.T) {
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
	if _, _, err := st.ListSessions(ctx, "demo", core.ListFilter{}); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "the session list ran past 15 seconds; narrow the window or the filter" {
		t.Errorf("sessions: %v", err)
	}
	// The detail reads take no window or filter: their message names what was read.
	if _, _, err := st.GetSession(ctx, "demo", "A"); !errors.Is(err, core.ErrInvalid) || err.Error() != "session A took more than 15 seconds to read" {
		t.Errorf("a session: %v", err)
	}
	if _, err := st.GetUser(ctx, "demo", "u1"); !errors.Is(err, core.ErrInvalid) || err.Error() != "user u1 took more than 15 seconds to read" {
		t.Errorf("a user: %v", err)
	}
	if _, _, err := st.ListUsers(ctx, "demo", core.ListFilter{}); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "the user list ran past 15 seconds; narrow the window" {
		t.Errorf("users: %v", err)
	}
}

// TestGetSessionTraceCap: a session of 1,001 traces answers its line over all of them and its first 1,000 traces.
func TestGetSessionTraceCap(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO traces (project, trace_id, started_at, ended_at, session_id, cost_usd)
		SELECT 'demo', lpad(to_hex(i), 32, '0'), $1::timestamptz + i * interval '1 second',
		$1::timestamptz + i * interval '1 second', 'big', 0.000000001 FROM generate_series(1, 1001) AS i`, spanT0); err != nil {
		t.Fatal(err)
	}
	sum, list, err := st.GetSession(ctx, "demo", "big")
	if err != nil || sum.Traces != 1001 || sum.CostUSD != 0.000001001 || len(list) != 1000 ||
		list[0].TraceID != fmt.Sprintf("%032x", 1) || list[999].TraceID != fmt.Sprintf("%032x", 1000) {
		t.Fatalf("big: %+v, %d traces, %v", sum, len(list), err)
	}
}
