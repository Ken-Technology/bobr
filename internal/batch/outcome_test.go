// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
)

// batchOnlySpec is a job of the operation whose rows run on the batch lane only.
const batchOnlySpec = `{"operation":"support.reply","lanes":["batch"]}`

// twoBatchRoute is small-1's route with a batch entry for each vendor: tier 0 fake-a on sync and on batch, tier 1
// fake-b on sync and on batch, each batch entry at half the sync price.
const twoBatchRoute = `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"},` +
	`{"vendor":"fake-b","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]}]}`

// laterAdapter answers as the memAdapter it holds, which is set once the sched is built.
type laterAdapter struct{ *memAdapter }

// newTwoBatch is a sched whose fake-b has a batch API too (the anthropic one, answered by the same memAdapter), with
// small-1's route twoBatchRoute.
func newTwoBatch(t *testing.T, tweaks ...func(*api.Parts)) *sched {
	t.Helper()
	later := &laterAdapter{}
	t.Cleanup(batch.SwapAdapter("anthropic", later))
	h := newSched(t, `{}`, tweaks...)
	later.memAdapter = h.mem
	h.srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"batch":{"expected_minutes":1}}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", twoBatchRoute, "--reason", "r")
	return h
}

// hundredRows are 100 chat rows, row-0 to row-99.
func hundredRows() []string {
	rows := make([]string, 100)
	for i := range rows {
		rows[i] = chatRow(fmt.Sprintf("row-%d", i))
	}
	return rows
}

// expireOn answers each item of a vendor batch, except the last n of one on vendor, which expire unanswered.
func expireOn(vendor string, n int) func(b memBatch) ([]core.BatchResult, error) {
	return func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		if b.Target.Vendor == vendor {
			for i := len(out) - n; i < len(out); i++ {
				out[i] = core.BatchResult{CustomID: b.Items[i].CustomID, Status: "expired"}
			}
		}
		return out, nil
	}
}

// queuedAfter is the package's Outcome step, counting after each RowsFailed the job's rows queued with fake-a@batch
// excluded: the round plans them again before the test can look.
type queuedAfter struct {
	batch.Outcome
	h      *sched
	mu     sync.Mutex
	queued []int
}

