// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package testdb

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/store"
)

// schema lists the database's tables with their columns, its indexes and the migrations it has applied.
func schema(t *testing.T, u string) []string {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.Pool().Query(ctx, `
		SELECT 'column ' || table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || coalesce(column_default, '')
		FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT 'index ' || indexname || ' ' || indexdef FROM pg_indexes WHERE schemaname = 'public'
		UNION ALL SELECT 'migration ' || version FROM schema_migrations`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// A database New copies from the template has the schema of one migrated from empty.
func TestNewMatchesAFreshMigration(t *testing.T) {
	a, b := New(t), New(t)
	if a == b {
		t.Fatalf("two New calls returned the same database %s", a)
	}
	if template() == "" {
		t.Fatal("no template: New migrated each database itself")
	}
	fresh := NewEmpty(t)
	if err := migrate(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	want := schema(t, fresh)
	if len(want) == 0 {
		t.Fatal("a migrated database has no schema")
	}
	for _, u := range []string{a, b} {
		if got := schema(t, u); !slices.Equal(got, want) {
			t.Fatalf("a copy of the template differs from a fresh migration:\n got %d lines\nwant %d lines", len(got), len(want))
		}
	}
}

// The sweep drops a template whose process is gone and keeps this process's own.
func TestSweepTemplates(t *testing.T) {
	own := template()
	if own == "" {
		t.Fatal("no template")
	}
	admin, err := adminURL()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	orphan := newName("bobr_tmpl")
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{orphan}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	sweepTemplates(ctx, conn)
	exists := func(name string) bool {
		var ok bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if exists(orphan) {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{orphan}.Sanitize())
		t.Fatalf("the sweep kept %s, which no process holds", orphan)
	}
	if !exists(own) {
		t.Fatalf("the sweep dropped this process's template %s", own)
	}
}
