// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// lateChunk is a batch chunk of job with one row, sent as a vendor batch at submitted, then set by set (SQL on
// batch_chunks, $1 the chunk id).
func lateChunk(t *testing.T, st *store.PG, job *core.BatchJob, seq int64, submitted time.Time, set string, args ...any) string {
	t.Helper()
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{seq})
	id := "vb_" + c.ID
	if _, err := st.MoveChunk(context.Background(), c.ID, core.ChunkPlanned, core.ChunkRunning,
		core.ChunkMove{VendorBatchID: &id, SubmittedAt: &submitted, NextPollAt: &submitted}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(context.Background(), `UPDATE batch_chunks SET `+set+` WHERE id = $1`, append([]any{c.ID}, args...)...); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

// LateChunks takes the abandoned and cancelled-ahead vendor batches that are due, under a poll lease: two callers
// at once never get the same chunk, and a chunk under a lease, not due, ended, cancelled by the job's cancel or
// sent before oldest is not taken.
func TestLateChunksLease(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 13, time.Now())
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	var want []string
	for i := range 6 {
		set := `state = 'abandoned'`
		if i%2 == 1 {
			set = `state = 'canceling', error = 'cancel_ahead'`
		}
		want = append(want, lateChunk(t, st, job, int64(i), past, set))
	}
	want = append(want, lateChunk(t, st, job, 6, past, `state = 'canceling', error = 'budget'`))
	later := now.Add(10 * time.Minute)
	for i, c := range []struct {
		set string
		arg any
	}{
		{`state = 'running', error = $2`, ""},                                    // still running: the scheduler's poll reads it
		{`state = 'canceling', error = $2`, ""},                                  // the job's cancel: cancel.go reads it
		{`state = 'abandoned', poll_lease_until = $2`, later},                    // under a poll lease
		{`state = 'abandoned', next_poll_at = $2`, later},                        // not due
		{`state = 'abandoned', ended_at = $2`, past},                             // ended
		{`state = 'abandoned', submitted_at = $2`, now.Add(-8 * 24 * time.Hour)}, // sent before oldest
	} {
		lateChunk(t, st, job, int64(7+i), past, c.set, c.arg)
	}
	slices.Sort(want)

	var mu sync.Mutex
	var got []string
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			cs, err := st.LateChunks(ctx, now, now.Add(-174*time.Hour), 20)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, c := range cs {
				if c.PollLeaseUntil == nil || !c.PollLeaseUntil.After(now) {
					t.Errorf("chunk %s taken without a lease: %+v", c.ID, c)
				}
				got = append(got, c.ID)
			}
		})
	}
	wg.Wait()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("taken %v, want each of %v once", got, want)
	}
	if cs, err := st.LateChunks(ctx, now.Add(4*time.Minute), now.Add(-174*time.Hour), 20); err != nil || len(cs) != 0 {
		t.Fatalf("a take inside the poll lease: %+v, %v", cs, err)
	}
	if err := st.SetChunkPoll(ctx, want[0], now.Add(time.Minute), 60); err != nil {
		t.Fatal(err)
	}
	cs, err := st.LateChunks(ctx, now.Add(61*time.Second), now.Add(-174*time.Hour), 20)
	if err != nil || len(cs) != 1 || cs[0].ID != want[0] || cs[0].PollEveryS != 60 {
		t.Fatalf("a take after the next poll: %+v, %v", cs, err)
	}
}

// LateHoldChunk marks a running chunk held once: a second call, or a chunk not running, answers false.
func TestLateHoldChunk(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 2, time.Now())
	running := lateChunk(t, st, job, 0, time.Now(), `state = 'running'`)
	canceling := lateChunk(t, st, job, 1, time.Now(), `state = 'canceling'`)
	for i, want := range []bool{true, false} {
		if held, err := st.LateHoldChunk(ctx, running); err != nil || held != want {
			t.Fatalf("hold %d: %v, %v", i, held, err)
		}
	}
	if held, err := st.LateHoldChunk(ctx, canceling); err != nil || held {
		t.Fatalf("a canceling chunk held: %v, %v", held, err)
	}
	cs, err := st.ListChunks(ctx, job.ID, core.ChunkRunning)
	if err != nil || len(cs) != 1 || cs[0].Error != core.ChunkHeld {
		t.Fatalf("chunks %+v, %v", cs, err)
	}
}

