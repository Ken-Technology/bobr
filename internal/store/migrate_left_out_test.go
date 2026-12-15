// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// An open read of calls, such as an export, holds a lock 0005's ALTER waits for, and every ledger write and calls
// read that comes after waits behind 0005 while it waits. So 0005 waits at most 5 seconds: then it fails with a lock
// timeout and leaves nothing behind, the reads and writes of calls go on, and the next start applies it.
func TestMigration0005GivesUpOnALongCallsReader(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, st := migratedTo(ctx, t, 4)
	reader, err := otherConn(ctx, t, conn).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(ctx) }()
	if _, err := reader.Exec(ctx, `SELECT count(*) FROM calls`); err != nil {
		t.Fatal(err)
	}

	mctx, mcancel := context.WithTimeout(ctx, 15*time.Second)
	defer mcancel()
	start := time.Now()
	done := migrating(mctx, t, st, conn)
	if _, err := otherConn(ctx, t, conn).Exec(ctx, `SELECT count(*) FROM calls`); err != nil {
		t.Fatalf("a read of calls behind 0005: %v", err)
	}
	if waited := time.Since(start); waited > 7*time.Second {
		t.Errorf("a read of calls waited %v behind 0005, want at most about 5s", waited.Round(time.Millisecond))
	}
	err = <-done
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" || !strings.Contains(err.Error(), "0005_calls_left_out.sql") {
		t.Fatalf("Migrate while a read of calls stays open: %v, want a lock timeout (55P03) that names 0005", err)
	}
	var left bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'calls' AND column_name = 'left_out')
		OR EXISTS (SELECT 1 FROM schema_migrations WHERE version = 5)`).Scan(&left); err != nil || left {
		t.Fatalf("0005 left its column or its version behind (%v)", err)
	}

	if err := reader.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate once the read ended: %v", err)
	}
	var column bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'calls' AND column_name = 'left_out')`).
		Scan(&column); err != nil || !column {
		t.Errorf("calls.left_out after the second start: %v (%v), want it", column, err)
	}
}
