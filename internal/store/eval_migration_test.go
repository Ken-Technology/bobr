// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var evalTables = []string{"eval_calibrations", "eval_cases", "eval_datasets", "eval_label_items", "eval_results", "eval_runs",
	"eval_scores", "test_spend_days", "test_spend_runs"}

func TestEvalMigrationFresh(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pool := st.Pool()

	rows, _ := pool.Query(ctx, `SELECT table_name::text FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name = ANY($1) ORDER BY 1`, evalTables)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.Equal(tables, evalTables) {
		t.Fatalf("eval tables %v (%v), want %v", tables, err, evalTables)
	}

	run, result := core.NewID(), core.NewID()
	for _, c := range []struct {
		table string
		sql   string
		args  []any
	}{
		{"projects", `INSERT INTO projects (name) VALUES ('demo')`, nil},
		{"eval_datasets", `INSERT INTO eval_datasets (project, name, kind) VALUES ('demo', 'support-gold', 'cases')`, nil},
		{"eval_cases", `INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input)
			VALUES ('demo', 'support-gold', 'case-1', now(), 'holdout', 'mac', '\x01')`, nil},
		{"eval_runs", `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind)
			VALUES ($1, 'demo', 'run', '{}', '[]', 'server', 'running', 5, 'ci', 'key')`, []any{run}},
		{"eval_results", `INSERT INTO eval_results (id, run_id, project, case_id, candidate, split, status, state)
			VALUES ($1, $2, 'demo', 'case-1', 'stable', 'holdout', 'ok', 'scored')`, []any{result, run}},
		{"eval_scores", `INSERT INTO eval_scores (id, project, result_id, name, source, state)
			VALUES ($1, 'demo', $2, 'non-empty', 'code', 'scored')`, []any{core.NewID(), result}},
		{"eval_label_items", `INSERT INTO eval_label_items (id, project, rubric, subject_key, reason, status)
			VALUES ($1, 'demo', 'helpful', 'result:1', 'disagreement', 'pending')`, []any{core.NewID()}},
		{"eval_calibrations", `INSERT INTO eval_calibrations (id, project, judge, judge_version, rubric_version, judge_model_version, metrics, status)
			VALUES ($1, 'demo', 'helpful', 1, 1, 1, '{}', 'uncalibrated')`, []any{core.NewID()}},
		{"test_spend_runs", `INSERT INTO test_spend_runs (project, run, cap_usd) VALUES ('demo', 'run-1', 5)`, nil},
		{"test_spend_days", `INSERT INTO test_spend_days (project, day) VALUES ('demo', current_date)`, nil},
	} {
		if _, err := pool.Exec(ctx, c.sql, c.args...); err != nil {
			t.Fatalf("insert into %s: %v", c.table, err)
		}
	}
	var split, executor string
	var repeats int
	if err := pool.QueryRow(ctx, `SELECT split, repeats, executor FROM eval_runs WHERE id = $1`, run).Scan(&split, &repeats, &executor); err != nil ||
		split != "all" || repeats != 1 || executor != "server" {
		t.Errorf("eval_runs defaults: split %q repeats %d executor %q (%v)", split, repeats, executor, err)
	}

	for _, c := range []struct {
		name string
		code string
		sql  string
		args []any
	}{
		{"a bad run status", "23514", `INSERT INTO eval_runs (id, project, kind, specs, candidates, executor, status, cap_usd, created_by, created_by_kind)
			VALUES ($1, 'demo', 'run', '{}', '[]', 'server', 'sleeping', 5, 'ci', 'key')`, []any{core.NewID()}},
		{"a bad score source", "23514", `INSERT INTO eval_scores (id, project, result_id, name, source, state)
			VALUES ($1, 'demo', $2, 'non-empty', 'guess', 'scored')`, []any{core.NewID(), result}},
		{"a score on nothing", "23514", `INSERT INTO eval_scores (id, project, name, source, state)
			VALUES ($1, 'demo', 'non-empty', 'code', 'scored')`, []any{core.NewID()}},
		{"a bad case split", "23514", `INSERT INTO eval_cases (project, dataset, id, valid_from, split, content_mac, input)
			VALUES ('demo', 'support-gold', 'case-2', now(), 'all', 'mac', '\x01')`, nil},
		{"a dataset of no project", "23503", `INSERT INTO eval_datasets (project, name, kind) VALUES ('nobody', 'd1', 'cases')`, nil},
		{"a second result for one item", "23505", `INSERT INTO eval_results (id, run_id, project, case_id, candidate, split, status, state)
			VALUES ($1, $2, 'demo', 'case-1', 'stable', 'holdout', 'ok', 'scored')`, []any{core.NewID(), run}},
	} {
		_, err := pool.Exec(ctx, c.sql, c.args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != c.code {
			t.Errorf("%s: %v, want SQLSTATE %s", c.name, err, c.code)
		}
	}
}

func TestEvalMigrationOnFoundationData(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pool := st.Pool()

	// The foundation's migrations only, each applied the way Migrate applies it.
	all := embeddedMigrations(t)
	for _, m := range all {
		if m.version >= 500 {
			continue
		}
		sql, err := store.Migrations.ReadFile(m.file)
		if err != nil {
			t.Fatal(err)
		}
		err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", m.version)
			return err
		})
		if err != nil {
			t.Fatalf("apply %s: %v", m.file, err)
		}
	}

	for _, q := range []string{
		`INSERT INTO projects (name) VALUES ('demo')`,
		`INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
			VALUES ('demo', 'model', 'small-1', 1, '{"types": ["chat"], "route": []}', 'ci')`,
		`INSERT INTO registry_changes (project, kind, name, version, after, reason, actor, actor_kind)
			VALUES ('demo', 'model', 'small-1', 1, '{"types": ["chat"], "route": []}', 'seed', 'ci', 'key')`,
		`INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor, vendor_model,
			status, cost_source, trusted, source)
			VALUES ('0190a8e2-0000-7000-8000-000000000001', '0190a8e2-0000-7000-8000-000000000002', 1, 'demo', now(),
			'support.reply', 'support', 'default', 'chat', 'small-1', 'v1', 'vm1', 'ok', 'price_table', true, 'gateway')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("foundation data: %v", err)
		}
	}
	// Migrate also runs the later blocks' migrations. The columns they add, each with a default, are left out: 0800
	// (adapters) adds facts, units_counted and the four modality token counts to calls, and 1120 (change sets) adds
	// change_set and renamed_from to registry_changes.
	snapshot := func() string {
		var s string
		err := pool.QueryRow(ctx, `SELECT concat_ws(E'\n',
			(SELECT jsonb_agg(to_jsonb(p)) FROM projects p),
			(SELECT jsonb_agg(to_jsonb(o)) FROM registry_objects o),
			(SELECT jsonb_agg(to_jsonb(c) - ARRAY['change_set', 'renamed_from']) FROM registry_changes c),
			(SELECT jsonb_agg(to_jsonb(c) - ARRAY['facts', 'units_counted', 'audio_input_tokens', 'image_input_tokens',
				'audio_output_tokens', 'image_output_tokens']) FROM calls c))`).Scan(&s)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()

	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	rows, _ := pool.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	versions, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	var want []int32
	for _, m := range all {
		want = append(want, int32(m.version))
	}
	if err != nil || !slices.Equal(versions, want) || !slices.Contains(versions, 500) {
		t.Fatalf("schema_migrations after Migrate: %v (%v), want %v", versions, err, want)
	}
	if after := snapshot(); after != before {
		t.Errorf("Migrate changed the foundation rows:\n before %s\n after  %s", before, after)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO eval_datasets (project, name, kind) VALUES ('demo', 'support-gold', 'cases')`); err != nil {
		t.Errorf("insert into eval_datasets for the foundation project: %v", err)
	}
}

type embeddedMigration struct {
	version int
	file    string
}

// embeddedMigrations lists store.Migrations by version, the number before the first "_" of each name, as Migrate reads them.
func embeddedMigrations(t *testing.T) []embeddedMigration {
	t.Helper()
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	var out []embeddedMigration
	for _, e := range entries {
		num, _, _ := strings.Cut(e.Name(), "_")
		v, err := strconv.Atoi(num)
		if err != nil || !strings.HasSuffix(e.Name(), ".sql") {
			t.Fatalf("migration %s: not NNNN_name.sql", e.Name())
		}
		out = append(out, embeddedMigration{version: v, file: path.Join("migrations", e.Name())})
	}
	slices.SortFunc(out, func(a, b embeddedMigration) int { return a.version - b.version })
	return out
}
