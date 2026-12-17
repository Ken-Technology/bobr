// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The fixtures of the retention tests are plain SQL on the columns of 1000_batch.sql.

// sweepJob inserts a job of project in state with ended_at and results_expire_at (nil for none) and rows rows of
// 10 bytes of stand-in sealed text each, and answers its id.
func sweepJob(t *testing.T, st *store.PG, project, state string, endedAt, expireAt *time.Time, rows int) string {
	t.Helper()
	id := core.NewID()
	sweepExec(t, st, `INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind, bytes,
		ended_at, results_expire_at) VALUES ($1, $2, 'support.reply', $3, '{}', 'k1', 'key', $4, $5, $6)`,
		id, project, state, rows*10, endedAt, expireAt)
	for i := range rows {
		sweepExec(t, st, `INSERT INTO batch_rows (job_id, seq, id, custom_id, state, bytes, request, result)
			VALUES ($1, $2, $3, $4, 'succeeded', 10, '\x0102', '\x0304')`, id, i+1, core.NewID(), fmt.Sprintf("c%d", i))
	}
	return id
}

// sweepChunk inserts a batch-lane chunk of the job on vendor in state, holding files, created at created and
// submitted at submitted (nil for never), and answers its id.
func sweepChunk(t *testing.T, st *store.PG, jobID, project, vendor string, state core.ChunkState, files []string, created time.Time,
	submitted *time.Time) string {
	t.Helper()
	id := core.NewID()
	if files == nil {
		files = []string{}
	}
	sweepExec(t, st, `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state, vendor_batch_id,
		vendor_files, created_at, submitted_at) VALUES ($1, $2, $3, 'batch', 'small-1', $4, 'small-1', $5, $6, $7, $8, $9)`,
		id, jobID, project, vendor, string(state), "vb-"+id, files, created, submitted)
	return id
}

