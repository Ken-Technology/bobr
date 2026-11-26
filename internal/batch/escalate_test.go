// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The demo job: 50 rows due in 6 minutes, lanes batch and sync, escalate auto with max_cost_usd 1. With the
// priors (sync 5 s p50 and 20 s p95, so F(50) is 51.25 s; cancel 60 s) its cancel point is 218.75 s after the
// start and its last moment 278.75 s.
const escSpec = `{"operation":"support.reply","within":"6m","lanes":["batch","sync"],"escalate":"auto","max_cost_usd":1}`

// escRoute is small-1's route: tier 0 fake-a on sync and batch, tier 1 fake-b on sync and batch, batch at half
// the sync price.
const escRoute = `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"},` +
	`{"vendor":"fake-b","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]}]}`

// idleExecutor takes sync and flex chunks and runs nothing: their rows stay running, as the test reads them.
type idleExecutor struct{}

func (idleExecutor) Run(context.Context, *batch.Tick, *core.BatchJob, core.BatchChunk) error {
	return nil
}
func (idleExecutor) Wait(context.Context) {}

// newEsc is a sched for escalation: fake-a and fake-b with batch blocks (expected and cancel 1 minute), small-1
// on escRoute, every vendor batch hanging (running) until the test says otherwise, and the sync and flex chunks
// left to exec (idleExecutor when nil). steps are registered before the server is built.
func newEsc(t *testing.T, exec batch.Executor, steps ...func(s *batch.Steps, d batch.Deps)) *sched {
	t.Helper()
	return newEscWith(t, exec, nil, steps...)
}

// newEscWith is newEsc on a server built with tweaks.
func newEscWith(t *testing.T, exec batch.Executor, tweaks []func(*api.Parts), steps ...func(s *batch.Steps, d batch.Deps)) *sched {
	t.Helper()
	if exec == nil {
		exec = idleExecutor{}
	}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Executor = exec })
	for _, set := range steps {
		batch.SetStep(t, set)
	}
	h := newSched(t, `{"expected_minutes":1,"cancel_minutes":1}`, tweaks...)
	h.srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"batch":{"api":"openai","expected_minutes":1,"cancel_minutes":1}}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", escRoute, "--reason", "r")
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 50}})
	return h
}

// fifty are 50 chat rows, r0 to r49.
func fifty() []string {
	rows := make([]string, 50)
	for i := range rows {
		rows[i] = chatRow(fmt.Sprintf("r%d", i))
	}
	return rows
}

// startEsc starts a job of spec with 50 rows and runs the round that sends them as one vendor batch on fake-a.
func (h *sched) startEsc(t *testing.T, spec string) (core.BatchJob, core.BatchChunk) {
	t.Helper()
	job := h.start(t, spec, fifty()...)
	if job.DeadlineAt == nil {
		t.Fatalf("job %+v has no deadline", job)
	}
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkRunning || c.Lane != core.LaneBatch || c.Vendor != "fake-a" || c.Rows != 50 {
		t.Fatalf("chunk %+v", c)
	}
	return job, c
}

// tickAt moves the clock to d after the job's start (its deadline less 6 minutes), makes the job due and runs a
// round.
func (h *sched) tickAt(t *testing.T, job core.BatchJob, d time.Duration) {
	t.Helper()
	h.clock.at(job.DeadlineAt.Add(-6*time.Minute + d))
	sqlExec(t, h.srv, `UPDATE batch_jobs SET next_tick_at = now() - interval '1 minute' WHERE id = $1`, job.ID)
	h.round(t)
}

// chunkOf is one chunk by id.
func (h *sched) chunkOf(t *testing.T, jobID, chunkID string) core.BatchChunk {
	t.Helper()
	for _, c := range h.chunks(t, jobID) {
		if c.ID == chunkID {
			return c
		}
	}
	t.Fatalf("no chunk %s", chunkID)
	return core.BatchChunk{}
}

