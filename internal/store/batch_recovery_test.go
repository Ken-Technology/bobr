// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// sqlT runs one statement on the test database.
func sqlT(t *testing.T, st *store.PG, query string, args ...any) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// chunkT reads one chunk.
func chunkT(t *testing.T, st *store.PG, jobID, chunkID string) core.BatchChunk {
	t.Helper()
	cs, err := st.ListChunks(context.Background(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.ID == chunkID {
			return c
		}
	}
	t.Fatalf("no chunk %s", chunkID)
	return core.BatchChunk{}
}

// submittingSince puts a chunk in submitting, made ago before now.
func submittingSince(t *testing.T, st *store.PG, chunkID string, ago time.Duration) {
	t.Helper()
	sqlT(t, st, `UPDATE batch_chunks SET state = 'submitting', created_at = now() - make_interval(secs => $2) WHERE id = $1`,
		chunkID, ago.Seconds())
}

// Only the job's chunks submitting since before are listed: not a newer one, not a running one, not another job's.
func TestStaleSubmitting(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 4, now)
	other := runningJob(t, st, 1, now)
	old := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0})
	fresh := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{1})
	running := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{2})
	otherOld := mustChunk(t, st, newChunk(other, "fake-a", core.LaneBatch), []int64{0})
	submittingSince(t, st, old.ID, 10*time.Minute)
	submittingSince(t, st, fresh.ID, time.Minute)
	submittingSince(t, st, otherOld.ID, 10*time.Minute)
	sqlT(t, st, `UPDATE batch_chunks SET state = 'running', created_at = now() - interval '10 minutes' WHERE id = $1`, running.ID)

	got, err := st.StaleSubmitting(ctx, job.ID, now.Add(-5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != old.ID || got[0].State != core.ChunkSubmitting {
		t.Fatalf("stale chunks %+v, want only %s", got, old.ID)
	}
	if got, err := st.StaleSubmitting(ctx, "not-a-uuid", now); err != nil || len(got) != 0 {
		t.Fatalf("a bad job id: %v, %v", got, err)
	}
}

// AdoptChunk moves a submitting chunk to running once, with the vendor batch and a poll due now; ResetChunk moves
// another back to planned once, its rows still in it.
func TestAdoptAndResetChunk(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	job := runningJob(t, st, 4, now)
	a := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0, 1})
	b := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{2, 3})
	submittingSince(t, st, a.ID, 10*time.Minute)
	submittingSince(t, st, b.ID, 10*time.Minute)

	ref := core.VendorBatchRef{ID: "batch_77", Files: []string{"file_in_77"}}
	if ok, err := st.AdoptChunk(ctx, a.ID, ref, now); err != nil || !ok {
		t.Fatalf("adopt: %v, %v", ok, err)
	}
	c := chunkT(t, st, job.ID, a.ID)
	if c.State != core.ChunkRunning || c.VendorBatchID != "batch_77" || !slices.Equal(c.VendorFiles, ref.Files) ||
		c.NextPollAt == nil || !c.NextPollAt.Equal(now) || c.SubmittedAt == nil || !c.SubmittedAt.Equal(now) {
		t.Fatalf("adopted chunk %+v", c)
	}
	if ok, err := st.AdoptChunk(ctx, a.ID, core.VendorBatchRef{ID: "batch_78"}, now); err != nil || ok {
		t.Fatalf("a second adopt: %v, %v", ok, err)
	}
	if c := chunkT(t, st, job.ID, a.ID); c.VendorBatchID != "batch_77" {
		t.Fatalf("a second adopt changed the chunk: %+v", c)
	}

	if ok, err := st.ResetChunk(ctx, b.ID); err != nil || !ok {
		t.Fatalf("reset: %v, %v", ok, err)
	}
	c = chunkT(t, st, job.ID, b.ID)
	if c.State != core.ChunkPlanned || c.VendorBatchID != "" || time.Since(c.CreatedAt) > time.Minute {
		t.Fatalf("reset chunk %+v", c)
	}
	rows, err := st.ChunkRows(ctx, b.ID)
	if err != nil || len(rows) != 2 || rows[0].State != core.RowRunning || rows[1].State != core.RowRunning {
		t.Fatalf("the reset chunk's rows %+v, %v", rows, err)
	}
	if ok, err := st.ResetChunk(ctx, b.ID); err != nil || ok {
		t.Fatalf("a reset of a planned chunk: %v, %v", ok, err)
	}
	if ok, err := st.ResetChunk(ctx, a.ID); err != nil || ok {
		t.Fatalf("a reset of a running chunk: %v, %v", ok, err)
	}
}

