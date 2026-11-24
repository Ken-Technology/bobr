// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestBudgetSchema checks migration 0300: each budgets table with its columns and primary key, the unique claim
// of an alert, both calls indexes, and that no text column of the eight tables may be null.
func TestBudgetSchema(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	tables := map[string]struct{ columns, key string }{
		"budget_defs":     {"project budget def_hash created_at counted_at", "project budget def_hash"},
		"budget_spend":    {"project budget def_hash window_start bucket spent updated_at", "project budget def_hash window_start bucket"},
		"budget_leases":   {"project budget def_hash window_start bucket node amount unused in_flight expires_at", "project budget def_hash window_start bucket node"},
		"budget_alerts":   {"id project budget def_hash bucket window_start kind threshold payload fired_at delivered_at delivery_error", "id"},
		"budget_nodes":    {"id started_at last_seen version", "id"},
		"vendor_capacity": {"credential vendor_model node project vendor concurrency rpm tpm in_flight limits_source last_rate_limit_at updated_at", "credential vendor_model node"},
		"vendor_holds":    {"project vendor key_id reason held_until set_at", "project vendor key_id"},
		"vendor_bills":    {"project vendor day amount_usd source imported_at", "project vendor day"},
	}
	strs := func(sql string, args ...any) []string {
		t.Helper()
		rows, _ := st.Pool().Query(ctx, sql, args...)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for table, want := range tables {
		columns := strs(`SELECT column_name::text FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`, table)
		if got := strings.Join(columns, " "); got != want.columns {
			t.Errorf("table %s columns:\n got  %s\n want %s", table, got, want.columns)
		}
		key := strs(`SELECT a.attname::text FROM pg_index i
			JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
			WHERE i.indrelid = $1::regclass AND i.indisprimary
			ORDER BY array_position(i.indkey::int2[], a.attnum)`, "public."+table)
		if got := strings.Join(key, " "); got != want.key {
			t.Errorf("table %s primary key (%s), want (%s)", table, got, want.key)
		}
		if nullable := strs(`SELECT column_name::text FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = $1 AND data_type = 'text' AND is_nullable = 'YES'`, table); len(nullable) > 0 {
			t.Errorf("table %s has text columns that may be null: %v", table, nullable)
		}
	}

	unique := strs(`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = 'public.budget_alerts'::regclass AND contype = 'u'`)
	if want := "UNIQUE (project, budget, def_hash, bucket, window_start, kind, threshold)"; !slices.Equal(unique, []string{want}) {
		t.Errorf("budget_alerts unique constraints %v, want %q", unique, want)
	}

	indexes := map[string]string{
		"calls_project_tenant_time": "ON public.calls USING btree (project, tenant, started_at) WHERE (tenant <> ''::text)",
		"calls_project_vendor_time": "ON public.calls USING btree (project, vendor, started_at)",
		"budget_leases_node":        "ON public.budget_leases USING btree (node)",
		"budget_alerts_project_id":  "ON public.budget_alerts USING btree (project, id DESC)",
	}
	for name, want := range indexes {
		def := strs(`SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND indexname = $1`, name)
		if len(def) != 1 || !strings.HasSuffix(def[0], want) {
			t.Errorf("index %s: %v, want one ending %q", name, def, want)
		}
	}
}