func (o *queuedAfter) RowsFailed(ctx context.Context, t *batch.Tick, job *core.BatchJob, failed []batch.RowFailure) error {
	err := o.Outcome.RowsFailed(ctx, t, job, failed)
	var n int
	if qErr := o.h.srv.Store.Pool().QueryRow(ctx, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'queued'
		AND 'fake-a@batch' = ANY(excluded)`, job.ID).Scan(&n); qErr != nil {
		return qErr
	}
	o.mu.Lock()
	o.queued = append(o.queued, n)
	o.mu.Unlock()
	return err
}

func (o *queuedAfter) seen() []int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.queued)
}

// watchQueued puts a queuedAfter around the Outcome step of a server built after it; set its h.
func watchQueued(t *testing.T) *queuedAfter {
	t.Helper()
	o := &queuedAfter{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { o.Outcome, s.Outcome = s.Outcome, o })
	return o
}

// pollChunk moves the clock past chunk c's next poll and runs a round.
func (h *sched) pollChunk(t *testing.T, c core.BatchChunk) {
	t.Helper()
	if c.NextPollAt == nil {
		t.Fatalf("chunk %s has no next poll", c.ID)
	}
	h.clock.at(c.NextPollAt.Add(time.Second))
	h.round(t)
}

// chunkOn is the job's one chunk on target.
func (h *sched) chunkOn(t *testing.T, jobID, target string) core.BatchChunk {
	t.Helper()
	var out []core.BatchChunk
	for _, c := range h.chunks(t, jobID) {
		if (core.TargetKey{Vendor: c.Vendor, VendorModel: c.VendorModel, Lane: c.Lane}).String() == target {
			out = append(out, c)
		}
	}
	if len(out) != 1 {
		t.Fatalf("%d chunks on %s, want 1", len(out), target)
	}
	return out[0]
}

// eventsOf is the job's events of kind.
func (h *sched) eventsOf(t *testing.T, jobID, kind string) []core.BatchEvent {
	t.Helper()
	var out []core.BatchEvent
	for _, e := range h.events(t, jobID) {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// ledgerRows is every ledger row of the job.
func (h *sched) ledgerRows(t *testing.T, jobID string) []core.CallRow {
	t.Helper()
	var out []core.CallRow
	for _, rs := range h.ledger(t, jobID) {
		out = append(out, rs...)
	}
	return out
}

// expireRun runs a 100-row job whose vendor batch on fake-a expires its last 30 rows: one round submits it, a
// second reads it, fails the 30 over and sends them to fake-b@batch. watch, when set, watches the server.
func expireRun(t *testing.T, watch *queuedAfter) (*sched, core.BatchJob) {
	t.Helper()
	h := newTwoBatch(t)
	if watch != nil {
		watch.h = h
	}
	h.mem.setResults(expireOn("fake-a", 30))
	job := h.start(t, replySpec, hundredRows()...)
	h.round(t)
	h.pollChunk(t, h.onlyChunk(t, job.ID))
	return h, job
}

// A vendor batch whose results expire 30 of its 100 rows: 30 ledger rows (attempt 1, error, expired, cost 0), the
// 30 rows queued with fake-a@batch excluded, 70 succeeded, one rows_failed_over event, and the 30 planned on
// fake-b@batch with attempt 2's custom ids.
func TestOutcomeExpiredRowsRequeued(t *testing.T) {
	watch := watchQueued(t)
	h, job := expireRun(t, watch)
	first := h.chunkOn(t, job.ID, "fake-a@batch")
	if first.State != core.ChunkEnded || first.Counts != (core.RowCounts{Total: 100, Succeeded: 70, Failed: 30}) {
		t.Fatalf("fake-a's chunk %+v", first)
	}
	if got := watch.seen(); !slices.Equal(got, []int{30}) {
		t.Fatalf("rows queued with fake-a@batch excluded after each RowsFailed: %v, want [30]", got)
	}
	if n := h.rowsIn(t, job.ID, core.RowSucceeded); n != 70 {
		t.Fatalf("%d rows succeeded, want 70", n)
	}
	var expired int
	for _, r := range h.ledgerRows(t, job.ID) {
		if r.Status == "ok" {
			continue
		}
		expired++
		if r.Attempt != 1 || r.ErrorKind != core.ErrExpired || r.CostUSD != 0 || r.Vendor != "fake-a" || r.Lane != core.LaneBatch || r.FellBack {
			t.Errorf("ledger row %+v", r)
		}
	}
	if expired != 30 {
		t.Fatalf("%d failed ledger rows, want 30", expired)
	}
	over := h.eventsOf(t, job.ID, "rows_failed_over")
	if len(over) != 1 || over[0].ChunkID != first.ID || over[0].Rows != 30 ||
		!jsonEqual(over[0].Detail, `{"from":"fake-a@batch","kind":"expired","rows":30}`) {
		t.Fatalf("rows_failed_over events %+v", over)
	}

	// The next plan put the 30 on fake-b@batch, and sent them with attempt 2's custom ids.
	second := h.chunkOn(t, job.ID, "fake-b@batch")
	if second.Rows != 30 || second.Tier != 1 || second.State != core.ChunkRunning {
		t.Fatalf("fake-b's chunk %+v", second)
	}
	planned := h.eventsOf(t, job.ID, "planned")
	if len(planned) != 2 || !jsonEqual(planned[1].Detail, fmt.Sprintf(`{"chunks":[{"chunk_id":%q,"target":"fake-b@batch","rows":30}]}`, second.ID)) {
		t.Fatalf("planned events %+v", planned)
	}
	sent := h.mem.submitted()
	if len(sent) != 2 || sent[1].Target.Vendor != "fake-b" || len(sent[1].Items) != 30 {
		t.Fatalf("vendor batches %+v", sent)
	}
	for _, it := range sent[1].Items {
		if !strings.HasSuffix(it.CustomID, "-2") {
			t.Errorf("fake-b got custom id %s", it.CustomID)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND excluded = ARRAY['fake-a@batch']
		AND chunk_id = $2`, job.ID, second.ID); n != 30 {
		t.Fatalf("%d rows on fake-b excluding fake-a@batch, want 30", n)
	}
}

