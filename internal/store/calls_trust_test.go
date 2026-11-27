// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestTrustedRowReplacesUntrustedTwin: a trusted row takes the place of an untrusted row of its project with its
// external_id, whatever that row's hour, also when the external_id holds a NUL the ledger drops. The hours and the
// trace of the rows it replaced are marked dirty, so the rollup then counts the trusted rows only. Another
// project's untrusted row with that external_id stays. Once the trusted row is stored, a row with its external_id
// is skipped, untrusted or trusted.
func TestTrustedRowReplacesUntrustedTwin(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h1 := rollupHour()
	h2 := h1.Add(2 * time.Hour)
	const trace = "0af7651916cd43dd8448eb211c80319c"
	row := func(project, ext string, trusted bool, at time.Time, cost float64) core.CallRow {
		r := spendRow(project, core.NewID(), 1, at, "support.reply", "support", "fake-a", "ok", cost, core.Usage{InputTokens: 10})
		r.ExternalID, r.Trusted, r.Source = ext, trusted, core.SourceImport
		if !trusted {
			r.Source = core.SourceIngest
		}
		return r
	}
	posted := row("trust-p1", "ext-x", false, h1.Add(10*time.Minute), 0.5)
	posted.TraceID = trace
	postedNUL := row("trust-p1", "ext-\x00nul", false, h1.Add(20*time.Minute), 0.25) // stored as ext-nul
	otherProject := row("trust-p2", "ext-x", false, h1, 0.75)
	if n, err := st.InsertCalls(ctx, []core.CallRow{posted, postedNUL, otherProject}); err != nil || n != 3 {
		t.Fatalf("insert the posted rows: %d, %v", n, err)
	}
	rollupRefresh(t, st)
	if _, err := st.Pool().Exec(ctx, `DELETE FROM traces_dirty`); err != nil {
		t.Fatal(err)
	}

	imported := row("trust-p1", "ext-x", true, h2.Add(5*time.Minute), 0.125)
	importedNUL := row("trust-p1", "ext-\x00nul", true, h2.Add(6*time.Minute), 0.0625)
	if n, err := st.InsertCalls(ctx, []core.CallRow{imported, importedNUL}); err != nil || n != 2 {
		t.Fatalf("insert the imported rows: %d, %v; want 2 stored", n, err)
	}
	ledger := func(project string) map[string]string {
		t.Helper()
		rows, err := st.Pool().Query(ctx, `SELECT external_id, id::text, trusted, cost_usd::text FROM calls WHERE project = $1`, project)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var ext, id, cost string
			var trusted bool
			if err := rows.Scan(&ext, &id, &trusted, &cost); err != nil {
				t.Fatal(err)
			}
			out[ext] = id + " " + map[bool]string{true: "trusted", false: "untrusted"}[trusted] + " " + cost
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := map[string]string{"ext-x": imported.ID + " trusted 0.125000000", "ext-nul": importedNUL.ID + " trusted 0.062500000"}
	if got := ledger("trust-p1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("trust-p1 ledger %v; want only the imported rows %v", got, want)
	}
	if got, want := ledger("trust-p2"), map[string]string{"ext-x": otherProject.ID + " untrusted 0.750000000"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("trust-p2 ledger %v; want its own posted row %v", got, want)
	}
	f := time.RFC3339
	if got, want := rollupDirty(t, st, "trust-p1"), []string{h1.Format(f), h2.Format(f)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dirty hours %v; want the posted rows' hour and the imported rows' hour %v", got, want)
	}
	var traces int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM traces_dirty WHERE project = 'trust-p1' AND trace_id = $1`, trace).Scan(&traces); err != nil || traces != 1 {
		t.Fatalf("the posted row's trace marked %d times, %v; want 1", traces, err)
	}
	rollupRefresh(t, st)
	var hours []string
	rows, err := st.Pool().Query(ctx, `SELECT hour, sum(attempts), sum(cost_usd)::text, bool_and(trusted) FROM calls_hourly
		WHERE project = 'trust-p1' GROUP BY hour ORDER BY hour`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var hour time.Time
		var attempts int64
		var cost string
		var trusted bool
		if err := rows.Scan(&hour, &attempts, &cost, &trusted); err != nil {
			t.Fatal(err)
		}
		hours = append(hours, hour.UTC().Format(f)+" "+cost)
		if attempts != 2 || !trusted {
			t.Errorf("hour %s: %d attempts, trusted %v; want the 2 imported rows", hour.UTC().Format(f), attempts, trusted)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{h2.Format(f) + " 0.187500000"}; !reflect.DeepEqual(hours, want) {
		t.Fatalf("rollup %v; want %v, nothing left of the posted rows", hours, want)
	}

	// Stored trusted rows stay: a row with their external_id is skipped, whether posted or imported.
	again := []core.CallRow{row("trust-p1", "ext-x", false, h2, 9), row("trust-p1", "ext-nul", true, h2, 9)}
	if n, err := st.InsertCalls(ctx, again); err != nil || n != 0 {
		t.Fatalf("insert rows with the stored external_ids: %d, %v; want 0 stored", n, err)
	}
	if got := ledger("trust-p1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("trust-p1 ledger after the skipped rows %v; want %v", got, want)
	}
}
