// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The executor's row read and row move: a row counts as running only in its own chunk of a running job; a move
// applies all of its parts in one write (two attempts appended, a target excluded, the state moved, the job's
// counts and totals with them) and only while the row is running in that chunk; an attempt the row holds is never
// appended twice.
func TestExecRowMoves(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 3, time.Now())
	c := mustChunk(t, st, newChunk(job, "fake-a", core.LaneSync), []int64{0, 1})
	other := mustChunk(t, st, newChunk(job, "fake-a", core.LaneFlex), []int64{2})

	if ok, err := st.ExecRowRunning(ctx, job.ID, 0, c.ID); err != nil || !ok {
		t.Fatalf("row 0 in its chunk: %v, %v", ok, err)
	}
	if ok, err := st.ExecRowRunning(ctx, job.ID, 2, c.ID); err != nil || ok {
		t.Fatalf("row 2 in another chunk: %v, %v", ok, err)
	}
	if ok, err := st.ExecRowRunning(ctx, job.ID, 0, "not-a-chunk"); err != nil || ok {
		t.Fatalf("a chunk id that is not a UUID: %v, %v", ok, err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_jobs SET state = 'canceling' WHERE id = $1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ExecRowRunning(ctx, job.ID, 0, c.ID); err != nil || ok {
		t.Fatalf("row 0 of a job being canceled: %v, %v", ok, err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE batch_jobs SET state = 'running' WHERE id = $1`, job.ID); err != nil {
		t.Fatal(err)
	}

	failed := core.BatchAttempt{Attempt: 1, Lane: core.LaneSync, Vendor: "fake-a", Status: "error", ErrorKind: core.ErrServer}
	ok := core.BatchAttempt{Attempt: 2, Lane: core.LaneSync, Vendor: "fake-b", Status: "ok", CostUSD: 0.25}
	lane := core.LaneSync
	moves := []core.RowMove{
		{From: core.RowRunning, To: core.RowRunning, Attempt: &failed},
		{From: core.RowRunning, To: core.RowRunning, Attempt: &ok, SyncEquivUSD: 0.25},
		{From: core.RowRunning, To: core.RowRunning, Exclude: "fake-a@sync"},
		{From: core.RowRunning, To: core.RowSucceeded, Result: []byte("sealed answer"), Lane: &lane},
	}
	if moved, err := st.ExecMoveRow(ctx, job.ID, other.ID, 0, moves); err != nil || moved {
		t.Fatalf("row 0 moved from a chunk it is not in: %v, %v", moved, err)
	}
	if moved, err := st.ExecMoveRow(ctx, job.ID, c.ID, 0, moves); err != nil || !moved {
		t.Fatalf("row 0: %v, %v", moved, err)
	}
	var attempts, logged int
	var excluded []string
	var cost float64
	if err := st.Pool().QueryRow(ctx, `SELECT attempts, jsonb_array_length(attempt_log), excluded, cost_usd::float8 FROM batch_rows
		WHERE job_id = $1 AND seq = 0`, job.ID).Scan(&attempts, &logged, &excluded, &cost); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || logged != 2 || len(excluded) != 1 || excluded[0] != "fake-a@sync" || cost != 0.25 {
		t.Fatalf("row 0: %d attempts, %d logged, excluded %v, cost %v", attempts, logged, excluded, cost)
	}
	if state, _, _, _, _ := rowState(t, st, job.ID, 0); state != string(core.RowSucceeded) {
		t.Fatalf("row 0 is %s", state)
	}
	j := getJobT(t, st, job.ID)
	if j.Counts.Succeeded != 1 || j.Counts.Running != 2 || j.CostUSD != 0.25 || j.SyncEquivalentUSD != 0.25 ||
		j.ByLane[core.LaneSync].Attempts != 2 || j.ByLane[core.LaneSync].Rows != 1 {
		t.Fatalf("job %+v", j)
	}

	// Answered already: nothing moves, and the job is as it was.
	if moved, err := st.ExecMoveRow(ctx, job.ID, c.ID, 0, moves); err != nil || moved {
		t.Fatalf("row 0 again: %v, %v", moved, err)
	}
	if j2 := getJobT(t, st, job.ID); j2.Counts != j.Counts || j2.CostUSD != j.CostUSD {
		t.Fatalf("a second move changed the job: %+v", j2)
	}

	// Back to queued, out of its chunk.
	none := ""
	back := []core.RowMove{{From: core.RowRunning, To: core.RowRunning, Attempt: &failed}, {From: core.RowRunning, To: core.RowQueued, ChunkID: &none}}
	if moved, err := st.ExecMoveRow(ctx, job.ID, c.ID, 1, back); err != nil || !moved {
		t.Fatalf("row 1: %v, %v", moved, err)
	}
	if state, _, chunk, _, _ := rowState(t, st, job.ID, 1); state != string(core.RowQueued) || chunk != "" {
		t.Fatalf("row 1 is %s in chunk %q", state, chunk)
	}
	if moved, err := st.ExecMoveRow(ctx, "not-a-job", c.ID, 1, back); err == nil || moved {
		t.Fatalf("a job id that is not a UUID: %v, %v", moved, err)
	}
}
