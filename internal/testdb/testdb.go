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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/store"
)

const defaultURL = "postgres://postgres:bobr@127.0.0.1:54329/postgres?sslmode=disable"

// New returns the URL of a fresh database with every migration applied. It is dropped when the test ends.
//
// The first New in a test process migrates one database, the process's template, and every New copies it
// (CREATE DATABASE ... TEMPLATE), which takes a fraction of the time the migrations take. Each process makes
// its own template with the code it was built from, so a change to the migrations or to Migrate still runs
// in every package's tests. When the template cannot be made or copied, New migrates the database itself.
func New(t testing.TB) string {
	t.Helper()
	if tmpl := template(); tmpl != "" {
		u, err := create(t, tmpl)
		if err == nil {
			return u
		}
		t.Logf("testdb: copy the template %s: %v; migrating a new database instead", tmpl, err)
	}
	u := NewEmpty(t)
	if err := migrate(context.Background(), u); err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return u
}

// NewEmpty is New without the migrations.
func NewEmpty(t testing.TB) string {
	t.Helper()
	u, err := create(t, "")
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return u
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

// create makes a database, a copy of the database from when it is not "", and drops it when the test ends.
func create(t testing.TB, from string) (string, error) {
	t.Helper()
	admin, err := adminURL()
	if err != nil {
		return "", err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin.String())
	if err != nil {
		return "", fmt.Errorf("the test Postgres does not answer at %s (run make test-db): %v", admin.Redacted(), err)
	}
	defer conn.Close(ctx)
	sweep(ctx, conn)
	name := newName("bobr_t")
	sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if from != "" {
		sql += " TEMPLATE " + pgx.Identifier{from}.Sanitize()
	}
	if _, err := conn.Exec(ctx, sql); err != nil {
		return "", fmt.Errorf("create %s: %v", name, err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), admin.String())
		if err != nil {
			t.Logf("testdb: drop %s: %v", name, err)
			return
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Logf("testdb: drop %s: %v", name, err)
		}
	})
	return withDB(admin, name), nil
}

// tmpl is this process's template database.
var tmpl struct {
	once sync.Once
	name string    // "" when it could not be made
	keep *pgx.Conn // open while the process lives, with the template's name as its application_name; held here so it stays open
}

// template returns the name of this process's migrated template database, making it on the first call,
// or "" when it cannot be made. A connection the process holds open names the template in its
// application_name, so the sweep of another process drops the template once this process is gone.
func template() string {
	tmpl.once.Do(func() {
		admin, err := adminURL()
		if err != nil {
			return
		}
		ctx := context.Background()
		name := newName("bobr_tmpl")
		cfg, err := pgx.ParseConfig(admin.String())
		if err != nil {
			return
		}
		cfg.RuntimeParams["application_name"] = name
		keep, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			return
		}
		sweepTemplates(ctx, keep)
		if _, err := keep.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
			_ = keep.Close(ctx)
			return
		}
		if err := migrate(ctx, withDB(admin, name)); err != nil {
			_, _ = keep.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
			_ = keep.Close(ctx)
			return
		}
		tmpl.name, tmpl.keep = name, keep
	})
	return tmpl.name
}

// migrate applies every migration to the database at u.
func migrate(ctx context.Context, u string) error {
	st, err := store.Open(ctx, u)
	if err != nil {
		return fmt.Errorf("open: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %v", err)
	}
	return nil
}

// adminURL is BOBR_TEST_DATABASE_URL, or the default for make test-db.
func adminURL() (*url.URL, error) {
	admin := os.Getenv("BOBR_TEST_DATABASE_URL")
	if admin == "" {
		admin = defaultURL
	}
	au, err := url.Parse(admin)
	if err != nil {
		return nil, fmt.Errorf("BOBR_TEST_DATABASE_URL: %v", err)
	}
	return au, nil
}

// withDB is the admin URL with its database set to name.
func withDB(admin *url.URL, name string) string {
	u := *admin
	u.Path = "/" + name
	return u.String()
}

// newName is <prefix>_<unix seconds>_<8 hex digits>.
func newName(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().Unix(), hex.EncodeToString(b))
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

// sweepTemplates drops the templates of test processes that are gone: no connection names one in its
// application_name any more. It never forces.
func sweepTemplates(ctx context.Context, conn *pgx.Conn) {
	rows, err := conn.Query(ctx, `SELECT d.datname FROM pg_database d WHERE d.datname LIKE 'bobr\_tmpl\_%'
		AND NOT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.application_name = d.datname)`)
	if err != nil {
		return
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, n := range names {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize())
	}
}
