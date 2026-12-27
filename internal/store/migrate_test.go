// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestMigrateTwiceIsANoOp(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 2; i++ {
		if err := st.Migrate(ctx); err != nil {
			t.Fatalf("migrate %d: %v", i+1, err)
		}
	}
	rows, _ := st.Pool().Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	versions, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil || !slices.Equal(versions, []int32{1, 2, 3, 4, 5, 100, 101, 102, 300, 400, 401, 402, 500, 501, 502, 503, 504, 505, 600, 606, 609, 610, 700, 800, 900, 901, 902, 903, 904, 905, 1000, 1001, 1011, 1012, 1020, 1021, 1022, 1100, 1101, 1102, 1103, 1104, 1105, 1120, 1140, 1180, 1190, 1200, 1210, 1220}) {
		t.Fatalf("schema_migrations: %v %v", versions, err)
	}
	rows, _ = st.Pool().Query(ctx, `SELECT table_name::text FROM information_schema.tables WHERE table_schema = 'public' ORDER BY 1`)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"ab_archive_assignments", "ab_archive_experiments", "ab_archive_readouts", "ab_outcomes", "ab_replays",
		"ab_reports", "alert_events", "alert_states", "api_keys", "batch_chunks",
		"batch_events", "batch_files", "batch_jobs", "batch_rows", "budget_alerts", "budget_defs", "budget_leases",
		"budget_nodes", "budget_spend", "cache_alerts", "cache_calibrations", "cache_plans", "cache_predictions",
		"call_prefixes", "call_verdicts", "calls", "calls_hourly", "calls_hourly_dirty", "capture_off_scan", "capture_off_traces", "captures", "catalog_history",
		"catalog_models", "catalog_offers", "catalog_runs", "catalog_source_state", "change_webhook_cursors",
		"eval_calibrations", "eval_cases", "eval_datasets", "eval_label_items", "eval_results", "eval_runs", "eval_scores",
		"export_health", "family_moves", "inbox_items", "ingest_stats", "notices", "picks", "projects", "prompt_archive", "registry_change_sets", "registry_changes", "registry_former_names", "registry_objects",
		"response_cache", "review_items", "schema_migrations", "secrets", "spans", "tenant_keys", "test_spend_days",
		"test_spend_runs", "trace_comments", "trace_media", "trace_search_projects", "trace_text_dirty", "trace_text_index",
		"traces", "traces_dirty", "traces_summary_scan", "vendor_bills", "vendor_capacity", "vendor_holds", "vendor_listings", "verdict_daily", "views"}
	if err != nil || !slices.Equal(tables, want) {
		t.Fatalf("tables %v (%v), want %v", tables, err, want)
	}
}

func TestMigrateConcurrently(t *testing.T) {
	ctx := context.Background()
	u := testdb.NewEmpty(t)
	errs := make([]error, 3)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := store.Open(ctx, u)
			if err != nil {
				errs[i] = err
				return
			}
			defer st.Close()
			errs[i] = st.Migrate(ctx)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("migrate %d: %v", i, err)
		}
	}
}