// Each move appends its attempt to the row's attempt log in the same write: after the expiry and the run on fake-b,
// a row's log holds attempt 1 (fake-a, expired) and attempt 2 (fake-b, ok), and the job completes with 100 rows
// succeeded, 30 of them fell back.
func TestOutcomeAttemptLog(t *testing.T) {
	h, job := expireRun(t, nil)
	h.pollChunk(t, h.chunkOn(t, job.ID, "fake-b@batch"))
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 100 {
		t.Fatalf("job %+v", j)
	}
	var twice int
	for _, r := range h.results(t, job.ID) {
		if len(r.Attempts) == 1 {
			continue
		}
		twice++
		a, b := r.Attempts[0], r.Attempts[1]
		if len(r.Attempts) != 2 || a.Attempt != 1 || a.Vendor != "fake-a" || a.Status != "error" || a.ErrorKind != core.ErrExpired ||
			b.Attempt != 2 || b.Vendor != "fake-b" || b.Lane != core.LaneBatch || b.Status != "ok" || !b.FellBack || r.State != core.RowSucceeded {
			t.Errorf("row %s: %+v", r.CustomID, r.Attempts)
		}
	}
	if twice != 30 {
		t.Fatalf("%d rows with two attempts, want 30", twice)
	}
	var fellBack int
	for _, r := range h.ledgerRows(t, job.ID) {
		if r.Attempt == 2 {
			fellBack++
			if r.Vendor != "fake-b" || r.Lane != core.LaneBatch || !r.FellBack || r.Status != "ok" || r.CostUSD <= 0 {
				t.Errorf("ledger row %+v", r)
			}
		}
	}
	if fellBack != 30 {
		t.Fatalf("%d attempt-2 ledger rows, want 30", fellBack)
	}
}

// twiceOutcome is the package's Outcome step, handed every failure, every status read and every failed read twice,
// as two processes or a repeated read would.
type twiceOutcome struct{ batch.Outcome }

func (o twiceOutcome) RowsFailed(ctx context.Context, t *batch.Tick, job *core.BatchJob, failed []batch.RowFailure) error {
	if err := o.Outcome.RowsFailed(ctx, t, job, failed); err != nil {
		return err
	}
	return o.Outcome.RowsFailed(ctx, t, job, failed)
}

func (o twiceOutcome) Polled(ctx context.Context, t *batch.Tick, job *core.BatchJob, c core.BatchChunk, st core.VendorBatchStatus) error {
	if err := o.Outcome.Polled(ctx, t, job, c, st); err != nil {
		return err
	}
	return o.Outcome.Polled(ctx, t, job, c, st)
}

func (o twiceOutcome) IngestFailed(ctx context.Context, t *batch.Tick, job *core.BatchJob, c core.BatchChunk, err error) error {
	if err := o.Outcome.IngestFailed(ctx, t, job, c, err); err != nil {
		return err
	}
	return o.Outcome.IngestFailed(ctx, t, job, c, err)
}

// The same failed rows handed to RowsFailed twice give one ledger row and one move each, and one event; so does a
// stall or a 6-hour release handed twice, which record the rows' ledger rows themselves.
func TestOutcomeRowsSeenTwice(t *testing.T) {
	t.Run("results read", func(t *testing.T) {
		batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Outcome = twiceOutcome{s.Outcome} })
		h, job := expireRun(t, nil)
		if n := len(h.ledgerRows(t, job.ID)); n != 100 {
			t.Fatalf("%d ledger rows, want 100", n)
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND attempts = 1 AND jsonb_array_length(attempt_log) = 1
			AND excluded = ARRAY['fake-a@batch'] AND state = 'running'`, job.ID); n != 30 {
			t.Fatalf("%d rows moved once with one attempt, want 30", n)
		}
		if j := h.getJob(t, job.ID); j.Counts != (core.RowCounts{Total: 100, Running: 30, Succeeded: 70}) {
			t.Fatalf("job counts %+v", j.Counts)
		}
		if over := h.eventsOf(t, job.ID, "rows_failed_over"); len(over) != 1 || over[0].Rows != 30 {
			t.Fatalf("rows_failed_over events %+v", over)
		}
	})
	// once checks that each of the job's 3 rows failed over from fake-a@batch once, with one ledger row of kind.
	once := func(t *testing.T, h *sched, jobID string, kind core.ErrorKind) {
		t.Helper()
		rows := h.ledgerRows(t, jobID)
		if len(rows) != 3 {
			t.Fatalf("%d ledger rows, want 3", len(rows))
		}
		for _, r := range rows {
			if r.ErrorKind != kind || r.Attempt != 1 {
				t.Errorf("ledger row %+v", r)
			}
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND attempts = 1 AND jsonb_array_length(attempt_log) = 1
			AND excluded = ARRAY['fake-a@batch']`, jobID); n != 3 {
			t.Fatalf("%d rows moved once with one attempt, want 3", n)
		}
		if over := h.eventsOf(t, jobID, "rows_failed_over"); len(over) != 1 || over[0].Rows != 3 {
			t.Fatalf("rows_failed_over events %+v", over)
		}
	}
	t.Run("stall", func(t *testing.T) {
		batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Outcome = twiceOutcome{s.Outcome} })
		h := newTwoBatch(t)
		h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 3}})
		job := h.start(t, replySpec, chatRows("a", "b", "c")...)
		h.round(t)
		c := h.onlyChunk(t, job.ID)
		h.stallAt(t, job, c, c.SubmittedAt.Add(25*time.Hour))
		h.round(t)
		if c := h.chunkOn(t, job.ID, "fake-a@batch"); c.State != core.ChunkAbandoned {
			t.Fatalf("stalled chunk %+v", c)
		}
		once(t, h, job.ID, core.ErrTimeout)
	})
	t.Run("release", func(t *testing.T) {
		batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Outcome = twiceOutcome{s.Outcome} })
		logs := &logLines{}
		h := newTwoBatch(t, func(p *api.Parts) { p.Log = slog.New(logs) })
		h.mem.setResults(func(memBatch) ([]core.BatchResult, error) {
			return nil, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "the output file is not ready"}
		})
		job := h.start(t, replySpec, chatRows("a", "b", "c")...)
		h.round(t)
		c := h.pollAgain(t, job.ID)
		h.clock.at(c.EndedAt.Add(6 * time.Hour))
		h.round(t)
		if c := h.chunkOn(t, job.ID, "fake-a@batch"); c.State != core.ChunkAbandoned {
			t.Fatalf("released chunk %+v", c)
		}
		once(t, h, job.ID, core.ErrBadOutput)
		if lines := logs.matching("results could not be read for 6 hours"); len(lines) != 1 {
			t.Fatalf("Warn lines %q", lines)
		}
	})
}