// Only sync and flex rows running for longer than the bound go back to the queue, with no chunk and their attempts
// at least the ledger's highest; answered counts those whose call has an ok ledger row. A chunk none of whose rows
// still run ends.
func TestRequeueStaleRows(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 5, now)
	syncChunk := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0, 2})
	flexChunk := mustChunk(t, st, newChunk(job, "fake-a", core.LaneFlex), []int64{1})
	batchChunk := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{3})
	for _, c := range []*core.BatchChunk{syncChunk, flexChunk, batchChunk} {
		setChunkState(t, st, c.ID, core.ChunkRunning)
	}
	sqlT(t, st, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1 AND seq IN (0, 1, 3)`, job.ID)
	sqlT(t, st, `UPDATE batch_rows SET attempts = 2 WHERE job_id = $1 AND seq = 1`, job.ID)
	var rowID string
	if err := st.Pool().QueryRow(ctx, `SELECT id::text FROM batch_rows WHERE job_id = $1 AND seq = 0`, job.ID).Scan(&rowID); err != nil {
		t.Fatal(err)
	}
	first, third := callRow(rowID, 1, "support.reply", now.Add(-19*time.Minute)), callRow(rowID, 3, "support.reply", now.Add(-18*time.Minute))
	first.Status, first.ErrorKind = "error", core.ErrServer
	first.Project, third.Project = "p1", "p1"
	if _, err := st.InsertCalls(ctx, []core.CallRow{first, third}); err != nil {
		t.Fatal(err)
	}
	before := getJobT(t, st, job.ID).Counts

	requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute))
	if err != nil || requeued != 2 || answered != 1 {
		t.Fatalf("requeued %d, answered %d, %v; want 2, 1", requeued, answered, err)
	}
	for _, want := range []struct {
		seq      int64
		state    core.RowState
		chunk    string
		attempts int
	}{
		{0, core.RowQueued, "", 3},
		{1, core.RowQueued, "", 2},
		{2, core.RowRunning, syncChunk.ID, 0},
		{3, core.RowRunning, batchChunk.ID, 0},
		{4, core.RowQueued, "", 0},
	} {
		var state, chunk string
		var attempts int
		if err := st.Pool().QueryRow(ctx, `SELECT state, coalesce(chunk_id::text, ''), attempts FROM batch_rows WHERE job_id = $1 AND seq = $2`,
			job.ID, want.seq).Scan(&state, &chunk, &attempts); err != nil {
			t.Fatal(err)
		}
		if state != string(want.state) || chunk != want.chunk || attempts != want.attempts {
			t.Errorf("row %d: %s in %q, %d attempts; want %s in %q, %d", want.seq, state, chunk, attempts, want.state, want.chunk, want.attempts)
		}
	}
	after := getJobT(t, st, job.ID).Counts
	if after.Running != before.Running-2 || after.Queued != before.Queued+2 || after.Total != before.Total {
		t.Fatalf("counts %+v, before %+v", after, before)
	}
	if c := chunkT(t, st, job.ID, flexChunk.ID); c.State != core.ChunkEnded || c.EndedAt == nil {
		t.Fatalf("the emptied flex chunk %+v", c)
	}
	if c := chunkT(t, st, job.ID, syncChunk.ID); c.State != core.ChunkRunning {
		t.Fatalf("the sync chunk with a row still running %+v", c)
	}

	if requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute)); err != nil || requeued != 0 || answered != 0 {
		t.Fatalf("a second pass: %d, %d, %v", requeued, answered, err)
	}
}

// A repoll moves an abandoned vendor batch to canceling, due for a poll now, and makes its running job due now; a
// dry run changes nothing; another state, a chunk with no vendor batch and another project's chunk are refused.
func TestRepollChunk(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	job := runningJob(t, st, 4, now.Add(time.Hour))
	a := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0})
	b := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{1})
	running := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{2})
	noBatch := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{3})
	for _, c := range []*core.BatchChunk{a, b} {
		sqlT(t, st, `UPDATE batch_chunks SET state = 'abandoned', vendor_batch_id = 'batch_' || left(id::text, 8), ended_at = now(),
			next_poll_at = now() + interval '1 day', poll_lease_until = now() + interval '5 minutes' WHERE id = $1`, c.ID)
	}
	sqlT(t, st, `UPDATE batch_chunks SET state = 'running', vendor_batch_id = 'batch_r' WHERE id = $1`, running.ID)
	setChunkState(t, st, noBatch.ID, core.ChunkAbandoned)

	got, err := st.RepollChunk(ctx, "p1", a.ID, now, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || got.State != core.ChunkCanceling || got.NextPollAt == nil || !got.NextPollAt.Equal(now) ||
		got.PollLeaseUntil != nil || got.EndedAt != nil {
		t.Fatalf("repolled chunk %+v", got)
	}
	if c := chunkT(t, st, job.ID, a.ID); c.State != core.ChunkCanceling || c.EndedAt != nil {
		t.Fatalf("stored chunk %+v", c)
	}
	var due time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT next_tick_at FROM batch_jobs WHERE id = $1`, job.ID).Scan(&due); err != nil || !due.Equal(now) {
		t.Fatalf("the job is due at %v, want %v: %v", due, now, err)
	}

	beforeB := chunkT(t, st, job.ID, b.ID)
	dry, err := st.RepollChunk(ctx, "p1", b.ID, now.Add(time.Minute), true)
	if err != nil || dry.State != core.ChunkAbandoned || dry.EndedAt == nil {
		t.Fatalf("dry run: %+v, %v", dry, err)
	}
	if afterB := chunkT(t, st, job.ID, b.ID); afterB.State != beforeB.State || !afterB.NextPollAt.Equal(*beforeB.NextPollAt) || afterB.EndedAt == nil {
		t.Fatalf("a dry run changed the chunk: %+v", afterB)
	}

	if _, err := st.RepollChunk(ctx, "p1", running.ID, now, false); !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), "is running") {
		t.Fatalf("a running chunk: %v", err)
	}
	if _, err := st.RepollChunk(ctx, "p1", noBatch.ID, now, true); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("an abandoned chunk with no vendor batch: %v", err)
	}
	if _, err := st.RepollChunk(ctx, "p2", b.ID, now, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another project's chunk: %v", err)
	}
	if _, err := st.RepollChunk(ctx, "p1", "nope", now, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a bad id: %v", err)
	}
	if c := chunkT(t, st, job.ID, b.ID); c.State != core.ChunkAbandoned {
		t.Fatalf("another project's repoll moved the chunk: %+v", c)
	}
}