// rowsOf are the job's rows by seq, without their text.
func (h *sched) rowsOf(t *testing.T, jobID string, n int) []core.BatchRow {
	t.Helper()
	seqs := make([]int64, n)
	for i := range seqs {
		seqs[i] = int64(i)
	}
	rows, err := h.srv.Store.LateRows(context.Background(), jobID, seqs)
	if err != nil || len(rows) != n {
		t.Fatalf("rows: %d, %v", len(rows), err)
	}
	return rows
}

// kinds are the kinds of the job's events, in order.
func (h *sched) kinds(t *testing.T, jobID string) []string {
	t.Helper()
	var out []string
	for _, e := range h.events(t, jobID) {
		out = append(out, e.Kind)
	}
	return out
}

// eventsOfKind are the job's events of kind.
func (h *sched) eventsOfKind(t *testing.T, jobID, kind string) []core.BatchEvent {
	t.Helper()
	var out []core.BatchEvent
	for _, e := range h.events(t, jobID) {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// detail is an event's detail as a map.
func detail(t *testing.T, e core.BatchEvent) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Detail, &m); err != nil {
		t.Fatalf("event %s detail %s: %v", e.Kind, e.Detail, err)
	}
	return m
}

// plannedTargets are the targets of the job's planned events, in order.
func (h *sched) plannedTargets(t *testing.T, jobID string) []string {
	t.Helper()
	var out []string
	for _, e := range h.eventsOfKind(t, jobID, "planned") {
		for _, c := range detail(t, e)["chunks"].([]any) {
			out = append(out, c.(map[string]any)["target"].(string))
		}
	}
	return out
}

// canceledLedger checks that each of the job's calls has one ledger row for its batch attempt: attempt 1 on
// fake-a's batch entry, status error, kind kind, cost 0, external id batch:<chunk>:<seq>.
func (h *sched) canceledLedger(t *testing.T, job core.BatchJob, c core.BatchChunk, kind core.ErrorKind, want int) {
	t.Helper()
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	n := 0
	for _, rows := range ledger {
		for _, r := range rows {
			if r.ErrorKind != kind {
				continue
			}
			n++
			if r.Attempt != 1 || r.Lane != core.LaneBatch || r.Vendor != "fake-a" || r.Status != "error" || r.CostUSD != 0 ||
				!strings.HasPrefix(r.ExternalID, "batch:"+c.ID+":") || strings.HasSuffix(r.ExternalID, ":late") || r.ID != r.CallID {
				t.Errorf("ledger row %+v", r)
			}
		}
	}
	if n != want {
		t.Fatalf("%d ledger rows of kind %s, want %d", n, kind, want)
	}
}

// At its cancel point, and not a second before, a running vendor batch is cancelled once: the chunk canceling
// with error cancel_ahead and one cancel_ahead event. A money rule: the move is the job's opt-in.
func TestCancelPoint(t *testing.T) {
	h := newEsc(t, nil)
	job, c := h.startEsc(t, escSpec)

	h.tickAt(t, job, 218*time.Second)
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("cancelled at 218 s: %d calls", calls)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkRunning || got.Error != "" {
		t.Fatalf("chunk at 218 s %+v", got)
	}

	h.tickAt(t, job, 219*time.Second)
	if calls, cancels, _ := h.mem.counts(); calls != 1 || cancels != 1 {
		t.Fatalf("at 219 s: %d cancel calls, %d taken", calls, cancels)
	}
	got := h.chunkOf(t, job.ID, c.ID)
	if got.State != core.ChunkCanceling || got.Error != core.ChunkCanceledAhead || got.CancelRequestedAt == nil ||
		got.NextPollAt == nil || got.PollEveryS != 30 || got.NextPollAt.Sub(*got.CancelRequestedAt) != 30*time.Second {
		t.Fatalf("chunk at 219 s %+v", got)
	}
	es := h.eventsOfKind(t, job.ID, "cancel_ahead")
	if len(es) != 1 || es[0].ChunkID != c.ID || es[0].Rows != 50 {
		t.Fatalf("cancel_ahead events %+v", es)
	}
	if d := detail(t, es[0]); d["chunk"] != c.ID || d["target"] != "fake-a@batch" || d["rows"] != 50.0 {
		t.Fatalf("cancel_ahead detail %v", d)
	}

	h.tickAt(t, job, 229*time.Second)
	if calls, _, _ := h.mem.counts(); calls != 1 {
		t.Fatalf("a second tick cancelled again: %d calls", calls)
	}
	if n := len(h.eventsOfKind(t, job.ID, "cancel_ahead")); n != 1 {
		t.Fatalf("%d cancel_ahead events", n)
	}
}