// failuresSeen is the package's Outcome step, keeping every failure it is handed, with the round and the job of the
// first call.
type failuresSeen struct {
	batch.Outcome
	mu    sync.Mutex
	seen  []batch.RowFailure
	first struct {
		tick   *batch.Tick
		job    core.BatchJob
		failed []batch.RowFailure
	}
}

func (o *failuresSeen) RowsFailed(ctx context.Context, t *batch.Tick, job *core.BatchJob, failed []batch.RowFailure) error {
	o.mu.Lock()
	o.seen = append(o.seen, failed...)
	if o.first.tick == nil {
		o.first.tick, o.first.job, o.first.failed = t, *job, slices.Clone(failed)
	}
	o.mu.Unlock()
	return o.Outcome.RowsFailed(ctx, t, job, failed)
}

// watchFailures puts a failuresSeen around the Outcome step of a server built after it.
func watchFailures(t *testing.T) *failuresSeen {
	t.Helper()
	o := &failuresSeen{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { o.Outcome, s.Outcome = s.Outcome, o })
	return o
}

// Every failed row the recorder hands the Outcome step holds its failed attempt last in its attempt log, counted in
// its attempts, so the step counts it once.
func TestRowFailureHoldsAttempt(t *testing.T) {
	o := watchFailures(t)
	expireRun(t, nil)
	o.mu.Lock()
	seen := slices.Clone(o.seen)
	o.mu.Unlock()
	if len(seen) != 30 {
		t.Fatalf("%d failures, want 30", len(seen))
	}
	for _, f := range seen {
		log := f.Row.AttemptLog
		if f.Row.Attempts != 1 || len(log) != 1 {
			t.Fatalf("row %d: %d attempts, log %+v", f.Row.Seq, f.Row.Attempts, log)
		}
		if a := log[0]; a.Attempt != 1 || a.Vendor != "fake-a" || a.Lane != core.LaneBatch || a.Status != "error" || a.ErrorKind != core.ErrExpired {
			t.Fatalf("row %d: attempt %+v", f.Row.Seq, a)
		}
	}
}

