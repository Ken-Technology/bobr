// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"
)

// The migrations after 1103 read at most one row of spans, however many it holds. A migration runs in one
// transaction, and span writes wait for the locks it takes on spans until it commits, so a migration that read the
// table whole, as building an index does, would hold ingest for as long as the read takes: minutes on a large trace
// store.
//
// A database upgraded from a version that writes capture_off but keeps no record of the capture-off traces still
// finds those traces capture off: until the job has read the spans stored before 1105, a trace's check reads its
// stored spans; the job's reads record each such trace, pending, so its cleanup runs with today's rules; and a span an
// older process stores with capture_off after the upgrade records its trace too.
func TestMigrationsAfter1103ReadNoSpans(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn := freshDatabase(ctx, t)
	files, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	apply := func(m migration) {
		t.Helper()
		sql, err := Migrations.ReadFile(m.file)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		read := func() int64 {
			t.Helper()
			var n int64
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(seq_tup_read + coalesce(idx_tup_fetch, 0)), 0)
				FROM pg_stat_xact_user_tables WHERE relname = 'spans'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		before := read()
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", m.file, err)
		}
		if n := read() - before; m.version > 1103 && n > 1 {
			t.Errorf("%s read %d rows of spans, want at most 1", m.file, n)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const onTrace, offTrace, laterTrace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc"
	spans := func(trace string, from, to int, off bool) {
		t.Helper()
		if _, err := conn.Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at,
			status, capture_off) SELECT 'demo', $1, lpad(to_hex(g), 16, '0'), gen_random_uuid(), 'step', 'span', 'internal',
			now(), now(), 'ok', $4 FROM generate_series($2::int, $3::int) g`, trace, from, to, off); err != nil {
			t.Fatal(err)
		}
	}
	upgraded := false
	for _, m := range files {
		if m.version > 1103 && !upgraded {
			// What a version with 1103 stored: a trace with capture on, and a trace one of whose spans is capture off.
			spans(onTrace, 1, 2000, false)
			spans(offTrace, 2001, 2001, false)
			spans(offTrace, 2002, 2002, true)
			upgraded = true
		}
		apply(m)
	}

	u, err := url.Parse(cmp.Or(os.Getenv("BOBR_TEST_DATABASE_URL"), defaultTestDatabaseURL))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + conn.Config().Database
	st, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	offIs := func(when string, want ...string) {
		t.Helper()
		got, err := st.CaptureOffTraces(ctx, "demo", []string{onTrace, offTrace, laterTrace})
		var ids []string
		for id := range got {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		if err != nil || !slices.Equal(ids, want) {
			t.Errorf("%s: capture-off traces %v (%v), want %v", when, ids, err, want)
		}
	}
	offIs("before the job read the earlier spans", offTrace)
	for rounds := 1; ; rounds++ {
		done, err := st.ScanCaptureOff(ctx, 500)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			if rounds != 5 { // 2,002 spans, 500 a read: the fifth reads the last 2
				t.Errorf("the job read the earlier spans in %d reads, want 5", rounds)
			}
			break
		}
		if rounds > 10 {
			t.Fatal("the job does not finish reading the earlier spans")
		}
	}
	offIs("after the job read them", offTrace)
	spans(laterTrace, 3000, 3000, true) // an older process, still running during a rolling upgrade
	offIs("after an older process stored a capture-off span", offTrace, laterTrace)
	pending, err := st.PendingCaptureOff(ctx, 10)
	if err != nil || !slices.Equal(pending["demo"], []string{offTrace, laterTrace}) || len(pending) != 1 {
		t.Errorf("pending: %v %v, want %s and %s of demo", pending, err, offTrace, laterTrace)
	}
}
