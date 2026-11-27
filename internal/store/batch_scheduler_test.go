// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// runningJob is a running job of project p1 with n rows (custom ids r0, r1, ...), due at due.
func runningJob(t *testing.T, st *store.PG, n int, due time.Time) *core.BatchJob {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("r%d", i)
	}
	job := createJob(t, st, newJob("app", "support.reply"), "", rowsOf(ids...))
	if _, err := st.Pool().Exec(context.Background(), `UPDATE batch_jobs SET state = 'running', open = false, next_tick_at = $2 WHERE id = $1`,
		job.ID, due); err != nil {
		t.Fatal(err)
	}
	return job
}

func getJobT(t *testing.T, st *store.PG, jobID string) *core.BatchJob {
	t.Helper()
	j, err := st.GetBatchJob(context.Background(), "p1", jobID)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// leaseOf is the job's lease node and until.
func leaseOf(t *testing.T, st *store.PG, jobID string) (string, *time.Time) {
	t.Helper()
	var node string
	var until *time.Time
	if err := st.Pool().QueryRow(context.Background(), `SELECT lease_node, lease_until FROM batch_jobs WHERE id = $1`, jobID).Scan(&node, &until); err != nil {
		t.Fatal(err)
	}
	return node, until
}

// rowState reads one row's state, lane, chunk id and whether its request is set.
func rowState(t *testing.T, st *store.PG, jobID string, seq int64) (state, lane, chunk string, hasRequest, sensitive bool) {
	t.Helper()
	if err := st.Pool().QueryRow(context.Background(), `SELECT state, lane, coalesce(chunk_id::text, ''), request IS NOT NULL, sensitive
		FROM batch_rows WHERE job_id = $1 AND seq = $2`, jobID, seq).Scan(&state, &lane, &chunk, &hasRequest, &sensitive); err != nil {
		t.Fatal(err)
	}
	return
}

func seqRange(from, to int64) []int64 {
	var out []int64
	for s := from; s <= to; s++ {
		out = append(out, s)
	}
	return out
}

// newChunk is a chunk of job on vendor@lane.
func newChunk(job *core.BatchJob, vendor, lane string) core.BatchChunk {
	return core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: job.Project, Lane: lane, Model: "small-1", Vendor: vendor,
		VendorModel: "small-1", EstUSD: 0.25}
}

func mustChunk(t *testing.T, st *store.PG, c core.BatchChunk, seqs []int64) *core.BatchChunk {
	t.Helper()
	out, err := st.CreateChunk(context.Background(), c, seqs)
	if err != nil || out == nil {
		t.Fatalf("CreateChunk: %v, %v", out, err)
	}
	return out
}

func setChunkState(t *testing.T, st *store.PG, chunkID string, state core.ChunkState) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `UPDATE batch_chunks SET state = $2 WHERE id = $1`, chunkID, string(state)); err != nil {
		t.Fatal(err)
	}
}

// Two nodes taking due jobs at once each get a job at most once, and together every due job: two processes
// never run one job. A security and money rule.
func TestTakeDueJobsSkipLocked(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	for round := 0; round < 5; round++ {
		var want []string
		for i := 0; i < 3; i++ {
			want = append(want, runningJob(t, st, 1, now.Add(-time.Minute)).ID)
		}
		var mu sync.Mutex
		var got []string
		var wg sync.WaitGroup
		for _, node := range []string{"n1", "n2"} {
			wg.Go(func() {
				jobs, err := st.TakeDueJobs(ctx, node, now, time.Minute, 3)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for _, lj := range jobs {
					got = append(got, lj.Job.ID)
					if n, _ := leaseOf(t, st, lj.Job.ID); n != node {
						t.Errorf("job %s taken by %s is leased to %s", lj.Job.ID, node, n)
					}
				}
			})
		}
		wg.Wait()
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("round %d: taken %v, want each of %v once", round, got, want)
		}
		// Done with these: they are not due any more.
		if _, err := st.Pool().Exec(ctx, `UPDATE batch_jobs SET state = 'completed' WHERE id = ANY($1)`, want); err != nil {
			t.Fatal(err)
		}
	}
}

