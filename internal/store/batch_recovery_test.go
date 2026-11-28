// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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

// AdoptChunk refuses a vendor batch another chunk holds, of another job and on another vendor name too: the chunk
// stays submitting, with no batch, so recovery sends it again. No writer can make a second holder on one vendor.
func TestAdoptChunkRefusesAHeldBatch(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	jobA, jobB := runningJob(t, st, 3, now), runningJob(t, st, 6, now)
	a := mustChunk(t, st, newChunk(jobA, "fake-a", core.LaneBatch), []int64{0, 1, 2})
	b := mustChunk(t, st, newChunk(jobB, "fake-a", core.LaneBatch), []int64{0, 1, 2})
	other := mustChunk(t, st, newChunk(jobB, "fake-b", core.LaneBatch), []int64{3, 4, 5})
	for _, id := range []string{a.ID, b.ID, other.ID} {
		submittingSince(t, st, id, 10*time.Minute)
	}
	held := core.VendorBatchRef{ID: "msgbatch_1"}
	if ok, err := st.AdoptChunk(ctx, a.ID, held, now); err != nil || !ok {
		t.Fatalf("adopt: %v, %v", ok, err)
	}
	for _, c := range []*core.BatchChunk{b, other} {
		if ok, err := st.AdoptChunk(ctx, c.ID, held, now); err != nil || ok {
			t.Fatalf("an adopt of a batch chunk %s holds, by a chunk on %s: %v, %v; want false", a.ID, c.Vendor, ok, err)
		}
		if got := chunkT(t, st, jobB.ID, c.ID); got.State != core.ChunkSubmitting || got.VendorBatchID != "" {
			t.Fatalf("the refused chunk %+v", got)
		}
	}
	if c := chunkT(t, st, jobA.ID, a.ID); c.State != core.ChunkRunning || c.VendorBatchID != held.ID {
		t.Fatalf("the holder %+v", c)
	}
	if ok, err := st.ResetChunk(ctx, b.ID); err != nil || !ok {
		t.Fatalf("a reset of the refused chunk: %v, %v", ok, err)
	}

	_, err := st.Pool().Exec(ctx, `UPDATE batch_chunks SET state = 'running', vendor_batch_id = $2 WHERE id = $1`, b.ID, held.ID)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" || pg.ConstraintName != "batch_chunks_vendor_batch" {
		t.Fatalf("a second chunk of fake-a on %s: %v, want a unique violation of batch_chunks_vendor_batch", held.ID, err)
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

// rowAt reads one row's state, chunk, attempts and error.
func rowAt(t *testing.T, st *store.PG, jobID string, seq int64) (state, chunk string, attempts int, kind, msg string) {
	t.Helper()
	if err := st.Pool().QueryRow(context.Background(), `SELECT state, coalesce(chunk_id::text, ''), attempts, error_kind, error_message
		FROM batch_rows WHERE job_id = $1 AND seq = $2`, jobID, seq).Scan(&state, &chunk, &attempts, &kind, &msg); err != nil {
		t.Fatal(err)
	}
	return
}

// planNode is one node of an EXPLAIN (ANALYZE, FORMAT JSON) plan.
type planNode struct {
	Relation  string     `json:"Relation Name"`
	Rows      float64    `json:"Actual Rows"`
	Loops     float64    `json:"Actual Loops"`
	Filtered  float64    `json:"Rows Removed by Filter"`
	Rechecked float64    `json:"Rows Removed by Index Recheck"`
	Plans     []planNode `json:"Plans"`
}

// read is how many rows of table rel the node and its children read: each scan's rows returned or removed by a
// filter, which EXPLAIN gives per loop, times its loops.
func (n planNode) read(rel string) float64 {
	total := 0.0
	if n.Relation == rel {
		total = (n.Rows + n.Filtered + n.Rechecked) * n.Loops
	}
	for _, c := range n.Plans {
		total += c.read(rel)
	}
	return total
}

// rowsRead runs sql under EXPLAIN ANALYZE in a transaction it rolls back, and answers how many batch_rows rows it read.
func rowsRead(t *testing.T, st *store.PG, sql string, args []any) float64 {
	t.Helper()
	ctx := context.Background()
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var out []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args...).Scan(&out); err != nil {
		t.Fatal(err)
	}
	var plans []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal(out, &plans); err != nil || len(plans) != 1 {
		t.Fatalf("plan %s: %v", out, err)
	}
	return plans[0].Plan.read("batch_rows")
}