// Two late answers sum in the job's superseded_usd and cost_usd and in the batch lane's; each attempt is appended
// to its row without moving it or counting a placement, and a repeated add appends nothing. A money rule.
func TestLateAddSuperseded(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	late := func(seq int64, usd float64) core.LateAttempt {
		return core.LateAttempt{Seq: seq, Attempt: core.BatchAttempt{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a",
			VendorModel: "small-1", Status: "ok", CostUSD: usd}}
	}
	// Row 2 already holds attempt 1 as an error: the late answer of attempt 1 is still appended.
	failed := core.BatchAttempt{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a", Status: "error", ErrorKind: core.ErrCanceled}
	if n, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: 2, From: core.RowQueued, To: core.RowQueued, Attempt: &failed}}); err != nil || n != 1 {
		t.Fatalf("MoveRows: %d, %v", n, err)
	}
	seqs, usd, err := st.LateAddAttempts(ctx, job.ID, []core.LateAttempt{late(0, 0.25), late(2, 0.5), late(0, 9)})
	if err != nil || !slices.Equal(seqs, []int64{0, 2}) || usd != 0.75 {
		t.Fatalf("first add: %v, %v, %v", seqs, usd, err)
	}
	if seqs, usd, err := st.LateAddAttempts(ctx, job.ID, []core.LateAttempt{late(0, 0.25), late(2, 0.5)}); err != nil || len(seqs) != 0 || usd != 0 {
		t.Fatalf("a repeated add: %v, %v, %v", seqs, usd, err)
	}
	if _, _, err := st.LateAddAttempts(ctx, job.ID, []core.LateAttempt{late(1, 0.125)}); err != nil {
		t.Fatal(err)
	}
	j := getJobT(t, st, job.ID)
	if lane := j.ByLane[core.LaneBatch]; j.SupersededUSD != 0.875 || j.CostUSD != 0.875 ||
		lane.Rows != 0 || lane.Attempts != 4 || lane.CostUSD != 0.875 || lane.SupersededUSD != 0.875 || lane.SyncEquivalentUSD != 0 {
		t.Fatalf("totals %+v", j)
	}
	if j.Counts != (core.RowCounts{Total: 3, Queued: 3}) {
		t.Fatalf("counts %+v", j.Counts)
	}
	rows, err := st.LateRows(ctx, job.ID, []int64{2, 0, 9})
	if err != nil || len(rows) != 2 || rows[0].Seq != 0 || rows[1].Seq != 2 {
		t.Fatalf("LateRows: %+v, %v", rows, err)
	}
	for _, r := range rows {
		if r.State != core.RowQueued || r.Request != nil {
			t.Errorf("row %d: %+v", r.Seq, r)
		}
	}
	if r := rows[0]; r.Attempts != 0 || len(r.AttemptLog) != 1 || r.AttemptLog[0].Status != "ok" || r.CostUSD != 0.25 {
		t.Fatalf("row 0: %+v", r)
	}
	if r := rows[1]; r.Attempts != 1 || len(r.AttemptLog) != 2 || r.AttemptLog[1].Status != "ok" || r.CostUSD != 0.5 {
		t.Fatalf("row 2: %+v", r)
	}
}

// The job's own poll leaves a vendor batch cancelled ahead of the deadline, or held by the cost cap and then
// cancelling, to LateChunks: only escalation reads it, so its unanswered rows reach a fast lane and are never
// failed by the job's ingest. A running chunk the cost cap holds, and one the job's cancel cancels, are still
// the job's.
func TestTakePollableChunksLeavesLateChunks(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 4, time.Now())
	past := time.Now().UTC().Add(-time.Hour)
	ahead := lateChunk(t, st, job, 0, past, `state = 'canceling', error = 'cancel_ahead'`)
	held := lateChunk(t, st, job, 1, past, `state = 'canceling', error = 'budget'`)
	running := lateChunk(t, st, job, 2, past, `state = 'running', error = 'budget'`)
	canceled := lateChunk(t, st, job, 3, past, `state = 'canceling'`)
	now := time.Now().UTC()
	got, err := st.TakePollableChunks(ctx, job.ID, now, 5*time.Minute, 20)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	if want := []string{running, canceled}; !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("the job's poll took %v, want %v", ids, want)
	}
	late, err := st.LateChunks(ctx, now, now.Add(-174*time.Hour), 20)
	if err != nil {
		t.Fatal(err)
	}
	ids = ids[:0]
	for _, c := range late {
		ids = append(ids, c.ID)
	}
	if want := []string{ahead, held}; !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("LateChunks took %v, want %v", ids, want)
	}
}

// LateChunkRows answers the rows still running in a chunk, without their text.
func TestLateChunkRows(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	c := lateChunk(t, st, job, 0, time.Now(), `state = 'running'`)
	// Row 1 running in the chunk too; row 2 failed there.
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_rows SET chunk_id = $2, state = CASE seq WHEN 1 THEN 'running' ELSE 'failed' END
		WHERE job_id = $1 AND seq IN (1, 2)`, job.ID, c); err != nil {
		t.Fatal(err)
	}
	rows, err := st.LateChunkRows(ctx, job.ID, c)
	if err != nil || len(rows) != 2 || rows[0].Seq != 0 || rows[1].Seq != 1 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	for _, r := range rows {
		if r.State != core.RowRunning || r.ChunkID != c || r.Request != nil || r.Result != nil || r.ID == "" {
			t.Fatalf("row %+v", r)
		}
	}
	if rows, err := st.LateChunkRows(ctx, job.ID, core.NewID()); err != nil || len(rows) != 0 {
		t.Fatalf("another chunk's rows %+v, %v", rows, err)
	}
}