// A lease holds a job for its node until it lapses; another node then takes it over, and the node's own lease
// is taken again with From "". A draft, a completed job and a job not due yet are never taken.
func TestTakeDueJobsLease(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 1, now.Add(-time.Second))

	// Jobs never taken.
	draft := createJob(t, st, newJob("app", "support.reply"), "", rowsOf("a"))
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_jobs SET next_tick_at = $2 WHERE id = $1`, draft.ID, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	done := runningJob(t, st, 1, now.Add(-time.Minute))
	setJobState(t, st, done.ID, core.JobCompleted, false)
	later := runningJob(t, st, 1, now.Add(time.Hour))
	canceling := runningJob(t, st, 1, now.Add(-time.Minute))
	setJobState(t, st, canceling.ID, core.JobCanceling, false)

	jobs, err := st.TakeDueJobs(ctx, "n1", now, 60*time.Second, 50)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, lj := range jobs {
		ids = append(ids, lj.Job.ID)
		if lj.From != "" {
			t.Errorf("job %s: From %q, want none", lj.Job.ID, lj.From)
		}
	}
	slices.Sort(ids)
	want := []string{job.ID, canceling.ID}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("n1 took %v, want %v (not the draft %s, the completed %s or the later %s)", ids, want, draft.ID, done.ID, later.ID)
	}
	if node, until := leaseOf(t, st, job.ID); node != "n1" || until == nil || !until.Equal(now.Add(60*time.Second).Truncate(time.Microsecond)) {
		t.Fatalf("lease: %s until %v", node, until)
	}

	// n2 cannot take it while n1's lease holds.
	if jobs, err := st.TakeDueJobs(ctx, "n2", now.Add(59*time.Second), time.Minute, 50); err != nil || len(jobs) != 0 {
		t.Fatalf("n2 inside n1's lease: %v, %v", jobs, err)
	}
	// n1 takes its own again, with From "".
	jobs, err = st.TakeDueJobs(ctx, "n1", now.Add(time.Second), time.Minute, 50)
	if err != nil || len(jobs) != 2 || jobs[0].From != "" || jobs[1].From != "" {
		t.Fatalf("n1 again: %+v, %v", jobs, err)
	}
	// After the lease lapses n2 takes it over, From n1.
	jobs, err = st.TakeDueJobs(ctx, "n2", now.Add(2*time.Minute), time.Minute, 50)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("n2 after the lease: %+v, %v", jobs, err)
	}
	for _, lj := range jobs {
		if lj.From != "n1" || lj.Job.State != core.JobRunning && lj.Job.State != core.JobCanceling {
			t.Errorf("taken over: %+v", lj)
		}
	}
}

// A node renews its own lease; once another node took the job, its renew answers false and changes nothing.
func TestRenewJobLease(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now().UTC()
	job := runningJob(t, st, 1, now.Add(-time.Second))
	if _, err := st.TakeDueJobs(ctx, "n1", now, time.Minute, 10); err != nil {
		t.Fatal(err)
	}
	next := now.Add(10 * time.Second)
	ok, err := st.RenewJobLease(ctx, job.ID, "n1", now.Add(30*time.Second), time.Minute, next)
	if err != nil || !ok {
		t.Fatalf("renew own: %v, %v", ok, err)
	}
	if _, until := leaseOf(t, st, job.ID); until == nil || !until.Equal(now.Add(90*time.Second).Truncate(time.Microsecond)) {
		t.Fatalf("lease until %v", until)
	}

	if jobs, err := st.TakeDueJobs(ctx, "n2", now.Add(5*time.Minute), time.Minute, 10); err != nil || len(jobs) != 1 || jobs[0].From != "n1" {
		t.Fatalf("n2 take: %+v, %v", jobs, err)
	}
	_, before := leaseOf(t, st, job.ID)
	ok, err = st.RenewJobLease(ctx, job.ID, "n1", now.Add(5*time.Minute), time.Hour, now.Add(time.Hour))
	if err != nil || ok {
		t.Fatalf("renew after the take: %v, %v", ok, err)
	}
	if node, after := leaseOf(t, st, job.ID); node != "n2" || !after.Equal(*before) {
		t.Fatalf("a lost renew changed the lease: %s until %v (was %v)", node, after, before)
	}
}

// QueuedRows answers queued rows in seq order without their text; ChunkRows answers a chunk's rows with it.
func TestQueuedAndChunkRows(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 5, time.Now())
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{1, 3})
	queued, err := st.QueuedRows(ctx, job.ID, 2)
	if err != nil || len(queued) != 2 || queued[0].Seq != 0 || queued[1].Seq != 2 {
		t.Fatalf("QueuedRows: %+v, %v", queued, err)
	}
	for _, r := range queued {
		if r.Request != nil || r.Result != nil || r.State != core.RowQueued || r.ID == "" || r.Bytes != 10 || r.EstInputTokens != 2 {
			t.Errorf("queued row %+v", r)
		}
	}
	rows, err := st.ChunkRows(ctx, c.ID)
	if err != nil || len(rows) != 2 || rows[0].Seq != 1 || rows[1].Seq != 3 {
		t.Fatalf("ChunkRows: %+v, %v", rows, err)
	}
	for _, r := range rows {
		if r.Request == nil || r.ChunkID != c.ID || r.State != core.RowRunning || r.Lane != core.LaneBatch {
			t.Errorf("chunk row %+v", r)
		}
	}
}

// CreateChunk moves only the rows still queued, by compare-and-set, and keeps the job's counts; a chunk with no
// row to move is not made.
func TestCreateChunkMovesQueuedRows(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 11, time.Now())
	if n, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: 3, From: core.RowQueued, To: core.RowRunning}}); err != nil || n != 1 {
		t.Fatalf("move row 3: %d, %v", n, err)
	}
	c := newChunk(job, "fake-a", core.LaneBatch)
	out, err := st.CreateChunk(ctx, c, seqRange(0, 9))
	if err != nil || out == nil {
		t.Fatalf("CreateChunk: %v, %v", out, err)
	}
	if out.ID != c.ID || out.Rows != 9 || out.State != core.ChunkPlanned || out.Lane != core.LaneBatch || out.Vendor != "fake-a" ||
		out.EstUSD != 0.25 || out.JobID != job.ID || out.Project != "p1" || out.CreatedAt.IsZero() {
		t.Fatalf("chunk %+v", out)
	}
	for _, seq := range seqRange(0, 9) {
		state, lane, chunk, _, _ := rowState(t, st, job.ID, seq)
		if seq == 3 {
			if chunk != "" || state != string(core.RowRunning) {
				t.Errorf("row 3, running before, was moved into the chunk: %s %s", state, chunk)
			}
			continue
		}
		if state != string(core.RowRunning) || lane != core.LaneBatch || chunk != c.ID {
			t.Errorf("row %d: %s %s %s", seq, state, lane, chunk)
		}
	}
	if j := getJobT(t, st, job.ID); j.Counts.Queued != 1 || j.Counts.Running != 10 || j.Counts.Total != 11 {
		t.Fatalf("counts %+v", j.Counts)
	}

	again := newChunk(job, "fake-a", core.LaneBatch)
	if out, err := st.CreateChunk(ctx, again, seqRange(0, 9)); err != nil || out != nil {
		t.Fatalf("a second CreateChunk of the same rows: %+v, %v", out, err)
	}
	if chunks, err := st.ListChunks(ctx, job.ID); err != nil || len(chunks) != 1 {
		t.Fatalf("ListChunks: %d chunks, %v", len(chunks), err)
	}
}

// A chunk moves by compare-and-set; the vendor batch id is stored in the same write that marks it running.
func TestMoveChunkCompareAndSet(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 2, time.Now())
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0, 1})
	if _, err := st.MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkSubmitting, core.ChunkMove{}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkSubmitting, core.ChunkMove{}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("second planned -> submitting: %v, want ErrConflict", err)
	}
	if _, err := st.MoveChunk(ctx, core.NewID(), core.ChunkPlanned, core.ChunkSubmitting, core.ChunkMove{}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("an unknown chunk: %v, want ErrNotFound", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	id, poll, every, next := "batch_123", now.Add(30*time.Second), 30, now.Add(30*time.Second)
	out, err := st.MoveChunk(ctx, c.ID, core.ChunkSubmitting, core.ChunkRunning, core.ChunkMove{VendorBatchID: &id, VendorFiles: []string{"file-1"},
		SubmittedAt: &now, NextPollAt: &next, PollEveryS: &every})
	if err != nil {
		t.Fatal(err)
	}
	if out.State != core.ChunkRunning || out.VendorBatchID != id || !slices.Equal(out.VendorFiles, []string{"file-1"}) ||
		out.SubmittedAt == nil || !out.SubmittedAt.Equal(now) || out.NextPollAt == nil || !out.NextPollAt.Equal(poll) || out.PollEveryS != 30 {
		t.Fatalf("running chunk %+v", out)
	}
	msg, counts := "quota", core.RowCounts{Total: 2, Failed: 2}
	out, err = st.MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkFailed, core.ChunkMove{Error: &msg, EndedAt: &now, Counts: &counts})
	if err != nil || out.Error != "quota" || out.Counts != counts || out.EndedAt == nil || out.VendorBatchID != id {
		t.Fatalf("failed chunk %+v, %v", out, err)
	}
}

// A due running batch chunk is taken once under its poll lease; SetChunkPoll puts off its next take; sync
// chunks are never taken.
func TestTakePollableChunks(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 2, time.Now())
	now := time.Now().UTC()
	b := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0})
	s := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{1})
	for _, c := range []*core.BatchChunk{b, s} {
		if _, err := st.MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkRunning, core.ChunkMove{NextPollAt: &now}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.TakePollableChunks(ctx, job.ID, now, 5*time.Minute, 20)
	if err != nil || len(got) != 1 || got[0].ID != b.ID || got[0].PollLeaseUntil == nil {
		t.Fatalf("first take: %+v, %v", got, err)
	}
	if got, err := st.TakePollableChunks(ctx, job.ID, now.Add(4*time.Minute), 5*time.Minute, 20); err != nil || len(got) != 0 {
		t.Fatalf("a take inside the poll lease: %+v, %v", got, err)
	}
	if err := st.SetChunkPoll(ctx, b.ID, now.Add(time.Minute), 60); err != nil {
		t.Fatal(err)
	}
	if got, err := st.TakePollableChunks(ctx, job.ID, now.Add(59*time.Second), 5*time.Minute, 20); err != nil || len(got) != 0 {
		t.Fatalf("a take before next_poll_at: %+v, %v", got, err)
	}
	got, err = st.TakePollableChunks(ctx, job.ID, now.Add(61*time.Second), 5*time.Minute, 20)
	if err != nil || len(got) != 1 || got[0].PollEveryS != 60 {
		t.Fatalf("a take after next_poll_at: %+v, %v", got, err)
	}
}

// MoveRows moves each row by compare-and-set and keeps the job's counts and totals; the same moves again move
// nothing. A money rule.
func TestMoveRowsCountsAndTotals(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0, 1, 2})
	attempt := &core.BatchAttempt{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostUSD: 0.5}
	moves := []core.RowMove{
		{Seq: 0, From: core.RowRunning, To: core.RowSucceeded, Attempt: attempt, SyncEquivUSD: 1, Result: []byte("sealed answer")},
		{Seq: 1, From: core.RowRunning, To: core.RowQueued, Exclude: "fake-a@batch"},
		{Seq: 2, From: core.RowRunning, To: core.RowFailed, ErrorKind: core.ErrExpired, ErrorMessage: "the vendor batch expired"},
	}
	n, err := st.MoveRows(ctx, job.ID, moves)
	if err != nil || n != 3 {
		t.Fatalf("MoveRows: %d, %v", n, err)
	}
	j := getJobT(t, st, job.ID)
	if j.Counts != (core.RowCounts{Total: 3, Queued: 1, Succeeded: 1, Failed: 1}) {
		t.Fatalf("counts %+v", j.Counts)
	}
	if j.CostUSD != 0.5 || j.SyncEquivalentUSD != 1 || j.ByLane[core.LaneBatch] != (core.LaneTotals{Rows: 1, Attempts: 1, CostUSD: 0.5, SyncEquivalentUSD: 1, SavingsUSD: 0.5}) {
		t.Fatalf("totals: cost %v, sync %v, by lane %+v", j.CostUSD, j.SyncEquivalentUSD, j.ByLane)
	}
	rows, err := st.ChunkRows(ctx, c.ID)
	if err != nil || len(rows) != 3 {
		t.Fatalf("ChunkRows: %d, %v", len(rows), err)
	}
	if r := rows[0]; r.Attempts != 1 || len(r.AttemptLog) != 1 || !reflect.DeepEqual(r.AttemptLog[0], *attempt) || string(r.Result) != "sealed answer" || r.CostUSD != 0.5 {
		t.Fatalf("succeeded row %+v", r)
	}
	if r := rows[1]; !slices.Equal(r.Excluded, []string{"fake-a@batch"}) || r.State != core.RowQueued || r.Attempts != 0 {
		t.Fatalf("requeued row %+v", r)
	}
	if r := rows[2]; r.ErrorKind != core.ErrExpired || r.ErrorMessage != "the vendor batch expired" || r.State != core.RowFailed {
		t.Fatalf("failed row %+v", r)
	}

	if n, err := st.MoveRows(ctx, job.ID, moves); err != nil || n != 0 {
		t.Fatalf("the same moves again: %d, %v", n, err)
	}
	if again := getJobT(t, st, job.ID); again.Counts != j.Counts || again.CostUSD != j.CostUSD || again.ByLane[core.LaneBatch] != j.ByLane[core.LaneBatch] {
		t.Fatalf("a second identical MoveRows changed the job: %+v", again)
	}
	// The excluded target is appended once.
	if _, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: 1, From: core.RowQueued, To: core.RowQueued, Exclude: "fake-a@batch"}}); err != nil {
		t.Fatal(err)
	}
	rows, _ = st.ChunkRows(ctx, c.ID)
	if !slices.Equal(rows[1].Excluded, []string{"fake-a@batch"}) {
		t.Fatalf("excluded twice: %v", rows[1].Excluded)
	}
}

// DropText deletes a row's request and lowers the job's bytes by the row's bytes, once; Sensitive marks the row
// and keeps its request.
func TestMoveRowsDropText(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	if job.Bytes != 30 {
		t.Fatalf("bytes %d", job.Bytes)
	}
	n, err := st.MoveRows(ctx, job.ID, []core.RowMove{
		{Seq: 0, From: core.RowQueued, To: core.RowFailed, ErrorKind: core.ErrBadRequest, ErrorMessage: "batch_refused", DropText: true},
		{Seq: 1, From: core.RowQueued, To: core.RowQueued, Sensitive: true},
	})
	if err != nil || n != 2 {
		t.Fatalf("MoveRows: %d, %v", n, err)
	}
	if _, _, _, has, _ := rowState(t, st, job.ID, 0); has {
		t.Error("row 0 still holds its request")
	}
	if state, _, _, has, sensitive := rowState(t, st, job.ID, 1); !has || !sensitive || state != string(core.RowQueued) {
		t.Errorf("row 1: state %s, request %v, sensitive %v", state, has, sensitive)
	}
	if _, _, _, _, sensitive := rowState(t, st, job.ID, 2); sensitive {
		t.Error("row 2 was marked sensitive")
	}
	j := getJobT(t, st, job.ID)
	if j.Bytes != 20 || j.Counts.Queued != 2 || j.Counts.Failed != 1 {
		t.Fatalf("job: bytes %d, counts %+v", j.Bytes, j.Counts)
	}
	// A row whose text is gone lowers the bytes no further.
	if _, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: 0, From: core.RowFailed, To: core.RowFailed, DropText: true}}); err != nil {
		t.Fatal(err)
	}
	if j := getJobT(t, st, job.ID); j.Bytes != 20 {
		t.Fatalf("bytes after a second drop: %d", j.Bytes)
	}
}

// A move with FromChunk applies only while the row is in that chunk: a row failed over from c1 and now running in
// c2 is not moved by a late move from c1, and is by one from c2.
func TestMoveRowsFromChunk(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 2, time.Now())
	c1 := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0, 1})
	if n, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: 0, From: core.RowRunning, To: core.RowQueued, Exclude: "fake-a@batch"}}); err != nil || n != 1 {
		t.Fatalf("fail over: %d, %v", n, err)
	}
	c2 := mustChunk(t, st, newChunk(job, "fake-b", core.LaneBatch), []int64{0})

	n, err := st.MoveRows(ctx, job.ID, []core.RowMove{
		{Seq: 0, From: core.RowRunning, To: core.RowQueued, FromChunk: c1.ID},
		{Seq: 1, From: core.RowRunning, To: core.RowQueued, FromChunk: c1.ID},
	})
	if err != nil || n != 1 {
		t.Fatalf("moves from c1: %d, %v", n, err)
	}
	if state, _, chunk, _, _ := rowState(t, st, job.ID, 0); state != string(core.RowRunning) || chunk != c2.ID {
		t.Fatalf("row 0 %s in %s, want running in c2", state, chunk)
	}
	if state, _, _, _, _ := rowState(t, st, job.ID, 1); state != string(core.RowQueued) {
		t.Fatalf("row 1 %s, want queued", state)
	}
	moved, err := st.AppendAttempts(ctx, job.ID, []core.RowMove{{Seq: 0, From: core.RowRunning, To: core.RowQueued, FromChunk: c2.ID}})
	if err != nil || !slices.Equal(moved, []int64{0}) {
		t.Fatalf("a move from c2: %v, %v", moved, err)
	}
}

// AddJobTotals adds money to the job's totals and to its lane, with no row move.
func TestAddJobTotals(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 1, time.Now())
	for range 2 {
		if err := st.AddJobTotals(ctx, job.ID, core.LaneSync, core.LaneTotals{Attempts: 1, CostUSD: 0.25, SupersededUSD: 0.25}); err != nil {
			t.Fatal(err)
		}
	}
	j := getJobT(t, st, job.ID)
	// Superseded money adds no sync equivalent: it lowers the savings.
	if j.CostUSD != 0.5 || j.SupersededUSD != 0.5 || j.SavingsUSD != -0.5 ||
		j.ByLane[core.LaneSync] != (core.LaneTotals{Attempts: 2, CostUSD: 0.5, SupersededUSD: 0.5, SavingsUSD: -0.5}) {
		t.Fatalf("totals: %+v", j)
	}
	var raw []byte
	if err := st.Pool().QueryRow(ctx, `SELECT totals FROM batch_jobs WHERE id = $1`, job.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var totals core.BatchTotals
	if err := json.Unmarshal(raw, &totals); err != nil || len(totals.ByLane) != 1 {
		t.Fatalf("totals %s: %v", raw, err)
	}
}

// An attempt on an entry with no price marks its lane unpriced_lane, through a row move or AddJobTotals; the flag
// is set, not added, and stays set. Other lanes are not marked. A money rule.
func TestJobTotalsUnpricedLane(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 2, time.Now())
	mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0, 1})
	attempt := &core.BatchAttempt{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostUSD: 0.5}
	for seq := range int64(2) {
		if _, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: seq, From: core.RowRunning, To: core.RowSucceeded, Attempt: attempt,
			SyncEquivUSD: 0.5, UnpricedLane: true, Result: []byte("sealed answer")}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddJobTotals(ctx, job.ID, core.LaneFlex, core.LaneTotals{Attempts: 1, CostUSD: 0.25, SyncEquivalentUSD: 0.25, UnpricedLane: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddJobTotals(ctx, job.ID, core.LaneSync, core.LaneTotals{Attempts: 1, CostUSD: 0.25, SyncEquivalentUSD: 0.25}); err != nil {
		t.Fatal(err)
	}
	j := getJobT(t, st, job.ID)
	want := map[string]core.LaneTotals{
		core.LaneBatch: {Rows: 2, Attempts: 2, CostUSD: 1, SyncEquivalentUSD: 1, UnpricedLane: true},
		core.LaneFlex:  {Attempts: 1, CostUSD: 0.25, SyncEquivalentUSD: 0.25, UnpricedLane: true},
		core.LaneSync:  {Attempts: 1, CostUSD: 0.25, SyncEquivalentUSD: 0.25},
	}
	if !maps.Equal(j.ByLane, want) || j.CostUSD != 1.5 || j.SyncEquivalentUSD != 1.5 || j.SavingsUSD != 0 {
		t.Fatalf("job %+v", j)
	}
}

// ActiveChunks counts the project's vendor batches in flight by vendor: planned, submitting, running and
// canceling. A planned chunk goes out in the round that made it, so it holds a slot: another job's plan must not
// hand that slot out again.
func TestActiveChunks(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 6, time.Now())
	for i, state := range []core.ChunkState{core.ChunkSubmitting, core.ChunkRunning, core.ChunkCanceling, core.ChunkEnded} {
		c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{int64(i)})
		setChunkState(t, st, c.ID, state)
	}
	syncChunk := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{4})
	setChunkState(t, st, syncChunk.ID, core.ChunkRunning)
	mustChunk(t, st, newChunk(job, "fake-b", core.LaneBatch), []int64{5}) // planned: in flight
	got, err := st.ActiveChunks(ctx, "p1")
	if err != nil || len(got) != 2 || got["fake-a"] != 3 || got["fake-b"] != 1 {
		t.Fatalf("ActiveChunks: %v, %v", got, err)
	}
	if got, err := st.ActiveChunks(ctx, "p2"); err != nil || len(got) != 0 {
		t.Fatalf("another project: %v, %v", got, err)
	}
}