// A failure handed again after its rows were planned into another chunk (a repeat read of the old chunk) moves none
// of them: each move checks the row's chunk too, so the rows stay running on fake-b.
func TestOutcomeStaleFailure(t *testing.T) {
	o := watchFailures(t)
	h, job := expireRun(t, nil)
	second := h.chunkOn(t, job.ID, "fake-b@batch")
	o.mu.Lock()
	first := o.first
	o.mu.Unlock()
	if len(first.failed) != 30 {
		t.Fatalf("%d failures in the first call, want 30", len(first.failed))
	}
	if err := o.Outcome.RowsFailed(context.Background(), first.tick, &first.job, first.failed); err != nil {
		t.Fatal(err)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'running' AND chunk_id = $2`,
		job.ID, second.ID); n != 30 {
		t.Fatalf("%d rows still running on fake-b, want 30", n)
	}
	if over := h.eventsOf(t, job.ID, "rows_failed_over"); len(over) != 1 {
		t.Fatalf("rows_failed_over events %+v", over)
	}
}

// A row whose only targets left are ones the plan never offers fails at once with its kind, and its job ends: a batch
// entry whose vendor has no batch API, and one of a vendor the operation's vendors setting leaves out.
func TestOutcomeNoOfferedTarget(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T) *sched
	}{
		{"vendor with no batch API", func(t *testing.T) *sched {
			h := newSched(t, `{}`)
			h.srv.MustCLI(t, "set", "model", "small-1", "--patch", twoBatchRoute, "--reason", "r")
			return h
		}},
		{"vendor the operation leaves out", func(t *testing.T) *sched {
			h := newTwoBatch(t)
			h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"vendors":["fake-a"]}}`, "--reason", "r")
			return h
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := c.setup(t)
			h.mem.setResults(expireOn("fake-a", 1))
			job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
			h.round(t)
			h.pollChunk(t, h.onlyChunk(t, job.ID))
			h.nextTick()
			h.round(t)
			if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts != (core.RowCounts{Total: 3, Succeeded: 2, Failed: 1}) {
				t.Fatalf("job %s %+v", j.State, j.Counts)
			}
			if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'expired'
				AND attempts = 1`, job.ID); n != 1 {
				t.Fatalf("%d rows failed expired after one attempt, want 1", n)
			}
			if n := len(h.chunks(t, job.ID)); n != 1 {
				t.Fatalf("%d chunks, want 1", n)
			}
		})
	}
}

// failOnce is a store whose next AppendAttempts fails once it is armed.
type failOnce struct {
	core.Store
	armed atomic.Bool
}

func (s *failOnce) AppendAttempts(ctx context.Context, jobID string, moves []core.RowMove) ([]int64, error) {
	if s.armed.CompareAndSwap(true, false) {
		return nil, errors.New("the store is down")
	}
	return s.Store.AppendAttempts(ctx, jobID, moves)
}

// A stall whose rows could not be written leaves its chunk running, so the next poll releases them and abandons it:
// no row stays running in an abandoned chunk, and each row keeps one ledger row.
func TestOutcomeStallAfterFailedWrite(t *testing.T) {
	st := &failOnce{}
	h := newTwoBatch(t, func(p *api.Parts) { st.Store = p.Store; p.Store = st })
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 3}})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	at := c.SubmittedAt.Add(25 * time.Hour)

	st.armed.Store(true)
	h.stallAt(t, job, c, at)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || h.rowsIn(t, job.ID, core.RowRunning) != 3 {
		t.Fatalf("chunk after the failed write %+v", c)
	}

	h.stallAt(t, job, c, at.Add(time.Minute))
	h.round(t)
	if c := h.chunkOn(t, job.ID, "fake-a@batch"); c.State != core.ChunkAbandoned || c.Error != "stalled" {
		t.Fatalf("stalled chunk %+v", c)
	}
	if again := h.chunkOn(t, job.ID, "fake-b@batch"); again.Rows != 3 {
		t.Fatalf("fake-b's chunk %+v", again)
	}
	if n := len(h.ledgerRows(t, job.ID)); n != 3 {
		t.Fatalf("%d ledger rows, want 3", n)
	}
}

// A vendor batch bobr cancelled to run its rows on a faster lane (escalation's cancel_ahead) sends each row back with
// every batch target excluded, in one rows_failed_over event, and the next plan puts them on fake-a@sync.
func TestOutcomeCancelAhead(t *testing.T) {
	h := newTwoBatch(t)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 3}})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	sqlExec(t, h.srv, `UPDATE batch_chunks SET error = 'cancel_ahead', cancel_requested_at = now() WHERE id = $1`, c.ID)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "canceled", Total: 3}})
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := make([]core.BatchResult, len(b.Items))
		for i, it := range b.Items {
			out[i] = core.BatchResult{CustomID: it.CustomID, Status: "canceled"}
		}
		return out, nil
	})
	h.pollChunk(t, c)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND excluded @> ARRAY['fake-a@batch', 'fake-b@batch']
		AND cardinality(excluded) = 2`,
		job.ID); n != 3 {
		t.Fatalf("%d rows excluding both batch targets, want 3", n)
	}
	if over := h.eventsOf(t, job.ID, "rows_failed_over"); len(over) != 1 || !jsonEqual(over[0].Detail, `{"from":"fake-a@batch","kind":"canceled","rows":3}`) {
		t.Fatalf("rows_failed_over events %+v", over)
	}
	if fast := h.chunkOn(t, job.ID, "fake-a@sync"); fast.Rows != 3 {
		t.Fatalf("fake-a's sync chunk %+v", fast)
	}
}

