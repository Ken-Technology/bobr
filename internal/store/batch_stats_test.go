// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

const statDay = 24 * time.Hour

// statChunk inserts one batch-lane chunk of job on fake-a's s1, in project and state, with its times; a nil
// time stays NULL.
func statChunk(t *testing.T, st *store.PG, job *core.BatchJob, project string, state core.ChunkState, submitted, canceled, ended *time.Time) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor,
		vendor_model, state, submitted_at, cancel_requested_at, ended_at) VALUES ($1, $2, $3, 'batch', 'small-1', 'fake-a', 's1',
		$4, $5, $6, $7)`, core.NewID(), job.ID, project, string(state), submitted, canceled, ended); err != nil {
		t.Fatal(err)
	}
}

func statPtr(t time.Time) *time.Time { return &t }

// nearStat fails unless got is want within 1e-6.
func nearStat(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// statCall is one ledger row of project p1 on vendor/model in lane, started at at.
func statCall(vendor, model, lane, status string, kind core.ErrorKind, at time.Time, latencyMS int64) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "p1", StartedAt: at, Operation: "support.reply",
		Group: "support", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: model, Status: status,
		ErrorKind: kind, CostSource: core.CostNone, LatencyMS: latencyMS, CacheStatus: core.CacheOff, Trusted: true,
		Source: "gateway", Lane: lane}
}

// A batch target's samples are its submitted vendor batches that ended or failed in the window: the turnaround
// from the ones that ended uncancelled (p50, p95 and at the confidence), the cancel time from the ones that ended
// after a cancel; a failed one counts as a sample only. A batch ended before the window, of another project, still
// running, abandoned, or never submitted (every row refused at admission) is no sample.
func TestBatchChunkStats(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	job := runningJob(t, st, 1, time.Now())
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(-time.Hour)
	for _, s := range []int{10, 20, 30, 40, 50, 60, 70, 80} { // turnarounds in seconds
		statChunk(t, st, job, "p1", core.ChunkEnded, statPtr(end.Add(-time.Duration(s)*time.Second)), nil, statPtr(end))
	}
	for _, s := range []int{100, 200, 300, 400} { // cancel times in seconds
		statChunk(t, st, job, "p1", core.ChunkEnded, statPtr(end.Add(-time.Hour)), statPtr(end.Add(-time.Duration(s)*time.Second)), statPtr(end))
	}
	old := now.Add(-31 * statDay)
	statChunk(t, st, job, "p1", core.ChunkEnded, statPtr(old.Add(-time.Hour)), nil, statPtr(old))
	statChunk(t, st, job, "p2", core.ChunkEnded, statPtr(end.Add(-time.Hour)), nil, statPtr(end))
	statChunk(t, st, job, "p1", core.ChunkRunning, statPtr(end.Add(-time.Hour)), nil, statPtr(end)) // its results are still read
	statChunk(t, st, job, "p1", core.ChunkAbandoned, statPtr(end.Add(-time.Hour)), nil, statPtr(end))
	statChunk(t, st, job, "p1", core.ChunkEnded, nil, nil, statPtr(end)) // every row refused at admission: no vendor batch
	// Failed by the vendor after the submit, the second after a cancel: samples, with no turnaround or cancel time.
	statChunk(t, st, job, "p1", core.ChunkFailed, statPtr(end.Add(-time.Hour)), nil, statPtr(end))
	statChunk(t, st, job, "p1", core.ChunkFailed, statPtr(end.Add(-time.Hour)), statPtr(end.Add(-time.Second)), statPtr(end))
	statChunk(t, st, job, "p1", core.ChunkFailed, nil, nil, statPtr(end)) // the submit itself failed: no vendor batch

	got, err := st.BatchChunkStats(ctx, "p1", now.Add(-30*statDay), 0.9)
	if err != nil || len(got) != 1 {
		t.Fatalf("BatchChunkStats: %+v, %v", got, err)
	}
	c := got[0]
	if c.Vendor != "fake-a" || c.VendorModel != "s1" || c.Samples != 14 || c.TurnaroundSamples != 8 || c.CancelSamples != 4 {
		t.Fatalf("stat = %+v, want fake-a s1 with 14 samples, 8 turnarounds and 4 cancels", c)
	}
	nearStat(t, "turnaround p50", c.TurnaroundP50S, 45)
	nearStat(t, "turnaround p95", c.TurnaroundP95S, 76.5)
	nearStat(t, "turnaround at 0.9", c.TurnaroundS, 73)
	nearStat(t, "cancel at 0.9", c.CancelS, 370)
	if c.Attempts != 0 || c.Failed != 0 {
		t.Errorf("attempts %d, failed %d with no ledger rows", c.Attempts, c.Failed)
	}

	got, err = st.BatchChunkStats(ctx, "p1", now.Add(-30*statDay), 0.95)
	if err != nil || len(got) != 1 {
		t.Fatalf("BatchChunkStats at 0.95: %+v, %v", got, err)
	}
	nearStat(t, "turnaround at 0.95", got[0].TurnaroundS, 76.5)
	nearStat(t, "cancel at 0.95", got[0].CancelS, 385)

	if got, err := st.BatchChunkStats(ctx, "p3", now.Add(-30*statDay), 0.95); err != nil || len(got) != 0 {
		t.Errorf("a project with no batches: %+v, %v", got, err)
	}
}

// A target whose vendor batches all fail reaches 10 samples, so the planner reads its row failure rate.
func TestBatchChunkStatsAllFailed(t *testing.T) {
	st := batchStore(t)
	job := runningJob(t, st, 1, time.Now())
	end := time.Now().UTC().Add(-time.Hour)
	for range 10 {
		statChunk(t, st, job, "p1", core.ChunkFailed, statPtr(end.Add(-time.Minute)), nil, statPtr(end))
	}
	got, err := st.BatchChunkStats(context.Background(), "p1", time.Now().Add(-30*statDay), 0.95)
	if err != nil || len(got) != 1 {
		t.Fatalf("BatchChunkStats: %+v, %v", got, err)
	}
	if c := got[0]; c.Samples != 10 || c.TurnaroundSamples != 0 || c.TurnaroundS != 0 || c.CancelSamples != 0 {
		t.Errorf("stat = %+v, want 10 samples and no turnaround or cancel", c)
	}
}

// Each stats query reads on an index that holds only what it counts: the chunks that ended or failed, and the
// batch and flex ledger rows, never 30 days of every call. The project's calls are mostly sync, as on the call
// path, and analyzed; the plans are read with sequential scans off, so the planner picks an index on a test's
// small table.
func TestBatchStatsQueriesUseTheirIndexes(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now()
	var calls []core.CallRow
	for i := range 3000 {
		lane := core.LaneSync
		switch i % 100 {
		case 0:
			lane = core.LaneBatch
		case 1:
			lane = core.LaneFlex
		}
		calls = append(calls, statCall("fake-a", "s1", lane, "ok", "", now.Add(-time.Duration(i%30)*statDay-time.Hour), 100))
	}
	insertCalls(t, st, calls...)
	if _, err := st.Pool().Exec(ctx, "ANALYZE calls"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, sql, index string
		args             []any
	}{
		{"chunks", store.ChunkStatsSQL, "batch_chunks_samples", []any{"p1", now.Add(-30 * statDay), 0.95}},
		{"batch rows", store.BatchRowStatsSQL, "calls_project_lane_time", []any{"p1", now.Add(-30 * statDay)}},
		{"flex rows", store.LaneStatsSQL, "calls_project_lane_time", []any{"p1", now.Add(-7 * statDay), now.Add(-30 * statDay)}},
	} {
		tx, err := st.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(ctx, "EXPLAIN "+c.sql, c.args...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		_ = tx.Rollback(ctx)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if plan := strings.Join(lines, "\n"); !strings.Contains(plan, c.index) {
			t.Errorf("%s: the plan does not read %s:\n%s", c.name, c.index, plan)
		}
	}
}

// A batch target's row failure rate counts its batch-lane ledger rows without kinds canceled and budget: a cancel
// or a refused admission is not the vendor failing the row.
func TestBatchRowFailureRate(t *testing.T) {
	st := batchStore(t)
	at := time.Now().Add(-time.Hour)
	var rows []core.CallRow
	add := func(n int, status string, kind core.ErrorKind) {
		for range n {
			rows = append(rows, statCall("fake-a", "s1", core.LaneBatch, status, kind, at, 0))
		}
	}
	add(70, "ok", "")
	add(30, "error", core.ErrExpired)
	add(20, "error", core.ErrCanceled)
	add(5, "error", core.ErrBudget)
	rows = append(rows,
		statCall("fake-a", "s1", core.LaneSync, "error", core.ErrServer, at, 0),                           // another lane
		statCall("fake-a", "s1", core.LaneBatch, "error", core.ErrServer, time.Now().Add(-31*statDay), 0)) // before the window
	insertCalls(t, st, rows...)

	got, err := st.BatchChunkStats(context.Background(), "p1", time.Now().Add(-30*statDay), 0.95)
	if err != nil || len(got) != 1 {
		t.Fatalf("BatchChunkStats: %+v, %v", got, err)
	}
	if c := got[0]; c.Vendor != "fake-a" || c.VendorModel != "s1" || c.Samples != 0 || c.Attempts != 100 || c.Failed != 30 {
		t.Errorf("stat = %+v, want fake-a s1 with no samples, 100 attempts and 30 failed", c)
	}
}

// A sync or flex target's latency is from its ok rows in the last 7 days; a flex target's busy counts are its
// flex rows in the last 30 days, and those of kind rate_limit or unavailable.
func TestLaneStats(t *testing.T) {
	st := batchStore(t)
	now := time.Now()
	var rows []core.CallRow
	for i := 1; i <= 10; i++ {
		rows = append(rows, statCall("fake-a", "s1", core.LaneSync, "ok", "", now.Add(-statDay), int64(i*100)))
	}
	rows = append(rows,
		statCall("fake-a", "s1", core.LaneSync, "ok", "", now.Add(-8*statDay), 99_999),              // before the latency window
		statCall("fake-a", "s1", core.LaneSync, "error", core.ErrServer, now.Add(-statDay), 88_888), // not ok
		statCall("fake-a", "s1", core.LaneBatch, "ok", "", now.Add(-statDay), 77_777))               // not sync or flex
	for range 16 {
		rows = append(rows, statCall("fake-a", "s1", core.LaneFlex, "ok", "", now.Add(-statDay), 2_000))
	}
	for _, k := range []core.ErrorKind{core.ErrRateLimit, core.ErrRateLimit, core.ErrRateLimit, core.ErrUnavailable} {
		rows = append(rows, statCall("fake-a", "s1", core.LaneFlex, "error", k, now.Add(-10*statDay), 0))
	}
	rows = append(rows, statCall("fake-a", "s1", core.LaneFlex, "error", core.ErrRateLimit, now.Add(-31*statDay), 0)) // before the busy window
	other := statCall("fake-a", "s1", core.LaneSync, "ok", "", now.Add(-statDay), 66_666)
	other.Project = "p2"
	insertCalls(t, st, append(rows, other)...)

	got, err := st.LaneStats(context.Background(), "p1", now.Add(-7*statDay), now.Add(-30*statDay))
	if err != nil || len(got) != 2 {
		t.Fatalf("LaneStats: %+v, %v", got, err)
	}
	flex, sync := got[0], got[1] // ordered by lane
	if sync.Vendor != "fake-a" || sync.VendorModel != "s1" || sync.Lane != core.LaneSync || sync.Samples != 10 ||
		sync.FlexAttempts != 0 || sync.FlexBusy != 0 {
		t.Errorf("sync = %+v, want 10 samples and no flex counts", sync)
	}
	nearStat(t, "sync p50", sync.LatencyP50MS, 550)
	nearStat(t, "sync p95", sync.LatencyP95MS, 955)
	if flex.Lane != core.LaneFlex || flex.Samples != 16 || flex.FlexAttempts != 20 || flex.FlexBusy != 4 {
		t.Errorf("flex = %+v, want 16 samples, 20 attempts and 4 busy", flex)
	}
	nearStat(t, "flex p50", flex.LatencyP50MS, 2000)
	nearStat(t, "flex p95", flex.LatencyP95MS, 2000)
}

// An operation's output tokens are the rounded median of its ok rows in the window; 0 when it has none.
func TestOutputTokensMedian(t *testing.T) {
	ctx := context.Background()
	st := batchStore(t)
	now := time.Now()
	row := func(op, status string, at time.Time, out int64) core.CallRow {
		r := statCall("fake-a", "s1", core.LaneSync, status, "", at, 100)
		r.Operation, r.Usage.OutputTokens = op, out
		return r
	}
	insertCalls(t, st, []core.CallRow{
		row("support.reply", "ok", now.Add(-statDay), 10), row("support.reply", "ok", now.Add(-statDay), 20),
		row("support.reply", "ok", now.Add(-statDay), 31), row("support.reply", "ok", now.Add(-statDay), 40),
		row("support.reply", "error", now.Add(-statDay), 5000), // not ok
		row("support.reply", "ok", now.Add(-8*statDay), 9000),  // before the window
		row("support.other", "ok", now.Add(-statDay), 7000),    // another operation
	}...)
	if n, err := st.OutputTokensMedian(ctx, "p1", "support.reply", now.Add(-7*statDay)); err != nil || n != 26 {
		t.Errorf("median = %d, %v, want 26 (25.5 rounded)", n, err)
	}
	if n, err := st.OutputTokensMedian(ctx, "p1", "support.none", now.Add(-7*statDay)); err != nil || n != 0 {
		t.Errorf("an operation with no rows: %d, %v, want 0", n, err)
	}
}