// The stale-row pass reads only the rows of the job's live sync and flex chunks: a big job's batch-lane rows,
// running for a whole vendor window, are never read, though the pass runs for every job each round.
func TestRequeueStaleRowsReadsOnlyLiveChunks(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 2, now)
	live := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0, 1})
	setChunkState(t, st, live.ID, core.ChunkRunning)
	sqlT(t, st, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1`, job.ID)
	// 20,000 batch-lane rows running in 40 vendor batches, all older than the bound.
	sqlT(t, st, `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state, rows, vendor_batch_id)
		SELECT gen_random_uuid(), $1, 'p1', 'batch', 'small-1', 'fake-a', 'small-1', 'running', 500, 'batch_' || g
		FROM generate_series(1, 40) g`, job.ID)
	sqlT(t, st, `INSERT INTO batch_rows (job_id, seq, id, custom_id, state, lane, chunk_id, updated_at)
		SELECT $1, 100 + g, gen_random_uuid(), 'b' || g, 'running', 'batch', c.id, now() - interval '1 hour'
		FROM generate_series(0, 19999) g
		JOIN (SELECT id, row_number() OVER (ORDER BY id) - 1 AS n FROM batch_chunks WHERE job_id = $1 AND lane = 'batch') c
			ON c.n = g % 40`, job.ID)
	sqlT(t, st, `ANALYZE batch_rows`)
	sqlT(t, st, `ANALYZE batch_chunks`)

	sql, args := store.RequeueStaleRowsQuery("p1", job.ID, now.Add(-15*time.Minute))
	if read := rowsRead(t, st, sql, args); read > 100 {
		t.Fatalf("the pass read %.0f rows of batch_rows, want only the live chunk's", read)
	}
	if requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute)); err != nil || requeued != 2 || answered != 0 {
		t.Fatalf("requeued %d, answered %d, %v; want 2, 0", requeued, answered, err)
	}
	if state, _, _, _, _ := rowAt(t, st, job.ID, 100); state != string(core.RowRunning) {
		t.Fatalf("a batch-lane row is %s", state)
	}
}

// A row whose call the executor starts (ExecRowRunning) is stamped, so it is not stale however long it waited in
// its chunk before; the chunk's other row, never started, still is.
func TestRequeueStaleRowsSkipsAStartedCall(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 2, now)
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneFlex), []int64{0, 1})
	setChunkState(t, st, c.ID, core.ChunkRunning)
	sqlT(t, st, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1`, job.ID)
	if ok, err := st.ExecRowRunning(ctx, job.ID, 0, c.ID); err != nil || !ok {
		t.Fatalf("row 0 in its chunk: %v, %v", ok, err)
	}
	if requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute)); err != nil || requeued != 1 || answered != 0 {
		t.Fatalf("requeued %d, answered %d, %v; want 1, 0", requeued, answered, err)
	}
	if state, _, _, _, _ := rowAt(t, st, job.ID, 0); state != string(core.RowRunning) {
		t.Fatalf("the started row is %s, want running", state)
	}
	if state, _, _, _, _ := rowAt(t, st, job.ID, 1); state != string(core.RowQueued) {
		t.Fatalf("the row never started is %s, want queued", state)
	}
}

