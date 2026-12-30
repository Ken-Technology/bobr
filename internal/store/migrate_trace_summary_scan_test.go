// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// A summary stored before migration 1210 has no root_status, and nothing summarizes a settled trace again, so its
// row in the list would keep the guess from its names. The migrations after 1210 read at most one row of traces and
// rewrite none: the job reads the earlier summaries a batch at a time in key order (ScanTraceSummaries), marks
// those with no root_status dirty, and RefreshTraces rebuilds them, so the row's status becomes exact.
func TestSummariesBefore1210AreRebuiltInBatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, st := migratedTo(ctx, t, 1200)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// What a version with 1200 stored: five settled traces, each one root span and its summary, no mark left. The
	// root of the second failed.
	trace := func(i int) string { return fmt.Sprintf("%032x", 0xa0+i) }
	for i := 1; i <= 5; i++ {
		status := "ok"
		if i == 2 {
			status = "error"
		}
		exec(`INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
			VALUES ('demo', $1, lpad(to_hex($2::int), 16, '0'), gen_random_uuid(), 'checkout', 'span', 'internal', now(), now(), $3)`,
			trace(i), i, status)
		exec(`INSERT INTO traces (project, trace_id, name, started_at, ended_at, status, spans)
			VALUES ('demo', $1, 'checkout', now(), now(), $2, 1)`, trace(i), status)
	}
	exec(`DELETE FROM traces_dirty`)

	files, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range files {
		if m.version <= 1200 {
			continue
		}
		sql, err := Migrations.ReadFile(m.file)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		read := func() (n int64) {
			t.Helper()
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(seq_tup_read + coalesce(idx_tup_fetch, 0) + n_tup_upd), 0)
				FROM pg_stat_xact_user_tables WHERE relname = 'traces'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		before := read()
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", m.file, err)
		}
		if n := read() - before; n > 1 {
			t.Errorf("%s read or rewrote %d rows of traces, want at most 1", m.file, n)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	count := func(sql string) (n int) {
		t.Helper()
		if err := conn.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM traces WHERE root_status = ''`); n != 5 {
		t.Fatalf("%d summaries with no root_status after the migrations, want 5", n)
	}
	// A trace summarized after the upgrade has its root_status: the job reads it and leaves it alone.
	exec(`UPDATE traces SET root_status = 'ok' WHERE trace_id = $1`, trace(4))

	// Two summaries a read: the third read finds the last one and ends the scan. Each marks only what it read.
	for round, wantMarks := range []int{2, 3, 4} {
		done, err := st.ScanTraceSummaries(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if done != (round == 2) {
			t.Fatalf("read %d: done %v", round+1, done)
		}
		if n := count(`SELECT count(*) FROM traces_dirty`); n != wantMarks {
			t.Fatalf("after read %d: %d marks, want %d", round+1, n, wantMarks)
		}
	}
	if n := count(`SELECT count(*) FROM traces_dirty WHERE trace_id = '` + trace(4) + `'`); n != 0 {
		t.Fatal("the trace that has its root_status was marked")
	}
	// Once the scan has ended a read does nothing, however often the job asks.
	if done, err := st.ScanTraceSummaries(ctx, 2); err != nil || !done {
		t.Fatalf("a read after the scan ended: done %v, %v", done, err)
	}
	if n := count(`SELECT count(*) FROM traces_dirty`); n != 4 {
		t.Fatalf("%d marks after the scan ended, want 4", n)
	}

	if n, err := st.RefreshTraces(ctx, 1000); err != nil || n != 4 {
		t.Fatalf("RefreshTraces: %d %v, want 4", n, err)
	}
	for i := 1; i <= 5; i++ {
		want := "ok"
		if i == 2 {
			want = "error"
		}
		var root, failed string
		if err := conn.QueryRow(ctx, `SELECT root_status, first_failed_step FROM traces WHERE project = 'demo' AND trace_id = $1`, trace(i)).
			Scan(&root, &failed); err != nil {
			t.Fatal(err)
		}
		if root != want || (failed == "checkout") != (i == 2) {
			t.Errorf("trace %d: root_status %q, first_failed_step %q, want %s", i, root, failed, want)
		}
	}
}

// A database that held no trace when it was migrated has no scan stored: the one pass each server start makes
// (ScanTraceSummaries) reads the summaries written since, each with the root_status the job gave it, marks none of
// them and is done.
func TestSummaryScanIsDoneOnAFreshDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, st := migratedTo(ctx, t, 100000)
	if _, err := conn.Exec(ctx, `INSERT INTO traces (project, trace_id, started_at, ended_at, root_status)
		VALUES ('demo', 'later', now(), now(), 'ok')`); err != nil {
		t.Fatal(err)
	}
	if done, err := st.ScanTraceSummaries(ctx, 1000); err != nil || !done {
		t.Fatalf("the scan on a fresh database: done %v, %v", done, err)
	}
	var marks int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM traces_dirty`).Scan(&marks); err != nil || marks != 0 {
		t.Fatalf("%d marks (%v), want none", marks, err)
	}
}