// A cancel that finishes with no row answered sends every row to a fast lane at the next poll: queued with
// every batch target of the model excluded, a ledger row each for the cancelled attempt, one escalated event, and
// the next plan puts them on fake-a@sync. The vendor batch ends and its files are deleted.
func TestEscalateWhenCancelFinished(t *testing.T) {
	h := newEsc(t, nil)
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 50}}}
	h.mem.setResults(func(memBatch) ([]core.BatchResult, error) { return nil, nil })
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	h.tickAt(t, job, 250*time.Second) // the first poll after the cancel

	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkEnded || got.EndedAt == nil || got.Error != core.ChunkCanceledAhead {
		t.Fatalf("the cancelled chunk %+v", got)
	}
	if _, _, deletes := h.mem.counts(); deletes != 1 {
		t.Fatalf("the vendor's files were deleted %d times", deletes)
	}
	for _, r := range h.rowsOf(t, job.ID, 50) {
		if r.State != core.RowRunning || r.ChunkID == c.ID || r.Lane != core.LaneSync || r.Attempts != 1 ||
			!slices.Contains(r.Excluded, "fake-a@batch") || !slices.Contains(r.Excluded, "fake-b@batch") ||
			len(r.AttemptLog) != 1 || r.AttemptLog[0].ErrorKind != core.ErrCanceled || r.AttemptLog[0].Lane != core.LaneBatch {
			t.Fatalf("row %d: %+v", r.Seq, r)
		}
	}
	h.canceledLedger(t, job, c, core.ErrCanceled, 50)
	es := h.eventsOfKind(t, job.ID, "escalated")
	if len(es) != 1 || es[0].Rows != 50 || es[0].ChunkID != c.ID {
		t.Fatalf("escalated events %+v", es)
	}
	d := detail(t, es[0])
	if d["chunk"] != c.ID || d["from"] != "fake-a@batch" || d["rows"] != 50.0 || fmt.Sprint(d["lanes"]) != "[sync]" {
		t.Fatalf("escalated detail %v", d)
	}
	if got := h.plannedTargets(t, job.ID); !slices.Equal(got, []string{"fake-a@batch", "fake-a@sync"}) {
		t.Fatalf("planned %v", got)
	}
	want := []string{"started", "planned", "submitted", "cancel_ahead", "escalated", "planned"}
	if got := h.kinds(t, job.ID); !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("events %v, want them to end %v", got, want)
	}
}

// A cancel that never finishes: at 278 s the rows still wait in the vendor batch; at 279 s, the last moment, they
// are escalated and the chunk is abandoned.
func TestEscalateAtLastMoment(t *testing.T) {
	h := newEsc(t, nil)
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	h.tickAt(t, job, 250*time.Second)
	h.tickAt(t, job, 278*time.Second)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE chunk_id = $1 AND state = 'running'`, c.ID); n != 50 {
		t.Fatalf("%d rows running in the vendor batch at 278 s, want 50", n)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkCanceling {
		t.Fatalf("chunk at 278 s %+v", got)
	}

	h.tickAt(t, job, 279*time.Second)
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkAbandoned || got.EndedAt != nil || got.Error != core.ChunkCanceledAhead {
		t.Fatalf("chunk at 279 s %+v", got)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'running' AND lane = 'sync'`, job.ID); n != 50 {
		t.Fatalf("%d rows on sync at 279 s, want 50", n)
	}
	if es := h.eventsOfKind(t, job.ID, "escalated"); len(es) != 1 || es[0].Rows != 50 {
		t.Fatalf("escalated events %+v", es)
	}
	h.canceledLedger(t, job, c, core.ErrCanceled, 50)
	if calls, _, _ := h.mem.counts(); calls != 1 {
		t.Fatalf("%d cancel calls", calls)
	}
}

