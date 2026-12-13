// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// migratedTo is a fresh database with every migration up to last applied, as Migrate applies them, and a store on it.
func migratedTo(ctx context.Context, t *testing.T, last int) (*pgx.Conn, *PG) {
	t.Helper()
	conn := freshDatabase(ctx, t)
	files, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range files {
		if m.version > last {
			break
		}
		sql, err := Migrations.ReadFile(m.file)
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version)
			return err
		}); err != nil {
			t.Fatalf("apply %s: %v", m.file, err)
		}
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
	t.Cleanup(st.Close)
	return conn, st
}

// otherConn is another connection to conn's database, closed when the test ends.
func otherConn(ctx context.Context, t *testing.T, conn *pgx.Conn) *pgx.Conn {
	t.Helper()
	c, err := pgx.ConnectConfig(ctx, conn.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

// spanInsert is the SQL that stores span $1 of trace $2 of project demo, as a process stores one.
const spanInsert = `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
	VALUES ('demo', $2, $1, gen_random_uuid(), 'step', 'span', 'internal', now(), now(), 'ok')`

// migrating runs Migrate in the background and waits until it is done or its migration waits for a lock on a table;
// it answers Migrate's error, once it returns.
func migrating(ctx context.Context, t *testing.T, st *PG, conn *pgx.Conn) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- st.Migrate(ctx) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var waiting bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock' AND wait_event = 'relation')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting || len(done) > 0 {
			return done
		}
		if time.Now().After(deadline) {
			t.Fatal("Migrate neither finished nor waited for a lock")
		}
	}
}

// Migration 1105 locks spans only to add its triggers, and that lock lets reads of spans go on. So an open read of
// spans, such as an export or a trace list, holds the migration up for no time, and no read or write of spans waits
// for it meanwhile. The index 1104's first form built stays where it was built: dropping it took the strongest lock on
// spans, which waited for every open read while every read and write of spans waited behind it.
func TestMigration1105WaitsForNoReader(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, st := migratedTo(ctx, t, 1104)
	if _, err := conn.Exec(ctx, `CREATE INDEX spans_capture_off ON spans (project, trace_id) WHERE capture_off`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, spanInsert, "0000000000000001", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	reader, err := otherConn(ctx, t, conn).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(ctx) }()
	if _, err := reader.Exec(ctx, `SELECT count(*) FROM spans`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	done := migrating(ctx, t, st, conn)
	other := otherConn(ctx, t, conn)
	if _, err := other.Exec(ctx, `SET statement_timeout = '2s'`); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(ctx, `SELECT count(*) FROM spans WHERE project = 'demo' AND trace_id = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`); err != nil {
		t.Errorf("a read of a trace's spans while 1105 ran: %v", err)
	}
	if _, err := other.Exec(ctx, spanInsert, "0000000000000002", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Errorf("a span write while 1105 ran: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("1105 still runs after %v while a read of spans stays open", time.Since(start).Round(time.Millisecond))
	}
	var index bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('spans_capture_off') IS NOT NULL`).Scan(&index); err != nil || !index {
		t.Errorf("the index 1104's first form built: exists %v (%v), want it kept", index, err)
	}
}

// A write of spans in progress, such as a trace deletion's batch, holds a lock 1105's triggers wait for, and every
// span write that comes after waits behind 1105 while it waits. So 1105 waits at most 5 seconds: then it fails with
// a lock timeout and leaves nothing behind, the span writes go on, and the next start applies it.
func TestMigration1105GivesUpOnALongSpanWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, st := migratedTo(ctx, t, 1104)
	writer, err := otherConn(ctx, t, conn).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback(ctx) }()
	if _, err := writer.Exec(ctx, spanInsert, "0000000000000001", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}

	mctx, mcancel := context.WithTimeout(ctx, 15*time.Second)
	defer mcancel()
	start := time.Now()
	done := migrating(mctx, t, st, conn)
	other := otherConn(ctx, t, conn)
	if _, err := other.Exec(ctx, spanInsert, "0000000000000002", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); err != nil {
		t.Fatalf("a span write behind 1105: %v", err)
	}
	if waited := time.Since(start); waited > 7*time.Second {
		t.Errorf("a span write waited %v behind 1105, want at most about 5s", waited.Round(time.Millisecond))
	}
	err = <-done
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" || !strings.Contains(err.Error(), "1105_capture_off_traces.sql") {
		t.Fatalf("Migrate while a span write stays open: %v, want a lock timeout (55P03) that names 1105", err)
	}
	var left bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('capture_off_traces') IS NOT NULL
		OR EXISTS (SELECT 1 FROM schema_migrations WHERE version = 1105)`).Scan(&left); err != nil || left {
		t.Fatalf("1105 left a table or its version behind (%v)", err)
	}

	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate once the write ended: %v", err)
	}
	var triggers int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_trigger WHERE tgname LIKE 'spans_capture_off_%'`).Scan(&triggers); err != nil || triggers != 2 {
		t.Errorf("triggers after the second start: %d (%v), want 2", triggers, err)
	}
}
