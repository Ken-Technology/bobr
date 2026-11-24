// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// Every observability store method answers ErrNotBuilt until its task lands.
func TestObservabilityStubs(t *testing.T) {
	ctx := context.Background()
	var st *store.PG // the stubs touch nothing
	now := time.Now()
	for name, call := range map[string]func() error{
		"Query":            func() error { _, err := st.Query(ctx, "demo", core.QuerySpec{}); return err },
		"ListViews":        func() error { _, err := st.ListViews(ctx, "demo", "ana"); return err },
		"PutView":          func() error { return st.PutView(ctx, core.View{}) },
		"DeleteView":       func() error { return st.DeleteView(ctx, "demo", "", "v1") },
		"AlertStates":      func() error { _, err := st.AlertStates(ctx, "demo", ""); return err },
		"PutAlertStates":   func() error { return st.PutAlertStates(ctx, nil, nil) },
		"ListAlertEvents":  func() error { _, err := st.ListAlertEvents(ctx, "demo", "a1", 0, 50); return err },
		"AddIngestStats":   func() error { return st.AddIngestStats(ctx, "demo", now, map[string]int64{"accepted": 1}) },
		"IngestStats":      func() error { _, err := st.IngestStats(ctx, "demo", now); return err },
		"PutExportHealth":  func() error { return st.PutExportHealth(ctx, nil) },
		"ExportHealth":     func() error { _, err := st.ExportHealth(ctx, "demo"); return err },
		"MarkRollupsDirty": func() error { return st.MarkRollupsDirty(ctx, "demo", now.Add(-time.Hour), now) },
		"RefreshRollups":   func() error { _, err := st.RefreshRollups(ctx, 10); return err },
	} {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", name, err)
		}
	}
}

// Inserting ledger rows marks the UTC hour of each row dirty, once per project and hour.
func TestCallsHourlyDirtyTrigger(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	hour := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	row := func(project string, at time.Time) core.CallRow {
		id := core.NewID()
		r := callRow(id, 1, "support.reply", at)
		r.Project = project
		return r
	}
	dirty := func() []string {
		t.Helper()
		rows, err := st.Pool().Query(ctx, `SELECT project, hour FROM calls_hourly_dirty ORDER BY project, hour`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var p string
			var h time.Time
			if err := rows.Scan(&p, &h); err != nil {
				t.Fatal(err)
			}
			out = append(out, p+" "+h.UTC().Format(time.RFC3339))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	check := func(step string, want ...string) {
		t.Helper()
		if got := dirty(); !slices.Equal(got, want) {
			t.Fatalf("%s: dirty hours %q, want %q", step, got, want)
		}
	}

	if n, err := st.InsertCalls(ctx, []core.CallRow{
		row("p1", hour.Add(5*time.Minute)), row("p1", hour.Add(50*time.Minute)), row("p1", hour.Add(90*time.Minute)),
	}); err != nil || n != 3 {
		t.Fatalf("insert: %d %v", n, err)
	}
	check("three rows in two hours", "p1 2026-03-04T10:00:00Z", "p1 2026-03-04T11:00:00Z")

	if n, err := st.InsertCalls(ctx, []core.CallRow{row("p1", hour.Add(20*time.Minute))}); err != nil || n != 1 {
		t.Fatalf("second insert: %d %v", n, err)
	}
	check("another row at 10:00", "p1 2026-03-04T10:00:00Z", "p1 2026-03-04T11:00:00Z")

	// A row stamped in another zone counts in its UTC hour.
	other := row("p2", time.Date(2026, 3, 4, 12, 30, 0, 0, time.FixedZone("x", 2*3600)))
	if n, err := st.InsertCalls(ctx, []core.CallRow{other}); err != nil || n != 1 {
		t.Fatalf("p2 insert: %d %v", n, err)
	}
	check("a row of p2", "p1 2026-03-04T10:00:00Z", "p1 2026-03-04T11:00:00Z", "p2 2026-03-04T10:00:00Z")
}
