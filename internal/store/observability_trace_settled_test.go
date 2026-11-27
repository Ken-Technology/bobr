// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// settledEnd is the t of the settled tests: an hour after the summaries' time zero, in ms.
const settledEnd = 60 * 60 * 1000

// settledTrace stores a one-span trace of project demo that runs from start to end ms (sumAt), in session
// session with the tags, with one priced call inside it when cost is above 0; n makes its ids unique.
func settledTrace(t *testing.T, st *store.PG, n int, session string, start, end int, cost float64, tags ...string) string {
	t.Helper()
	id := fmt.Sprintf("%032x", 0x7e000+n)
	root := sumSpan("demo", 0x7e00+n, fmt.Sprintf("%016x", 0x7e00+n), "", "invoke_agent support-bot", start, end)
	root.TraceID, root.SessionID, root.Tags = id, session, tags
	var rows []core.CallRow
	if cost > 0 {
		rows = append(rows, sessRow(0x7e00+n, 1, session, id, root.SpanID, "ok", start+1, cost))
	}
	putTrace(t, st, []core.SpanRecord{root}, rows)
	return id
}

// settledIDs answers the trace ids SettledTraces answers.
func settledIDs(t *testing.T, st *store.PG, after, before int, q string, limit int) []string {
	t.Helper()
	f := core.TraceFilter{}
	if q != "" {
		f.Where = where(t, q)
	}
	list, err := st.SettledTraces(context.Background(), "demo", sumAt(after), sumAt(before), f, limit)
	if err != nil {
		t.Fatalf("SettledTraces (%d, %d] %q: %v", after, before, q, err)
	}
	ids := []string{}
	for _, s := range list {
		ids = append(ids, s.TraceID)
	}
	return ids
}

const minute = 60 * 1000

func TestSettledTraces(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	tEnd := settledEnd
	a := settledTrace(t, st, 1, "", tEnd-4*minute, tEnd-3*minute, 0)
	b := settledTrace(t, st, 2, "", tEnd-2*minute, tEnd-1*minute, 0, "vip")
	c := settledTrace(t, st, 3, "", tEnd-30*1000, tEnd, 0)
	if _, err := st.RefreshTraces(ctx, 1000); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name          string
		after, before int
		q             string
		limit         int
		want          []string
	}{
		{"(t-2m, t]: the last two, oldest end first", tEnd - 2*minute, tEnd, "", 10, []string{b, c}},
		{"an end equal to after is out, one equal to before is in", tEnd - minute, tEnd, "", 10, []string{c}},
		{"an end after before is out", tEnd - 4*minute, tEnd - minute, "", 10, []string{a, b}},
		{"where tag:vip", tEnd - 4*minute, tEnd, "tag:vip", 10, []string{b}},
		{"limit 1", tEnd - 4*minute, tEnd, "", 1, []string{a}},
	} {
		if got := settledIDs(t, st, tc.after, tc.before, tc.q, tc.limit); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}

	list, err := st.SettledTraces(ctx, "demo", sumAt(tEnd-2*minute), sumAt(tEnd), core.TraceFilter{}, 10)
	if err != nil || len(list) != 2 || list[1].TraceID != c || !list[1].EndedAt.Equal(sumAt(tEnd)) || list[0].Project != "demo" {
		t.Fatalf("the summaries: %+v %v", list, err)
	}
	for name, call := range map[string]func() error{
		"limit 1001": func() error {
			_, err := st.SettledTraces(ctx, "demo", sumAt(0), sumAt(tEnd), core.TraceFilter{}, core.FromTracesMaxRead+1)
			return err
		},
		"limit 0": func() error {
			_, err := st.SettledTraces(ctx, "demo", sumAt(0), sumAt(tEnd), core.TraceFilter{}, 0)
			return err
		},
		"before equal to after": func() error {
			_, err := st.SettledTraces(ctx, "demo", sumAt(tEnd), sumAt(tEnd), core.TraceFilter{}, 10)
			return err
		},
		"sessions limit 1001": func() error {
			_, err := st.SettledSessions(ctx, "demo", sumAt(0), sumAt(tEnd), core.TraceFilter{}, core.FromTracesMaxRead+1)
			return err
		},
		"sessions before before after": func() error {
			_, err := st.SettledSessions(ctx, "demo", sumAt(tEnd), sumAt(0), core.TraceFilter{}, 10)
			return err
		},
	} {
		if err := call(); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if list, err := st.SettledTraces(ctx, "demo", sumAt(0), sumAt(tEnd), core.TraceFilter{}, core.FromTracesMaxRead); err != nil || len(list) != 3 {
		t.Errorf("limit 1000: %d traces, %v", len(list), err)
	}
}

func TestSettledSessions(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	tEnd := settledEnd
	settledTrace(t, st, 1, "A", tEnd-21*minute, tEnd-20*minute, 0.1)
	settledTrace(t, st, 2, "A", tEnd-2*minute, tEnd-minute, 0.2)
	settledTrace(t, st, 3, "B", tEnd-31*minute, tEnd-30*minute, 0.004)
	settledTrace(t, st, 4, "", tEnd-3*minute, tEnd-2*minute, 0) // no session: never a session line
	if _, err := st.RefreshTraces(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	sessions := func(after, before int, q string) []core.SessionSummary {
		t.Helper()
		f := core.TraceFilter{}
		if q != "" {
			f.Where = where(t, q)
		}
		list, err := st.SettledSessions(ctx, "demo", sumAt(after), sumAt(before), f, 10)
		if err != nil {
			t.Fatalf("SettledSessions (%d, %d] %q: %v", after, before, q, err)
		}
		return list
	}
	ids := func(list []core.SessionSummary) []string {
		out := []string{}
		for _, s := range list {
			out = append(out, s.SessionID)
		}
		return out
	}

	got := sessions(tEnd-5*minute, tEnd, "")
	if len(got) != 1 {
		t.Fatalf("(t-5m, t]: %+v, want A", got)
	}
	a := got[0]
	if !nearCost(a.CostUSD, 0.3) {
		t.Errorf("A costs %v, want 0.3", a.CostUSD)
	}
	a.CostUSD = 0
	if want := (core.SessionSummary{SessionID: "A", FirstAt: sumAt(tEnd - 21*minute), LastAt: sumAt(tEnd - minute), Traces: 2, Calls: 2}); a != want {
		t.Errorf("A = %+v\nwant %+v", a, want)
	}
	if got := ids(sessions(tEnd-40*minute, tEnd-25*minute, "")); !reflect.DeepEqual(got, []string{"B"}) {
		t.Errorf("(t-40m, t-25m]: %v, want B only", got)
	}
	// A has a trace that ended in the window, but its last trace ended after it.
	if got := ids(sessions(tEnd-40*minute, tEnd-15*minute, "")); !reflect.DeepEqual(got, []string{"B"}) {
		t.Errorf("(t-40m, t-15m]: %v, want B only: A's last trace is later", got)
	}
	if got := ids(sessions(tEnd-40*minute, tEnd, "")); !reflect.DeepEqual(got, []string{"B", "A"}) {
		t.Errorf("(t-40m, t]: %v, want B then A, by last end", got)
	}
	if got := ids(sessions(tEnd-40*minute, tEnd, "session:B")); !reflect.DeepEqual(got, []string{"B"}) {
		t.Errorf("where session:B: %v, want B", got)
	}
}