// A cancel that returns 10 finished rows: those 10 succeed with their batch answer, billed; the other 40 are
// escalated.
func TestEscalateTakesFinishedRows(t *testing.T) {
	h := newEsc(t, nil)
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 50, Done: 10}}}
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		var out []core.BatchResult
		for i, it := range b.Items {
			if i < 10 {
				out = append(out, memAnswer(it))
			} else {
				out = append(out, core.BatchResult{CustomID: it.CustomID, Status: "canceled"})
			}
		}
		return out, nil
	})
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	h.tickAt(t, job, 250*time.Second)

	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'succeeded' AND lane = 'batch'
		AND chunk_id = $2 AND result IS NOT NULL AND seq < 10`, job.ID, c.ID); n != 10 {
		t.Fatalf("%d rows answered by the cancel, want 10", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'running' AND lane = 'sync'
		AND seq >= 10`, job.ID); n != 40 {
		t.Fatalf("%d rows escalated to sync, want 40", n)
	}
	if es := h.eventsOfKind(t, job.ID, "escalated"); len(es) != 1 || es[0].Rows != 40 {
		t.Fatalf("escalated events %+v", es)
	}
	h.canceledLedger(t, job, c, core.ErrCanceled, 40)
	ok := 0
	for _, rows := range h.ledger(t, job.ID) {
		for _, r := range rows {
			if r.Status == "ok" {
				ok++
				if r.Lane != core.LaneBatch || r.Attempt != 1 || !near(r.CostUSD, batchCost) {
					t.Errorf("answer's ledger row %+v", r)
				}
			}
		}
	}
	if ok != 10 {
		t.Fatalf("%d answers in the ledger, want 10", ok)
	}
	if j := h.getJob(t, job.ID); !near(j.ByLane[core.LaneBatch].CostUSD, 10*batchCost) || j.ByLane[core.LaneBatch].Rows != 10 {
		t.Fatalf("job %+v", j)
	}
}

// With escalate never, and with escalate not set, a late vendor batch keeps its rows: no cancel, no escalation,
// and past the deadline no row fails. A money rule: a late batch never spends more unless the job opted in.
func TestEscalateNever(t *testing.T) {
	h := newEsc(t, nil)
	var jobs []core.BatchJob
	for _, spec := range []string{
		`{"operation":"support.reply","within":"6m","lanes":["batch","sync"],"escalate":"never"}`,
		`{"operation":"support.reply","within":"6m","lanes":["batch","sync"]}`,
	} {
		jobs = append(jobs, h.start(t, spec, fifty()...))
	}
	h.round(t)
	for _, d := range []time.Duration{219 * time.Second, 279 * time.Second, 361 * time.Second, time.Hour} {
		for _, job := range jobs {
			sqlExec(t, h.srv, `UPDATE batch_jobs SET next_tick_at = now() - interval '1 minute' WHERE id = $1`, job.ID)
		}
		h.tickAt(t, jobs[0], d)
	}
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("%d cancel calls", calls)
	}
	for _, job := range jobs {
		c := h.onlyChunk(t, job.ID)
		if c.State != core.ChunkRunning || c.Error != "" {
			t.Fatalf("chunk %+v", c)
		}
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE chunk_id = $1 AND state = 'running'`, c.ID); n != 50 {
			t.Fatalf("%d rows waiting in the vendor batch, want 50", n)
		}
		if j := h.getJob(t, job.ID); j.State != core.JobRunning || j.Counts.Failed != 0 {
			t.Fatalf("job %+v", j)
		}
		for _, kind := range []string{"cancel_ahead", "escalated", "budget_exceeded"} {
			if es := h.eventsOfKind(t, job.ID, kind); len(es) != 0 {
				t.Fatalf("%s events %+v", kind, es)
			}
		}
	}
}

// A job that allows no lane faster than batch is not escalated: its rows wait for their batch.
func TestNoFastLane(t *testing.T) {
	h := newEsc(t, nil)
	job, c := h.startEsc(t, `{"operation":"support.reply","within":"6m","lanes":["batch"],"escalate":"auto","max_cost_usd":1}`)
	for _, d := range []time.Duration{219 * time.Second, 279 * time.Second, 361 * time.Second} {
		h.tickAt(t, job, d)
	}
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("%d cancel calls", calls)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkRunning || got.Error != "" {
		t.Fatalf("chunk %+v", got)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE chunk_id = $1 AND state = 'running'`, c.ID); n != 50 {
		t.Fatalf("%d rows waiting in the vendor batch, want 50", n)
	}
	if es := h.eventsOfKind(t, job.ID, "escalated"); len(es) != 0 {
		t.Fatalf("escalated events %+v", es)
	}
}