// One chunk failing rows with two kinds writes one rows_failed_over event per kind.
func TestOutcomeTwoKinds(t *testing.T) {
	h := newTwoBatch(t)
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		out[1] = core.BatchResult{CustomID: b.Items[1].CustomID, Status: "errored",
			Err: &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, Message: "slow down"}}
		out[2] = core.BatchResult{CustomID: b.Items[2].CustomID, Status: "expired"}
		return out, nil
	})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	h.pollChunk(t, h.onlyChunk(t, job.ID))
	over := h.eventsOf(t, job.ID, "rows_failed_over")
	if len(over) != 2 {
		t.Fatalf("rows_failed_over events %+v", over)
	}
	for _, want := range []string{`{"from":"fake-a@batch","kind":"rate_limit","rows":1}`, `{"from":"fake-a@batch","kind":"expired","rows":1}`} {
		if !slices.ContainsFunc(over, func(e core.BatchEvent) bool { return jsonEqual(e.Detail, want) }) {
			t.Errorf("no rows_failed_over event %s in %+v", want, over)
		}
	}
}

// A vendor batch that fails as a whole (the create refused with server_error, or the vendor's status failed): the
// chunk failed, 100 ledger rows with kind server_error and cost 0, the 100 rows queued with the target excluded, one
// vendor_failed event, and the rows then run on fake-b.
func TestOutcomeWholeBatchFails(t *testing.T) {
	check := func(t *testing.T, h *sched, job core.BatchJob, watch *queuedAfter, message string) {
		t.Helper()
		c := h.chunkOn(t, job.ID, "fake-a@batch")
		if c.State != core.ChunkFailed {
			t.Fatalf("chunk %+v", c)
		}
		if got := watch.seen(); !slices.Equal(got, []int{100}) {
			t.Fatalf("rows queued with fake-a@batch excluded after each RowsFailed: %v, want [100]", got)
		}
		rows := h.ledgerRows(t, job.ID)
		if len(rows) != 100 {
			t.Fatalf("%d ledger rows, want 100", len(rows))
		}
		for _, r := range rows {
			if r.Attempt != 1 || r.Status != "error" || r.ErrorKind != core.ErrServer || r.CostUSD != 0 || r.Vendor != "fake-a" {
				t.Fatalf("ledger row %+v", r)
			}
		}
		failed := h.eventsOf(t, job.ID, "vendor_failed")
		if len(failed) != 1 || failed[0].ChunkID != c.ID || failed[0].Rows != 100 ||
			!jsonEqual(failed[0].Detail, fmt.Sprintf(`{"target":"fake-a@batch","kind":"server_error","message":%q,"rows":100}`, message)) {
			t.Fatalf("vendor_failed events %+v", failed)
		}
		if over := h.eventsOf(t, job.ID, "rows_failed_over"); len(over) != 1 ||
			!jsonEqual(over[0].Detail, `{"from":"fake-a@batch","kind":"server_error","rows":100}`) {
			t.Fatalf("rows_failed_over events %+v", over)
		}
	}
	finish := func(t *testing.T, h *sched, job core.BatchJob) {
		t.Helper()
		h.pollChunk(t, h.chunkOn(t, job.ID, "fake-b@batch"))
		if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 100 {
			t.Fatalf("job %+v", j)
		}
		var second int
		for _, r := range h.ledgerRows(t, job.ID) {
			if r.Attempt == 2 && r.Vendor == "fake-b" && r.Status == "ok" && r.FellBack {
				second++
			}
		}
		if second != 100 {
			t.Fatalf("%d attempt-2 ledger rows on fake-b, want 100", second)
		}
	}

	t.Run("create refused", func(t *testing.T) {
		watch := watchQueued(t)
		h := newTwoBatch(t)
		watch.h = h
		h.mem.submitErr = &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "upstream broke"}
		job := h.start(t, replySpec, hundredRows()...)
		h.round(t)
		check(t, h, job, watch, "upstream broke")
		h.mem.submitErr = nil
		h.nextTick()
		h.round(t)
		finish(t, h, job)
	})
	t.Run("status failed", func(t *testing.T) {
		watch := watchQueued(t)
		h := newTwoBatch(t)
		watch.h = h
		h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "failed", Total: 100, Message: "quota"}})
		job := h.start(t, replySpec, hundredRows()...)
		h.round(t)
		h.pollChunk(t, h.onlyChunk(t, job.ID))
		h.mem.setScript() // fake-b's vendor batch ends
		check(t, h, job, watch, "quota")
		finish(t, h, job)
	})
}