// A stale row whose attempts reach core.BatchMaxAttempts fails with kind timeout instead of going back to the
// queue, where the planner would never take it and its job would never end.
func TestRequeueStaleRowsFailsAtTheCap(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 2, now)
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0, 1})
	setChunkState(t, st, c.ID, core.ChunkRunning)
	sqlT(t, st, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1`, job.ID)
	sqlT(t, st, `UPDATE batch_rows SET attempts = $2 WHERE job_id = $1 AND seq = 1`, job.ID, core.BatchMaxAttempts-1)
	var rowID string
	if err := st.Pool().QueryRow(ctx, `SELECT id::text FROM batch_rows WHERE job_id = $1 AND seq = 0`, job.ID).Scan(&rowID); err != nil {
		t.Fatal(err)
	}
	var calls []core.CallRow
	for attempt := 1; attempt <= core.BatchMaxAttempts; attempt++ {
		r := callRow(rowID, attempt, "support.reply", now.Add(-time.Duration(30-attempt)*time.Minute))
		r.Project, r.Status, r.ErrorKind = "p1", "error", core.ErrServer
		calls = append(calls, r)
	}
	if _, err := st.InsertCalls(ctx, calls); err != nil {
		t.Fatal(err)
	}
	before := getJobT(t, st, job.ID).Counts

	requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute))
	if err != nil || requeued != 1 || answered != 0 {
		t.Fatalf("requeued %d, answered %d, %v; want 1, 0", requeued, answered, err)
	}
	if state, chunk, attempts, kind, msg := rowAt(t, st, job.ID, 0); state != string(core.RowFailed) || chunk != c.ID ||
		attempts != core.BatchMaxAttempts || kind != string(core.ErrTimeout) || msg == "" {
		t.Fatalf("the row out of attempts: %s in %q, %d attempts, %s %q", state, chunk, attempts, kind, msg)
	}
	if state, chunk, attempts, _, _ := rowAt(t, st, job.ID, 1); state != string(core.RowQueued) || chunk != "" || attempts != core.BatchMaxAttempts-1 {
		t.Fatalf("the row with an attempt left: %s in %q, %d attempts", state, chunk, attempts)
	}
	after := getJobT(t, st, job.ID).Counts
	if after.Running != before.Running-2 || after.Queued != before.Queued+1 || after.Failed != before.Failed+1 {
		t.Fatalf("counts %+v, before %+v", after, before)
	}
	if got := chunkT(t, st, job.ID, c.ID); got.State != core.ChunkEnded {
		t.Fatalf("the emptied chunk %+v", got)
	}
}

// A limited refusal in a stale row's attempt log is not one of its core.BatchMaxAttempts, as the planner counts:
// bobr's own limiter refused it with nothing sent. A row with 4 attempts, one of them such a refusal, goes back to
// the queue; a vendor's 429 is an attempt.
func TestRequeueStaleRowsSkipsLimitedRefusals(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 2, now)
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0, 1})
	setChunkState(t, st, c.ID, core.ChunkRunning)
	sqlT(t, st, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE job_id = $1`, job.ID)
	log := func(third core.BatchAttempt) string {
		var out []core.BatchAttempt
		for n := 1; n <= core.BatchMaxAttempts; n++ {
			a := core.BatchAttempt{Attempt: n, Lane: core.LaneSync, Vendor: "fake-a", VendorModel: "small-1", Status: "error",
				ErrorKind: core.ErrServer, HTTPStatus: 500}
			if n == 3 {
				a = third
			}
			out = append(out, a)
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	refusal := core.BatchAttempt{Attempt: 3, Lane: core.LaneSync, Status: "error", ErrorKind: core.ErrLimited}
	vendor429 := core.BatchAttempt{Attempt: 3, Lane: core.LaneSync, Vendor: "fake-a", VendorModel: "small-1", Status: "error",
		ErrorKind: core.ErrRateLimit, HTTPStatus: 429}
	for seq, l := range []string{log(refusal), log(vendor429)} {
		sqlT(t, st, `UPDATE batch_rows SET attempts = $3, attempt_log = $4::jsonb WHERE job_id = $1 AND seq = $2`,
			job.ID, seq, core.BatchMaxAttempts, l)
	}

	if requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute)); err != nil || requeued != 1 || answered != 0 {
		t.Fatalf("requeued %d, answered %d, %v; want 1, 0", requeued, answered, err)
	}
	if state, chunk, attempts, _, _ := rowAt(t, st, job.ID, 0); state != string(core.RowQueued) || chunk != "" || attempts != core.BatchMaxAttempts {
		t.Fatalf("the row with a limited refusal: %s in %q, %d attempts; want queued", state, chunk, attempts)
	}
	if state, _, _, kind, _ := rowAt(t, st, job.ID, 1); state != string(core.RowFailed) || kind != string(core.ErrTimeout) {
		t.Fatalf("the row with 4 vendor attempts: %s %s; want failed timeout", state, kind)
	}
}

