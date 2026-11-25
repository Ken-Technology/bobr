// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// PG has every method of the cache workstream, stubs included.
var _ core.CacheStore = (*store.PG)(nil)

// TestCacheTables checks migration 0100: the six tables, the unlogged response cache, and the unique rules
// the cache tasks lean on.
func TestCacheTables(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	db := st.Pool()

	for _, table := range []string{"response_cache", "call_prefixes", "cache_predictions", "cache_calibrations", "cache_plans", "cache_alerts"} {
		var ok bool
		if err := db.QueryRow(ctx, `SELECT to_regclass('public.' || $1) IS NOT NULL`, table).Scan(&ok); err != nil || !ok {
			t.Errorf("table %s: exists %v, %v", table, ok, err)
		}
	}

	var persistence string
	if err := db.QueryRow(ctx, `SELECT relpersistence::text FROM pg_class WHERE relname = 'response_cache'`).Scan(&persistence); err != nil {
		t.Fatal(err)
	}
	if persistence != "u" {
		t.Errorf("response_cache relpersistence %q, want u (unlogged)", persistence)
	}

	wantUnique := func(label, constraint string, err error) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != constraint {
			t.Errorf("%s: %v, want a unique violation of %s", label, err, constraint)
		}
	}

	// One active plan per project, operation and variant; ended plans are kept beside it.
	plan := `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share, saving_usd_day, active, created_at)
		VALUES ('demo', 'support.reply', 'default', '{"ttl":"long"}', 0.6, 1.5, $1, now())`
	if _, err := db.Exec(ctx, plan, true); err != nil {
		t.Fatalf("first active plan: %v", err)
	}
	_, err := db.Exec(ctx, plan, true)
	wantUnique("second active plan", "cache_plans_one_active", err)
	if _, err := db.Exec(ctx, plan, false); err != nil {
		t.Errorf("an inactive plan beside the active one: %v", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share, saving_usd_day, active, created_at)
		VALUES ('demo', 'support.reply', 'b', '{}', 0, 0, true, now())`); err != nil {
		t.Errorf("an active plan of another variant: %v", err)
	}

	// One alert per project, type, operation, variant and day: a second claim gets no id.
	claim := `INSERT INTO cache_alerts (project, type, operation, variant, day, body, created_at)
		VALUES ('demo', 'cache.tier_changed', 'support.reply', 'default', '2026-11-24', '{"from":"hot","to":"warm"}', now())
		ON CONFLICT DO NOTHING RETURNING id`
	var id int64
	if err := db.QueryRow(ctx, claim).Scan(&id); err != nil || id == 0 {
		t.Fatalf("first claim: id %d, %v", id, err)
	}
	if err := db.QueryRow(ctx, claim).Scan(&id); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second claim: %v, want no row", err)
	}
	var delivered string
	if err := db.QueryRow(ctx, `SELECT delivered::text FROM cache_alerts WHERE id = $1`, id).Scan(&delivered); err != nil || delivered != "{}" {
		t.Errorf("delivered defaults to %q, %v; want {}", delivered, err)
	}

	// One prediction row per project, operation, variant, vendor, vendor model, day and plan: a route
	// that falls back to a second model of the same vendor keeps a row for each model.
	prediction := `INSERT INTO cache_predictions (project, operation, variant, vendor, vendor_model, day, predicted_read, computed_at)
		VALUES ('demo', 'support.reply', 'default', 'fake-a', $1, '2026-11-24', 0.5, now())`
	if _, err := db.Exec(ctx, prediction, "small-1"); err != nil {
		t.Fatalf("first prediction: %v", err)
	}
	if _, err := db.Exec(ctx, prediction, "small-1-other"); err != nil {
		t.Errorf("the same vendor's other model: %v, want its own row", err)
	}
	_, err = db.Exec(ctx, prediction, "small-1")
	wantUnique("second prediction", "cache_predictions_row", err)
}
