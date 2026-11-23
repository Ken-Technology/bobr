// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package testdb makes throwaway databases on the shared test Postgres (make test-db).
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/store"
)

const defaultURL = "postgres://postgres:bobr@127.0.0.1:54329/postgres?sslmode=disable"

// New returns the URL of a fresh database with every migration applied. It is dropped when the test ends.
func New(t testing.TB) string {
	t.Helper()
	u := NewEmpty(t)
	ctx := context.Background()
	st, err := store.Open(ctx, u)
	if err != nil {
		t.Fatalf("testdb: open: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("testdb: migrate: %v", err)
	}
	return u
}

// NewEmpty is New without the migrations.
func NewEmpty(t testing.TB) string {
	t.Helper()
	admin := os.Getenv("BOBR_TEST_DATABASE_URL")
	if admin == "" {
		admin = defaultURL
	}
	au, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("testdb: BOBR_TEST_DATABASE_URL: %v", err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("testdb: the test Postgres does not answer at %s (run make test-db): %v", au.Redacted(), err)
	}
	defer conn.Close(ctx)
	sweep(ctx, conn)
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := fmt.Sprintf("bobr_t_%d_%s", time.Now().Unix(), hex.EncodeToString(b))
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("testdb: create %s: %v", name, err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			t.Logf("testdb: drop %s: %v", name, err)
			return
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Logf("testdb: drop %s: %v", name, err)
		}
	})
	au.Path = "/" + name
	return au.String()
}

// Store opens a store on New(t) and closes it when the test ends.
func Store(t testing.TB) *store.PG {
	t.Helper()
	st, err := store.Open(context.Background(), New(t))
	if err != nil {
		t.Fatalf("testdb: open: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

// sweep drops test databases more than 6 hours old that a killed run left behind.
// It never forces: a database still in use fails to drop and stays.
func sweep(ctx context.Context, conn *pgx.Conn) {
	rows, err := conn.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE 'bobr\_t\_%'`)
	if err != nil {
		return
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-6 * time.Hour).Unix()
	for _, n := range names {
		parts := strings.Split(n, "_") // bobr, t, <unix seconds>, <hex>
		if len(parts) != 4 {
			continue
		}
		if ts, err := strconv.ParseInt(parts[2], 10, 64); err == nil && ts < cutoff {
			_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize())
		}
	}
}