// A sync or flex chunk a dead process left running after its rows were done ends once it was sent before the
// bound, so it never holds a cancel; a newer one, one with a row still running and a vendor batch stay running.
func TestRequeueStaleRowsEndsOrphanedChunks(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 4, now)
	orphan := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0})
	fresh := mustChunk(t, st, newChunk(job, "fake-a", core.LaneFlex), []int64{1})
	vendor := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{2})
	busy := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{3})
	for _, c := range []struct {
		id   string
		mins int
	}{{orphan.ID, 20}, {fresh.ID, 1}, {vendor.ID, 20}, {busy.ID, 20}} {
		sqlT(t, st, `UPDATE batch_chunks SET state = 'running', submitted_at = now() - make_interval(mins => $2) WHERE id = $1`, c.id, c.mins)
	}
	sqlT(t, st, `UPDATE batch_rows SET state = 'succeeded' WHERE job_id = $1 AND seq IN (0, 1, 2)`, job.ID)

	if requeued, answered, err := st.RequeueStaleRows(ctx, "p1", job.ID, now.Add(-15*time.Minute)); err != nil || requeued != 0 || answered != 0 {
		t.Fatalf("requeued %d, answered %d, %v; want 0, 0", requeued, answered, err)
	}
	for _, want := range []struct {
		name  string
		id    string
		state core.ChunkState
	}{{"orphan", orphan.ID, core.ChunkEnded}, {"fresh", fresh.ID, core.ChunkRunning}, {"vendor", vendor.ID, core.ChunkRunning},
		{"busy", busy.ID, core.ChunkRunning}} {
		if c := chunkT(t, st, job.ID, want.id); c.State != want.state || (want.state == core.ChunkEnded) != (c.EndedAt != nil) {
			t.Errorf("the %s chunk %+v, want %s", want.name, c, want.state)
		}
	}
}

// A repoll moves an abandoned vendor batch to canceling, due for a poll now, and makes its running job due now; a
// dry run changes nothing; another state, a chunk with no vendor batch and another project's chunk are refused.
func TestRepollChunk(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	job := runningJob(t, st, 5, now.Add(time.Hour))
	a := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0})
	b := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{1})
	running := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{2})
	noBatch := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{3})
	canceling := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{4})
	for _, c := range []*core.BatchChunk{a, b} {
		sqlT(t, st, `UPDATE batch_chunks SET state = 'abandoned', vendor_batch_id = 'batch_' || id::text, ended_at = now(),
			next_poll_at = now() + interval '1 day', poll_lease_until = now() + interval '5 minutes' WHERE id = $1`, c.ID)
	}
	sqlT(t, st, `UPDATE batch_chunks SET state = 'running', vendor_batch_id = 'batch_r' WHERE id = $1`, running.ID)
	setChunkState(t, st, noBatch.ID, core.ChunkAbandoned)
	sqlT(t, st, `UPDATE batch_chunks SET state = 'canceling', vendor_batch_id = 'batch_c', cancel_requested_at = now(),
		next_poll_at = now() + interval '15 minutes', poll_lease_until = now() + interval '5 minutes' WHERE id = $1`, canceling.ID)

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

	// A canceling vendor batch, waiting out its 15 minutes between polls, is due now too.
	if got, err := st.RepollChunk(ctx, "p1", canceling.ID, now, false); err != nil || got.State != core.ChunkCanceling ||
		got.NextPollAt == nil || !got.NextPollAt.Equal(now) || got.PollLeaseUntil != nil {
		t.Fatalf("repolled canceling chunk %+v, %v", got, err)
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
