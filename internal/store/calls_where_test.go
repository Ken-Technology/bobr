// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// whereRows stores six rows of project where-p1 over two operations, two vendors, two statuses and two costs,
// and one row of another project that every filter below would keep. It returns the six ids by name, r1 oldest.
func whereRows(t *testing.T) (*store.PG, map[string]string) {
	t.Helper()
	st := testdb.Store(t)
	base := time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Second)
	rows := []core.CallRow{
		spendRow("where-p1", core.NewID(), 1, base, "support.reply", "support", "fake-a", "error", 0.005, core.Usage{}),
		spendRow("where-p1", core.NewID(), 1, base.Add(1*time.Minute), "support.reply", "support", "fake-a", "ok", 0.02, core.Usage{}),
		spendRow("where-p1", core.NewID(), 1, base.Add(2*time.Minute), "support.reply", "support", "fake-b", "ok", 0.005, core.Usage{}),
		spendRow("where-p1", core.NewID(), 1, base.Add(3*time.Minute), "support.other", "support", "fake-a", "error", 0.02, core.Usage{}),
		spendRow("where-p1", core.NewID(), 1, base.Add(4*time.Minute), "support.other", "support", "fake-b", "error", 0.005, core.Usage{}),
		spendRow("where-p1", core.NewID(), 1, base.Add(5*time.Minute), "support.other", "support", "fake-b", "ok", 0.02, core.Usage{}),
		spendRow("where-p2", core.NewID(), 1, base, "support.reply", "support", "fake-a", "error", 0.02, core.Usage{}),
	}
	if _, err := st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for i, name := range []string{"r1", "r2", "r3", "r4", "r5", "r6"} {
		ids[name] = rows[i].ID
	}
	return st, ids
}

// whereList lists one page of project where-p1 with filter f, its Where parsed from q, and returns the ids.
func whereList(t *testing.T, st *store.PG, q string, f core.CallFilter) ([]string, string) {
	t.Helper()
	var err error
	if f.Where, err = analytics.ParseWhere(q); err != nil {
		t.Fatalf("ParseWhere(%q): %v", q, err)
	}
	rows, next, err := st.ListCalls(context.Background(), "where-p1", f)
	if err != nil {
		t.Fatalf("ListCalls(%q): %v", q, err)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids, next
}

// whereIDs maps names to ids, newest first as ListCalls answers: r6 before r1.
func whereIDs(ids map[string]string, ns ...string) []string {
	var out []string
	for _, n := range slices.Backward(ns) {
		out = append(out, ids[n])
	}
	return out
}

// TestListCallsWhere: the parsed grammar filters the call list, ANDed with the single-column fields.
func TestListCallsWhere(t *testing.T) {
	st, ids := whereRows(t)
	for _, c := range []struct {
		q    string
		f    core.CallFilter
		want []string
	}{
		{"vendor:fake-a -status:ok", core.CallFilter{}, whereIDs(ids, "r1", "r4")},
		{"vendor:fake-a -status:ok", core.CallFilter{Operation: "support.reply"}, whereIDs(ids, "r1")},
		{"operation:support.*", core.CallFilter{}, whereIDs(ids, "r1", "r2", "r3", "r4", "r5", "r6")},
		{"cost:>0.01", core.CallFilter{}, whereIDs(ids, "r2", "r4", "r6")},
		{"op:support.other vendor:fake-a,fake-b status:error", core.CallFilter{}, whereIDs(ids, "r4", "r5")},
		{"cost:>0.01", core.CallFilter{Vendor: "fake-b", Since: time.Now().Add(-time.Hour)}, whereIDs(ids, "r6")},
		{"", core.CallFilter{Status: "ok"}, whereIDs(ids, "r2", "r3", "r6")},
	} {
		got, next := whereList(t, st, c.q, c.f)
		if !slices.Equal(got, c.want) || next != "" {
			t.Errorf("q %q with %+v: ids %v next %q, want %v", c.q, c.f, got, next, c.want)
		}
	}
}

// TestListCallsWherePages: with a limit of 1, following next_cursor with the same Where returns each
// matching row once, newest first, and no other.
func TestListCallsWherePages(t *testing.T) {
	st, ids := whereRows(t)
	const q = "vendor:fake-a,fake-b -status:ok"
	f := core.CallFilter{Limit: 1, Since: time.Now().Add(-time.Hour), Group: "support"}
	var got []string
	for page := 0; ; page++ {
		if page > 5 {
			t.Fatalf("more than five pages: %v", got)
		}
		p, next := whereList(t, st, q, f)
		if len(p) != 1 {
			t.Fatalf("page %d holds %d rows, want 1", page, len(p))
		}
		got = append(got, p...)
		if next == "" {
			break
		}
		f.Cursor = next
	}
	if want := whereIDs(ids, "r1", "r4", "r5"); !slices.Equal(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
}
