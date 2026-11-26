// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fromcalls

import (
	"context"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	traceA = "0af7651916cd43dd8448eb211c80319c"
	traceB = "1af7651916cd43dd8448eb211c80319c"
)

// traceStore answers ListCalls like the ledger does for a trace filter: only the rows of f.TraceID when it is set.
type traceStore struct{ fakeStore }

func (s *traceStore) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	if f.TraceID == "" {
		return s.fakeStore.ListCalls(ctx, project, f)
	}
	all := s.rows
	s.rows = slices.DeleteFunc(slices.Clone(all), func(r core.CallRow) bool { return r.TraceID != f.TraceID })
	defer func() { s.rows = all }()
	return s.fakeStore.ListCalls(ctx, project, f)
}

// traceRows are two gateway calls of trace A, one of trace B, one with no trace, and an otel row of trace A.
func traceRows() []core.CallRow {
	rs := rows(5)
	rs[0].TraceID, rs[1].TraceID, rs[2].TraceID, rs[4].TraceID = traceA, traceA, traceB, traceA
	rs[4].Source = core.SourceOTel
	return rs
}

func TestCollectByTraceIDs(t *testing.T) {
	st := &traceStore{fakeStore{rows: traceRows()}}
	cases, f := collect(t, &st.fakeStore, &fakeCaptures{}, Input{TraceIDs: []string{traceA}})
	// The fake above ignores the filter; Collect's own check keeps it honest.
	if got := ids(cases); !slices.Equal(got, []string{"call-01", "call-02"}) || f.Calls != 2 || f.Sampled != 2 {
		t.Fatalf("an unfiltering store: cases %v, funnel %+v", got, f)
	}

	st = &traceStore{fakeStore{rows: traceRows()}}
	got, f, err := Collect(context.Background(), st, &fakeCaptures{}, Input{Project: "demo", TraceIDs: []string{traceA}})
	if err != nil {
		t.Fatal(err)
	}
	if ids := ids(got); !slices.Equal(ids, []string{"call-01", "call-02"}) || f != (Funnel{Calls: 2, Sampled: 2}) {
		t.Fatalf("cases %v, funnel %+v", ids, f)
	}
	if len(st.filters) != 1 || st.filters[0].TraceID != traceA || !st.filters[0].Since.IsZero() || !st.filters[0].Until.IsZero() ||
		st.filters[0].Source != core.SourceGateway {
		t.Fatalf("filters %+v, want one read of trace A with no time bounds", st.filters)
	}

	// Two traces: one listing each, cursors starting over.
	st = &traceStore{fakeStore{rows: traceRows(), page: 1}}
	got, _, err = Collect(context.Background(), st, &fakeCaptures{}, Input{Project: "demo", TraceIDs: []string{traceA, traceB}})
	if err != nil {
		t.Fatal(err)
	}
	if ids := ids(got); !slices.Equal(ids, []string{"call-01", "call-02", "call-03"}) {
		t.Fatalf("cases %v", ids)
	}
	var traces []string
	for _, f := range st.filters {
		traces = append(traces, f.TraceID+"@"+f.Cursor)
	}
	if want := []string{traceA + "@", traceA + "@1", traceA + "@2", traceB + "@"}; !slices.Equal(traces, want) {
		t.Fatalf("reads %v, want %v", traces, want)
	}
}

// The traces share one scan limit: past it, the traces left are not read and the funnel is capped.
func TestCollectByTraceIDsCapped(t *testing.T) {
	defer func(n int) { scanLimit = n }(scanLimit)
	scanLimit = 3
	st := &traceStore{fakeStore{rows: traceRows()}}
	_, f, err := Collect(context.Background(), st, &fakeCaptures{}, Input{Project: "demo", TraceIDs: []string{traceA, traceB}})
	if err != nil {
		t.Fatal(err)
	}
	if !f.Capped || f.Calls != 2 || len(st.filters) != 1 {
		t.Fatalf("funnel %+v after %d reads, want capped after trace A's 3 rows", f, len(st.filters))
	}
}