// A route entry that says retry for a kind sends a failed row back to the same target twice, each time with its
// attempt recorded in the new chunk; the third failure there excludes it, and a batch-only job with no other target
// fails the row: 3 attempts, 3 ledger rows, 3 failed chunks.
func TestOutcomeRetryRule(t *testing.T) {
	h := newSched(t, `{}`)
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", strings.Replace(batchRoute, `"lane":"batch",`,
		`"lane":"batch","on":{"server_error":"retry"},`, 1), "--reason", "r")
	h.mem.submitErr = &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "upstream broke"}
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	for range 5 {
		h.round(t)
		h.nextTick()
	}
	for _, custom := range []string{"a", "b"} {
		state, kind, _, attempts, logged := rowOf(t, h, job.ID, custom)
		if state != string(core.RowFailed) || kind != string(core.ErrServer) || attempts != 3 || logged != 3 {
			t.Errorf("row %s: %s %s, %d attempts, %d logged", custom, state, kind, attempts, logged)
		}
	}
	chunks := h.chunks(t, job.ID)
	if len(chunks) != 3 {
		t.Fatalf("%d chunks, want 3", len(chunks))
	}
	for _, c := range chunks {
		if c.State != core.ChunkFailed || c.Vendor != "fake-a" {
			t.Errorf("chunk %+v", c)
		}
	}
	byAttempt := map[int]int{}
	for _, r := range h.ledgerRows(t, job.ID) {
		byAttempt[r.Attempt]++
	}
	if byAttempt[1] != 2 || byAttempt[2] != 2 || byAttempt[3] != 2 || len(byAttempt) != 3 {
		t.Fatalf("ledger rows by attempt %v", byAttempt)
	}
	if n := len(h.eventsOf(t, job.ID, "vendor_failed")); n != 3 {
		t.Fatalf("%d vendor_failed events, want 3", n)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Failed != 2 {
		t.Fatalf("job %+v", j)
	}
}

// stallAt moves the clock to at and makes the job's tick and its chunk's poll due there.
func (h *sched) stallAt(t *testing.T, job core.BatchJob, c core.BatchChunk, at time.Time) {
	t.Helper()
	h.clock.at(at)
	sqlExec(t, h.srv, `UPDATE batch_chunks SET next_poll_at = $2, poll_lease_until = NULL WHERE id = $1`, c.ID, at.Add(-time.Minute))
	sqlExec(t, h.srv, `UPDATE batch_jobs SET next_tick_at = $2 WHERE id = $1`, job.ID, at.Add(-time.Minute))
}

// The stall guard: a vendor batch still running one second before its window (24 hours) plus one hour is left; at
// it, it is cancelled once at the vendor, its chunk abandoned with error stalled, and its rows queued with the target
// excluded, each with a ledger row of kind timeout and cost 0. A cancel the vendor refuses still abandons it.
func TestOutcomeStallGuard(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel refused %v", refuse), func(t *testing.T) {
			watch := watchQueued(t)
			h := newTwoBatch(t)
			watch.h = h
			h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 3}})
			if refuse {
				h.mem.cancelErrs = []error{&core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "try later"}}
			}
			job := h.start(t, replySpec, chatRows("a", "b", "c")...)
			h.round(t)
			c := h.onlyChunk(t, job.ID)
			stallAt := c.SubmittedAt.Add(25 * time.Hour)

			h.stallAt(t, job, c, stallAt.Add(-time.Second))
			h.round(t)
			if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || c.CancelRequestedAt != nil {
				t.Fatalf("chunk one second before its stall %+v", c)
			}
			if calls, _, _ := h.mem.counts(); calls != 0 || h.rowsIn(t, job.ID, core.RowRunning) != 3 {
				t.Fatalf("%d cancels before the stall", calls)
			}

			h.stallAt(t, job, c, stallAt)
			h.round(t)
			calls, cancels, _ := h.mem.counts()
			if calls != 1 || cancels != map[bool]int{false: 1, true: 0}[refuse] {
				t.Fatalf("%d cancel calls, %d taken", calls, cancels)
			}
			stalled := h.chunkOn(t, job.ID, "fake-a@batch")
			if stalled.State != core.ChunkAbandoned || stalled.Error != "stalled" || stalled.CancelRequestedAt == nil {
				t.Fatalf("stalled chunk %+v", stalled)
			}
			if got := watch.seen(); !slices.Equal(got, []int{3}) {
				t.Fatalf("rows queued with fake-a@batch excluded after each RowsFailed: %v, want [3]", got)
			}
			rows := h.ledgerRows(t, job.ID)
			if len(rows) != 3 {
				t.Fatalf("%d ledger rows, want 3", len(rows))
			}
			for _, r := range rows {
				if r.Status != "error" || r.ErrorKind != core.ErrTimeout || r.CostUSD != 0 || r.Attempt != 1 ||
					r.ErrorMessage != "vendor batch still running past its window plus one hour" || !strings.HasPrefix(r.ExternalID, "batch:"+c.ID+":") {
					t.Errorf("ledger row %+v", r)
				}
			}
			if over := h.eventsOf(t, job.ID, "rows_failed_over"); len(over) != 1 ||
				!jsonEqual(over[0].Detail, `{"from":"fake-a@batch","kind":"timeout","rows":3}`) {
				t.Fatalf("rows_failed_over events %+v", over)
			}
			if again := h.chunkOn(t, job.ID, "fake-b@batch"); again.Rows != 3 {
				t.Fatalf("fake-b's chunk %+v", again)
			}
		})
	}
}

