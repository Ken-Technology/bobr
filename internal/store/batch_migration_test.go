// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// Migration 1022 keeps a row with a privacy requirement off flex and batch, so an older process, which plans
// rows without reading their privacy, fails to put one in such a chunk: the move rolls back and the row stays
// queued. Sync takes it, and flex and batch take a row with none. The check is NOT VALID, so a row written
// before it never fails the migration, and the migration runs again as a no-op. A security rule.
func TestBatchRowPrivacyKeptOffFlexAndBatch(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_rows SET privacy = 'zdr' WHERE job_id = $1 AND seq IN (0, 1)`, job.ID); err != nil {
		t.Fatal(err)
	}
	const check = "batch_rows_privacy_sync_only"
	for _, lane := range []string{core.LaneFlex, core.LaneBatch} {
		out, err := st.CreateChunk(ctx, newChunk(job, "fake-a", lane), []int64{0})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23514" || pg.ConstraintName != check {
			t.Fatalf("a private row onto %s: %+v, %v; want a check violation of %s", lane, out, err, check)
		}
		if state, _, chunk, _, _ := rowState(t, st, job.ID, 0); state != string(core.RowQueued) || chunk != "" {
			t.Fatalf("after %s: row 0 %s in chunk %q, want queued in none", lane, state, chunk)
		}
	}
	if chunks, err := st.ListChunks(ctx, job.ID); err != nil || len(chunks) != 0 {
		t.Fatalf("%d chunks made, %v", len(chunks), err)
	}
	mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0})
	mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{2})

	// A row written before the check: the migration still applies, twice, and leaves the check not validated.
	sql, err := store.Migrations.ReadFile("migrations/1022_batch_row_privacy_lane.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE batch_rows DROP CONSTRAINT ` + check,
		`UPDATE batch_rows SET lane = 'batch' WHERE seq = 1 AND job_id = '` + job.ID + `'`, string(sql), string(sql)} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var validated bool
	if err := st.Pool().QueryRow(ctx, `SELECT convalidated FROM pg_constraint WHERE conname = $1 AND conrelid = 'batch_rows'::regclass`,
		check).Scan(&validated); err != nil || validated {
		t.Fatalf("check %s: validated %v, %v; want it there and not validated", check, validated, err)
	}
}

// Migration 1000 creates the five batch tables: a custom id is unique in its job, an idempotency key is unique per
// creator when it is set, and deleting a job deletes its rows, chunks and events and unlinks its files.
func TestBatchMigrationApplies(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	db := st.Pool()

	for _, table := range []string{"batch_jobs", "batch_rows", "batch_chunks", "batch_events", "batch_files"} {
		var name *string
		if err := db.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&name); err != nil || name == nil {
			t.Fatalf("table %s: %v %v", table, name, err)
		}
	}

	exec := func(sql string, args ...any) error {
		t.Helper()
		_, err := db.Exec(ctx, sql, args...)
		return err
	}
	must := func(sql string, args ...any) {
		t.Helper()
		if err := exec(sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	violates := func(err error, constraint string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23505" || pg.ConstraintName != constraint {
			t.Fatalf("error %v, want a unique violation of %s", err, constraint)
		}
	}

	must(`INSERT INTO projects (name) VALUES ('demo')`)
	const job = "0190a5b2-0000-7000-8000-000000000001"
	insertJob := func(id, key string) error {
		return exec(`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind, idempotency_key)
			VALUES ($1, 'demo', 'support.reply', 'draft', '{"operation":"support.reply"}', 'ci', 'key', $2)`, id, key)
	}
	if err := insertJob(job, "k1"); err != nil {
		t.Fatal(err)
	}
	var source, counts, totals string
	var open bool
	if err := db.QueryRow(ctx, `SELECT source, open, counts::text, totals::text FROM batch_jobs WHERE id = $1`, job).
		Scan(&source, &open, &counts, &totals); err != nil || source != "native" || open || counts != "{}" || totals != "{}" {
		t.Fatalf("job defaults: source %q open %v counts %s totals %s (%v)", source, open, counts, totals, err)
	}

	// The same non-empty idempotency key for one creator is refused; an empty key never is.
	violates(insertJob("0190a5b2-0000-7000-8000-000000000002", "k1"), "batch_jobs_idempotency")
	if err := exec(`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind, idempotency_key)
		VALUES ('0190a5b2-0000-7000-8000-000000000003', 'demo', 'support.reply', 'draft', '{}', 'other', 'key', 'k1')`); err != nil {
		t.Fatalf("the same key for another creator: %v", err)
	}
	for _, id := range []string{"0190a5b2-0000-7000-8000-000000000004", "0190a5b2-0000-7000-8000-000000000005"} {
		if err := insertJob(id, ""); err != nil {
			t.Fatalf("a job with no idempotency key: %v", err)
		}
	}

	// A custom id is unique in its job.
	insertRow := func(seq int, customID string) error {
		return exec(`INSERT INTO batch_rows (job_id, seq, id, custom_id, state, request) VALUES ($1, $2, gen_random_uuid(), $3, 'queued', '\x01')`,
			job, seq, customID)
	}
	if err := insertRow(0, "row-1"); err != nil {
		t.Fatal(err)
	}
	violates(insertRow(1, "row-1"), "batch_rows_custom_id")
	if err := insertRow(1, "row-2"); err != nil {
		t.Fatal(err)
	}

	const chunk = "0190a5b2-0000-7000-8000-0000000000c1"
	must(`INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state)
		VALUES ($1, $2, 'demo', 'batch', 'small-1', 'fake-a', 's1', 'planned')`, chunk, job)
	must(`UPDATE batch_rows SET chunk_id = $1 WHERE job_id = $2`, chunk, job)
	must(`INSERT INTO batch_events (job_id, kind, chunk_id, rows) VALUES ($1, 'planned', $2, 2)`, job, chunk)
	must(`INSERT INTO batch_files (id, project, created_by, created_by_kind, purpose, filename, job_id)
		VALUES ('file-1', 'demo', 'ci', 'key', 'batch', 'rows.jsonl', $1)`, job)

	must(`DELETE FROM batch_jobs WHERE id = $1`, job)
	for table, sql := range map[string]string{
		"batch_rows":   `SELECT count(*) FROM batch_rows WHERE job_id = $1`,
		"batch_chunks": `SELECT count(*) FROM batch_chunks WHERE job_id = $1`,
		"batch_events": `SELECT count(*) FROM batch_events WHERE job_id = $1`,
		"batch_files":  `SELECT count(*) FROM batch_files WHERE job_id = $1`,
	} {
		var n int
		if err := db.QueryRow(ctx, sql, job).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still holds %d rows of the deleted job (%v)", table, n, err)
		}
	}
	var files int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM batch_files WHERE id = 'file-1' AND job_id IS NULL`).Scan(&files); err != nil || files != 1 {
		t.Errorf("the file of the deleted job: %d rows with no job (%v), want it kept and unlinked", files, err)
	}
}