func sweepExec(t *testing.T, st *store.PG, query string, args ...any) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func sweepCount(t *testing.T, st *store.PG, query string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// expireOf is a job's results_expire_at; nil when it has none.
func expireOf(t *testing.T, st *store.PG, jobID string) *time.Time {
	t.Helper()
	var at *time.Time
	if err := st.Pool().QueryRow(context.Background(), `SELECT results_expire_at FROM batch_jobs WHERE id = $1`, jobID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func timePtr(t time.Time) *time.Time { return &t }

// Only the project's ended jobs with no expiry get one: ended_at plus the days given.
func TestSetBatchResultsExpiry(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	ended := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	had := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	done := sweepJob(t, st, "p1", "completed", &ended, nil, 0)
	running := sweepJob(t, st, "p1", "running", nil, nil, 0)
	kept := sweepJob(t, st, "p1", "completed", &ended, &had, 0)
	other := sweepJob(t, st, "p2", "completed", &ended, nil, 0)

	n, err := st.SetBatchResultsExpiry(ctx, "p1", 3)
	if err != nil || n != 1 {
		t.Fatalf("SetBatchResultsExpiry = %d, %v; want 1", n, err)
	}
	if at := expireOf(t, st, done); at == nil || !at.Equal(ended.AddDate(0, 0, 3)) {
		t.Errorf("the ended job expires at %v, want %v", at, ended.AddDate(0, 0, 3))
	}
	if at := expireOf(t, st, running); at != nil {
		t.Errorf("the running job got an expiry: %v", at)
	}
	if at := expireOf(t, st, kept); at == nil || !at.Equal(had) {
		t.Errorf("the job that had an expiry now has %v", at)
	}
	if at := expireOf(t, st, other); at != nil {
		t.Errorf("the job of p2 got an expiry: %v", at)
	}
}

// Expired rows go in statements of at most limit, with the job's stored bytes; the job, its chunk, its events and
// its ledger rows stay, and a job not yet expired keeps its rows.
func TestDeleteExpiredBatchRows(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ended := now.AddDate(0, 0, -8)
	a := sweepJob(t, st, "p1", "completed", &ended, timePtr(now.Add(-time.Hour)), 3)
	b := sweepJob(t, st, "p1", "completed", &ended, timePtr(now.Add(24*time.Hour)), 2)
	sweepChunk(t, st, a, "p1", "fake-a", core.ChunkEnded, nil, ended, &ended)
	sweepExec(t, st, `INSERT INTO batch_events (job_id, kind) VALUES ($1, 'created'), ($1, 'completed')`, a)
	callID := core.NewID()
	sweepExec(t, st, `INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor,
		vendor_model, status, cost_source, trusted, source, lane, job_id) VALUES ($1, $1, 1, 'p1', $2, 'support.reply', 'support',
		'default', 'chat', 'small-1', 'fake-a', 'small-1', 'ok', 'none', true, 'gateway', 'batch', $3)`, callID, ended, a)

	for i, want := range []int64{2, 1, 0} {
		n, err := st.DeleteExpiredBatchRows(ctx, now, 2)
		if err != nil || n != want {
			t.Fatalf("call %d: DeleteExpiredBatchRows = %d, %v; want %d", i+1, n, err, want)
		}
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, a); n != 0 {
		t.Errorf("job A has %d rows left", n)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, b); n != 2 {
		t.Errorf("job B has %d rows, want 2", n)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_jobs WHERE id = $1 AND bytes = 0`, a); n != 1 {
		t.Errorf("job A is gone or still counts stored bytes")
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_jobs WHERE id = $1 AND bytes = 20`, b); n != 1 {
		t.Errorf("job B is gone or lost its stored bytes")
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_chunks WHERE job_id = $1`, a); n != 1 {
		t.Errorf("job A has %d chunks, want 1", n)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_events WHERE job_id = $1`, a); n != 2 {
		t.Errorf("job A has %d events, want 2", n)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM calls WHERE id = $1 AND job_id = $2`, callID, a); n != 1 {
		t.Errorf("job A's ledger row is gone")
	}
	if _, stored, err := st.BatchUsage(ctx, "p1"); err != nil || stored != 20 {
		t.Errorf("p1 stores %d bytes, %v; want job B's 20", stored, err)
	}
}

// An ended job that never got an expiry (its project's snapshot kept failing) loses its rows 30 days after it
// ended, the most results_days allows; one that ended 29 days ago and a running job keep theirs. A security rule:
// row text never outlives the longest results window.
func TestDeleteExpiredBatchRowsWithoutExpiry(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old, young := now.AddDate(0, 0, -31), now.AddDate(0, 0, -29)
	a := sweepJob(t, st, "p1", "completed", &old, nil, 2)
	b := sweepJob(t, st, "p1", "completed", &young, nil, 1)
	c := sweepJob(t, st, "p1", "running", nil, nil, 1)

	n, err := st.DeleteExpiredBatchRows(ctx, now, 10)
	if err != nil || n != 2 {
		t.Fatalf("DeleteExpiredBatchRows = %d, %v; want 2", n, err)
	}
	for job, want := range map[string]int{a: 0, b: 1, c: 1} {
		if n := sweepCount(t, st, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, job); n != want {
			t.Errorf("job %s has %d rows, want %d", job, n, want)
		}
	}
	if at := expireOf(t, st, a); at != nil {
		t.Errorf("the sweep set an expiry on job A: %v", at)
	}
}

// A job that ended before the cutoff goes with its events, chunks and rows; a younger job and a running one stay.
func TestDeleteOldBatchJobs(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	oldEnd, youngEnd := now.AddDate(0, 0, -91), now.AddDate(0, 0, -89)
	a := sweepJob(t, st, "p1", "completed", &oldEnd, timePtr(oldEnd.AddDate(0, 0, 7)), 1)
	b := sweepJob(t, st, "p1", "completed", &youngEnd, timePtr(youngEnd.AddDate(0, 0, 7)), 1)
	c := sweepJob(t, st, "p1", "running", nil, nil, 1)
	for _, job := range []string{a, b, c} {
		sweepChunk(t, st, job, "p1", "fake-a", core.ChunkEnded, nil, oldEnd, &oldEnd)
		sweepExec(t, st, `INSERT INTO batch_events (job_id, kind) VALUES ($1, 'created'), ($1, 'completed')`, job)
	}

	n, err := st.DeleteOldBatchJobs(ctx, now.AddDate(0, 0, -90), 500)
	if err != nil || n != 1 {
		t.Fatalf("DeleteOldBatchJobs = %d, %v; want 1", n, err)
	}
	for _, table := range []string{"batch_jobs", "batch_events", "batch_chunks", "batch_rows"} {
		col := "job_id"
		if table == "batch_jobs" {
			col = "id"
		}
		if n := sweepCount(t, st, `SELECT count(*) FROM `+table+` WHERE `+col+` = $1`, a); n != 0 {
			t.Errorf("job A has %d %s left", n, table)
		}
		for _, job := range []string{b, c} {
			want := map[string]int{"batch_jobs": 1, "batch_events": 2, "batch_chunks": 1, "batch_rows": 1}[table]
			if n := sweepCount(t, st, `SELECT count(*) FROM `+table+` WHERE `+col+` = $1`, job); n != want {
				t.Errorf("job %s has %d %s, want %d", job, n, table, want)
			}
		}
	}
	if n, err := st.DeleteOldBatchJobs(ctx, now.AddDate(0, 0, -90), 500); err != nil || n != 0 {
		t.Fatalf("the second DeleteOldBatchJobs = %d, %v; want 0", n, err)
	}
}

// The list is the vendor's ended, failed and abandoned chunks of the project that still hold files and were
// submitted before the cutoff, oldest first, cut at limit.
func TestSweepableBatchChunks(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ended := now.AddDate(0, 0, -3)
	job := sweepJob(t, st, "p1", "completed", &ended, nil, 0)
	other := sweepJob(t, st, "p2", "completed", &ended, nil, 0)
	files := func(n int) []string { return []string{fmt.Sprintf("file-in-%d", n), fmt.Sprintf("file-out-%d", n)} }

	want := map[core.ChunkState]string{}
	for i, state := range []core.ChunkState{core.ChunkPlanned, core.ChunkSubmitting, core.ChunkRunning, core.ChunkCanceling,
		core.ChunkEnded, core.ChunkFailed, core.ChunkAbandoned} {
		// Older for the later states, so the order the list answers is not the order of insert.
		at := now.Add(-48*time.Hour - time.Duration(i)*time.Minute)
		want[state] = sweepChunk(t, st, job, "p1", "fake-a", state, files(i), now.AddDate(0, 0, -3), &at)
	}
	sweepChunk(t, st, job, "p1", "fake-a", core.ChunkAbandoned, nil, now.AddDate(0, 0, -3), timePtr(now.Add(-48*time.Hour)))
	sweepChunk(t, st, job, "p1", "fake-a", core.ChunkAbandoned, files(8), now.Add(-2*time.Hour), timePtr(now.Add(-time.Hour)))
	sweepChunk(t, st, job, "p1", "fake-b", core.ChunkAbandoned, files(9), now.AddDate(0, 0, -3), timePtr(now.Add(-48*time.Hour)))
	sweepChunk(t, st, other, "p2", "fake-a", core.ChunkAbandoned, files(10), now.AddDate(0, 0, -3), timePtr(now.Add(-48*time.Hour)))
	// Never submitted: created_at counts.
	neverSent := sweepChunk(t, st, job, "p1", "fake-a", core.ChunkFailed, files(11), now.Add(-72*time.Hour), nil)

	got, err := st.SweepableBatchChunks(ctx, "p1", "fake-a", now.Add(-24*time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{neverSent, want[core.ChunkAbandoned], want[core.ChunkFailed], want[core.ChunkEnded]}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
		if c.Project != "p1" || c.Vendor != "fake-a" || c.VendorModel != "small-1" || c.Lane != core.LaneBatch ||
			c.VendorBatchID != "vb-"+c.ID || len(c.VendorFiles) != 2 || c.JobID != job {
			t.Errorf("chunk %+v", c)
		}
	}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("chunks %v, want %v", ids, wantIDs)
	}
	got, err = st.SweepableBatchChunks(ctx, "p1", "fake-a", now.Add(-24*time.Hour), 2)
	if err != nil || len(got) != 2 || got[0].ID != wantIDs[0] || got[1].ID != wantIDs[1] {
		t.Fatalf("with limit 2: %v, %v", got, err)
	}
}

// The files are emptied only while they are still the list given.
func TestClearBatchChunkFiles(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	job := sweepJob(t, st, "p1", "completed", &now, nil, 0)
	files := []string{"file-in", "file-out"}
	stale := sweepChunk(t, st, job, "p1", "fake-a", core.ChunkAbandoned, files, now, &now)
	held := sweepChunk(t, st, job, "p1", "fake-a", core.ChunkAbandoned, files, now, &now)

	if ok, err := st.ClearBatchChunkFiles(ctx, stale, []string{"file-in"}); err != nil || ok {
		t.Fatalf("with a stale list: %v, %v; want false", ok, err)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_chunks WHERE id = $1 AND vendor_files = $2`, stale, files); n != 1 {
		t.Errorf("a stale list changed the files")
	}
	if ok, err := st.ClearBatchChunkFiles(ctx, held, files); err != nil || !ok {
		t.Fatalf("with the files it holds: %v, %v; want true", ok, err)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_chunks WHERE id = $1 AND cardinality(vendor_files) = 0`, held); n != 1 {
		t.Errorf("the files were not emptied")
	}
	if ok, err := st.ClearBatchChunkFiles(ctx, "not-a-chunk", files); err != nil || ok {
		t.Errorf("an id that is not one: %v, %v", ok, err)
	}
}

// Retention takes the row locks of its jobs before it deletes any of their rows, in id order, as the scheduler and a
// tenant delete take them: a job's lock, then its rows. So a transaction that holds an expired job's lock and then
// deletes one of its rows, as a tenant delete's batch does, never deadlocks with it: retention waits for the lock,
// then deletes the rows left. Deleting the rows first, it held a row the other waited on while it waited on the job,
// and Postgres aborted one of the two.
func TestDeleteExpiredBatchRowsLocksJobsFirst(t *testing.T) {
	st := batchStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ended := now.AddDate(0, 0, -8)
	job := sweepJob(t, st, "p1", "completed", &ended, timePtr(now.Add(-time.Hour)), 3)

	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM batch_jobs WHERE id = $1 FOR UPDATE`, job); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var n int64
	var serr error
	go func() {
		defer close(done)
		n, serr = st.DeleteExpiredBatchRows(ctx, now, 10)
	}()
	waitForLockWait(t, st, "transactionid", "batch_jobs", done)
	if _, err := tx.Exec(ctx, `DELETE FROM batch_rows WHERE job_id = $1 AND seq = 2`, job); err != nil {
		t.Fatalf("the row delete under the job's lock: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	if serr != nil || n != 2 {
		t.Fatalf("DeleteExpiredBatchRows = %d, %v; want the 2 rows left", n, serr)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, job); n != 0 {
		t.Errorf("the job has %d rows left", n)
	}
	if n := sweepCount(t, st, `SELECT count(*) FROM batch_jobs WHERE id = $1 AND bytes = 0`, job); n != 1 {
		t.Errorf("the job still counts stored bytes")
	}
}