// refusingCapper refuses every escalation, as the cost cap does when the move would pass max_cost_usd.
type refusingCapper struct{ asked atomic.Int32 }

const capMessage = "the move would take the job past its max_cost_usd of 1"

func (*refusingCapper) AtStart(context.Context, *batch.Tick, *core.BatchJob) error { return nil }

func (c *refusingCapper) BeforeEscalation(_ context.Context, _ *batch.Tick, _ *core.BatchJob, usd float64) error {
	c.asked.Add(1)
	if usd <= 0 {
		return fmt.Errorf("asked with %v", usd)
	}
	return &core.VendorError{Kind: core.ErrBudget, Message: capMessage}
}

// When the Capper refuses, the vendor batch is not cancelled: the chunk is held, with one budget_exceeded event
// holding the Capper's message. At the deadline it is cancelled once and abandoned, its 50 rows fail with kind
// budget, each with a ledger row, and no sync chunk was ever planned. A money rule: escalation never passes the
// job's cost cap.
func TestCapperRefuses(t *testing.T) {
	capper := &refusingCapper{}
	h := newEsc(t, nil, func(s *batch.Steps, _ batch.Deps) { s.Capper = capper })
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	h.tickAt(t, job, 229*time.Second)
	h.tickAt(t, job, 300*time.Second)
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("%d cancel calls before the deadline", calls)
	}
	if n := capper.asked.Load(); n != 1 {
		t.Fatalf("the Capper was asked %d times", n)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkRunning || got.Error != core.ChunkHeld {
		t.Fatalf("chunk %+v", got)
	}
	es := h.eventsOfKind(t, job.ID, "budget_exceeded")
	if len(es) != 1 || es[0].Rows != 50 || es[0].ChunkID != c.ID {
		t.Fatalf("budget_exceeded events %+v", es)
	}
	if d := detail(t, es[0]); d["chunk"] != c.ID || d["rows"] != 50.0 || d["message"] != capMessage || d["est_usd"].(float64) <= 0 {
		t.Fatalf("budget_exceeded detail %v", d)
	}

	h.tickAt(t, job, 361*time.Second)
	if calls, cancels, _ := h.mem.counts(); calls != 1 || cancels != 1 {
		t.Fatalf("at the deadline: %d cancel calls, %d taken", calls, cancels)
	}
	got := h.chunkOf(t, job.ID, c.ID)
	if got.State != core.ChunkAbandoned || got.CancelRequestedAt == nil || got.EndedAt != nil || got.NextPollAt == nil {
		t.Fatalf("chunk at the deadline %+v", got)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'budget'
		AND attempts = 1`, job.ID); n != 50 {
		t.Fatalf("%d rows failed with kind budget, want 50", n)
	}
	h.canceledLedger(t, job, c, core.ErrBudget, 50)
	if cs := h.chunks(t, job.ID); len(cs) != 1 {
		t.Fatalf("chunks %+v", cs)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Failed != 50 {
		t.Fatalf("job %+v", j)
	}
	h.tickAt(t, job, 371*time.Second)
	if calls, _, _ := h.mem.counts(); calls != 1 {
		t.Fatalf("%d cancel calls after the deadline", calls)
	}
}

// firstRowPlanner plans only the job's row 0, on fake-a@sync; every other row stays queued.
type firstRowPlanner struct{}

func (firstRowPlanner) Plan(in core.BatchPlanInput) core.BatchPlan {
	plan := core.BatchPlan{Assignments: []core.Assignment{}, Targets: []core.PlanTotal{}}
	for _, g := range in.Groups {
		for _, r := range g.Rows {
			if r.Seq == 0 {
				plan.Assignments = append(plan.Assignments, core.Assignment{Target: core.TargetKey{Vendor: "fake-a",
					VendorModel: "small-1", Lane: core.LaneSync}, Model: g.Model, Rows: []int64{0}})
				plan.Rows++
			}
		}
	}
	return plan
}

// At the deadline the rows still queued fail with kind expired and get no ledger row (no attempt was made); a row
// running on a sync chunk is not touched.
func TestDeadlineExpiresQueued(t *testing.T) {
	h := newEsc(t, nil, func(s *batch.Steps, _ batch.Deps) { s.Planner = firstRowPlanner{} })
	job := h.start(t, escSpec, chatRows("a", "b", "c", "d", "e")...)
	h.round(t)
	h.tickAt(t, job, 359*time.Second)
	if n := h.rowsIn(t, job.ID, core.RowQueued); n != 4 {
		t.Fatalf("%d rows queued before the deadline, want 4", n)
	}

	h.tickAt(t, job, 361*time.Second)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'expired'
		AND error_message = $2 AND attempts = 0`, job.ID, "the deadline passed before the row ran"); n != 4 {
		t.Fatalf("%d rows expired, want 4", n)
	}
	if state, _, _, _, _ := rowOf(t, h, job.ID, "a"); state != string(core.RowRunning) {
		t.Fatalf("the row on sync is %s", state)
	}
	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1`, job.ID); n != 0 {
		t.Fatalf("%d ledger rows, want none", n)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobRunning || j.Counts.Failed != 4 || j.Counts.Running != 1 {
		t.Fatalf("job %+v", j)
	}
}

// The package's steps hold the escalator, not the default that does nothing.
func TestEscalatorStepRegistered(t *testing.T) {
	env := newEnv(t, deps())
	if got := fmt.Sprintf("%T", env.Steps.Escalator); got != "batch.escalator" {
		t.Fatalf("the Escalator step is %s", got)
	}
}

// The job's explain reads as the demo does: planned on fake-a@batch, submitted, cancel_ahead, escalated (50
// rows, then planned on fake-a@sync), completed, in that order; the results show lane sync.
func TestEscalationExplain(t *testing.T) {
	h := newEsc(t, answerExecutor{})
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 50}}}
	h.mem.setResults(func(memBatch) ([]core.BatchResult, error) { return nil, nil })
	job, _ := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	h.tickAt(t, job, 250*time.Second)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 50 {
		t.Fatalf("job %+v", j)
	}
	want := []string{"started", "planned", "submitted", "cancel_ahead", "escalated", "planned", "completed"}
	if got := h.kinds(t, job.ID); !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("events %v, want them to end %v", got, want)
	}
	if got := h.plannedTargets(t, job.ID); !slices.Equal(got, []string{"fake-a@batch", "fake-a@sync"}) {
		t.Fatalf("planned %v", got)
	}
	for _, r := range h.results(t, job.ID) {
		if r.State != core.RowSucceeded || r.Lane != core.LaneSync || len(r.Attempts) != 2 || r.Attempts[0].ErrorKind != core.ErrCanceled ||
			r.Attempts[0].Lane != core.LaneBatch || r.Attempts[1].Lane != core.LaneSync || r.Attempts[1].Status != "ok" {
			t.Fatalf("result %+v", r)
		}
	}
}

// skewCleaner is a Cleaner that, in a round it is armed for, moves the clock on by skew after the round read its
// time: the round's jobs then read a later time than its Late step, as in a round with many jobs, or a slow one.
type skewCleaner struct {
	clock *shiftClock
	skew  atomic.Int64
}

func (c *skewCleaner) Clean(context.Context, *batch.Tick) error {
	if d := c.skew.Swap(0); d != 0 {
		c.clock.add(time.Duration(d))
	}
	return nil
}

// A vendor batch cancelled ahead is escalation's alone: when its next poll falls due between the round's Late
// step and the job's own poll, the job's poll leaves it, and the next Late round moves its unanswered rows to a
// fast lane. The job's ingest never fails them. A money rule: the rows of a job that opted into escalate auto
// reach a fast lane.
func TestJobPollLeavesCancelAheadToLate(t *testing.T) {
	cleaner := &skewCleaner{}
	h := newEsc(t, nil, func(s *batch.Steps, _ batch.Deps) { s.Cleaner = cleaner })
	cleaner.clock = h.clock
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 50}}}
	h.mem.setResults(func(memBatch) ([]core.BatchResult, error) { return nil, nil })
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second) // cancelled ahead: its next poll is at 249 s
	reads := h.mem.reads()

	// The round's Late step reads 240 s, when the chunk is not due; the job reads 260 s, when it is.
	cleaner.skew.Store(int64(20 * time.Second))
	h.tickAt(t, job, 240*time.Second)
	if got := h.mem.reads(); got != reads {
		t.Fatalf("the job's poll read the vendor batch cancelled ahead %d times", got-reads)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkCanceling || got.EndedAt != nil || got.PollEveryS != 30 {
		t.Fatalf("chunk after the job's poll %+v", got)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE chunk_id = $1 AND state = 'running'`, c.ID); n != 50 {
		t.Fatalf("%d rows still in the vendor batch, want 50", n)
	}

	h.tickAt(t, job, 265*time.Second)
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkEnded {
		t.Fatalf("chunk after the Late round %+v", got)
	}
	if n := h.rowsIn(t, job.ID, core.RowFailed); n != 0 {
		t.Fatalf("%d rows failed", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'running' AND lane = 'sync'`, job.ID); n != 50 {
		t.Fatalf("%d rows escalated to sync, want 50", n)
	}
	if es := h.eventsOfKind(t, job.ID, "escalated"); len(es) != 1 || es[0].Rows != 50 {
		t.Fatalf("escalated events %+v", es)
	}
	h.canceledLedger(t, job, c, core.ErrCanceled, 50)
}

// flakyCapper cannot answer the first time it is asked (an error that is not a refusal), then allows.
type flakyCapper struct{ asked atomic.Int32 }

func (*flakyCapper) AtStart(context.Context, *batch.Tick, *core.BatchJob) error { return nil }

func (c *flakyCapper) BeforeEscalation(context.Context, *batch.Tick, *core.BatchJob, float64) error {
	if c.asked.Add(1) == 1 {
		return errors.New("the job's cost so far was not read")
	}
	return nil
}

// A Capper error that is not a refusal (a *core.VendorError of kind budget) holds nothing: that round the vendor
// batch is not cancelled and no budget_exceeded event is written, and the next round asks again and cancels.
func TestCapperErrorAsksAgain(t *testing.T) {
	capper := &flakyCapper{}
	h := newEsc(t, nil, func(s *batch.Steps, _ batch.Deps) { s.Capper = capper })
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("%d cancel calls after a Capper error", calls)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkRunning || got.Error != "" {
		t.Fatalf("chunk after a Capper error %+v", got)
	}
	if es := h.eventsOfKind(t, job.ID, "budget_exceeded"); len(es) != 0 {
		t.Fatalf("budget_exceeded events %+v", es)
	}

	h.tickAt(t, job, 229*time.Second)
	if calls, cancels, _ := h.mem.counts(); calls != 1 || cancels != 1 {
		t.Fatalf("the next round: %d cancel calls, %d taken", calls, cancels)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkCanceling || got.Error != core.ChunkCanceledAhead {
		t.Fatalf("chunk after the next round %+v", got)
	}
	if n := capper.asked.Load(); n != 2 {
		t.Fatalf("the Capper was asked %d times", n)
	}
}