// logLines keeps the message of each Warn line logged.
type logLines struct {
	mu    sync.Mutex
	warns []string
}

func (l *logLines) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }

func (l *logLines) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, r.Message)
	return nil
}

func (l *logLines) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logLines) WithGroup(string) slog.Handler      { return l }

// matching is the Warn lines that hold s.
func (l *logLines) matching(s string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, w := range l.warns {
		if strings.Contains(w, s) {
			out = append(out, w)
		}
	}
	return out
}

// Results that cannot be read: at 5 hours 59 minutes after the vendor's end nothing has changed; at 6 hours the
// chunk is abandoned, its rows queued with the target excluded, each with a ledger row of kind bad_output, and one
// Warn line names the chunk and the rows.
func TestOutcomeIngestRelease(t *testing.T) {
	logs := &logLines{}
	watch := watchQueued(t)
	h := newTwoBatch(t, func(p *api.Parts) { p.Log = slog.New(logs) })
	watch.h = h
	h.mem.setResults(func(memBatch) ([]core.BatchResult, error) {
		return nil, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "the output file is not ready"}
	})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	if c.State != core.ChunkRunning || c.EndedAt == nil {
		t.Fatalf("chunk after the first read %+v", c)
	}
	ended := *c.EndedAt

	h.clock.at(ended.Add(5*time.Hour + 59*time.Minute))
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || h.rowsIn(t, job.ID, core.RowRunning) != 3 {
		t.Fatalf("chunk at 5 hours 59 minutes %+v", c)
	}
	if n := len(h.ledgerRows(t, job.ID)); n != 0 {
		t.Fatalf("%d ledger rows before the release", n)
	}
	// One Warn line at the read that saw the vendor end; the retries are Debug lines.
	if lines := logs.matching("they are read again at the next poll"); len(lines) != 1 {
		t.Fatalf("Warn lines of a failed read %q", lines)
	}

	h.clock.at(ended.Add(6 * time.Hour))
	h.round(t)
	if c := h.chunkOn(t, job.ID, "fake-a@batch"); c.State != core.ChunkAbandoned {
		t.Fatalf("chunk at 6 hours %+v", c)
	}
	if got := watch.seen(); !slices.Equal(got, []int{3}) {
		t.Fatalf("rows queued with fake-a@batch excluded after each RowsFailed: %v, want [3]", got)
	}
	rows := h.ledgerRows(t, job.ID)
	if len(rows) != 3 {
		t.Fatalf("%d ledger rows, want 3", len(rows))
	}
	for _, r := range rows {
		if r.Status != "error" || r.ErrorKind != core.ErrBadOutput || r.CostUSD != 0 || r.ErrorMessage != "results could not be read for 6 hours" {
			t.Errorf("ledger row %+v", r)
		}
	}
	lines := logs.matching("results could not be read for 6 hours")
	if len(lines) != 1 || !strings.Contains(lines[0], "chunk "+c.ID) || strings.Count(lines[0], c.ID) != 1 ||
		!strings.Contains(lines[0], "3 rows released: the results were not read: ") {
		t.Fatalf("Warn lines %q", lines)
	}
}
