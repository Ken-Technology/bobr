// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// AppendAttempts moves rows as MoveRows does and answers which moved; an attempt the row already holds is never
// appended again, so recording one attempt twice changes nothing the second time, whatever the move. A money
// rule: the job's totals count each attempt once.
func TestAppendAttempts(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	mustChunk(t, st, newChunk(job, "fake-a", core.LaneBatch), []int64{0, 1, 2})
	first := &core.BatchAttempt{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a", Status: "ok", CostUSD: 0.5}
	failed := &core.BatchAttempt{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a", Status: "error", ErrorKind: core.ErrServer}
	moves := []core.RowMove{
		{Seq: 0, From: core.RowRunning, To: core.RowSucceeded, Attempt: first, Result: []byte("sealed answer")},
		{Seq: 1, From: core.RowRunning, To: core.RowRunning, Attempt: failed},
		{Seq: 2, From: core.RowQueued, To: core.RowFailed}, // not queued: no move
	}
	moved, err := st.AppendAttempts(ctx, job.ID, moves)
	if err != nil || !slices.Equal(moved, []int64{0, 1}) {
		t.Fatalf("AppendAttempts: %v, %v", moved, err)
	}
	j := getJobT(t, st, job.ID)
	if j.Counts.Succeeded != 1 || j.Counts.Running != 2 || j.CostUSD != 0.5 || j.ByLane[core.LaneBatch].Attempts != 2 {
		t.Fatalf("job %+v", j)
	}

	again, err := st.AppendAttempts(ctx, job.ID, moves[:2])
	if err != nil || len(again) != 0 {
		t.Fatalf("the same attempts again: %v, %v", again, err)
	}
	if j2 := getJobT(t, st, job.ID); j2.Counts != j.Counts || j2.CostUSD != j.CostUSD || j2.ByLane[core.LaneBatch] != j.ByLane[core.LaneBatch] {
		t.Fatalf("a repeat changed the job: %+v", j2)
	}
	var attempts, logged int
	if err := st.Pool().QueryRow(ctx, `SELECT attempts, jsonb_array_length(attempt_log) FROM batch_rows WHERE job_id = $1 AND seq = 1`,
		job.ID).Scan(&attempts, &logged); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || logged != 1 {
		t.Fatalf("row 1 holds %d attempts, %d logged, want 1 and 1", attempts, logged)
	}

	// The next attempt of the row is appended; MoveRows itself keeps its own rule.
	next := *failed
	next.Attempt = 2
	if moved, err := st.AppendAttempts(ctx, job.ID, []core.RowMove{{Seq: 1, From: core.RowRunning, To: core.RowRunning, Attempt: &next}}); err != nil ||
		!slices.Equal(moved, []int64{1}) {
		t.Fatalf("attempt 2: %v, %v", moved, err)
	}
	if n, err := st.MoveRows(ctx, job.ID, []core.RowMove{{Seq: 1, From: core.RowRunning, To: core.RowRunning, Attempt: &next}}); err != nil || n != 1 {
		t.Fatalf("MoveRows appends without the check: %d, %v", n, err)
	}
	if moved, err := st.AppendAttempts(ctx, "not-a-job", moves); err == nil || moved != nil {
		t.Fatalf("a job id that is not a UUID: %v, %v", moved, err)
	}
}
