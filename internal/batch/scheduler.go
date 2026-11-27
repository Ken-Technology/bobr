// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The scheduler: one round of the batch.scheduler job. A round leases the due jobs, and for each one cancels it,
// or polls its vendor batches, plans its queued rows, submits the chunks and finishes it. It never sleeps and
// never waits for a call: the executor runs sync and flex calls in its own goroutines.

const (
	jobLease      = 60 * time.Second
	pollLease     = 5 * time.Minute
	pollFirst     = 30 * time.Second
	pollMax       = 5 * time.Minute
	jobsPerRound  = 50
	chunksPerPoll = 20
	rowsPerRound  = 50_000
)

// The events the scheduler writes; eventCanceled is in jobs.go.
const (
	eventTakenOver = "taken_over"
	eventPlanned   = "planned"
	eventSubmitted = "submitted"
	eventCompleted = "completed"
)

// msgRowNotOpened is the error of a row whose stored text does not open; it never holds the text.
const msgRowNotOpened = "the row's stored text could not be opened"

// customID is bobr's custom id of a row's attempt: "r" + seq in base 36 + "-" + attempt.
func customID(seq int64, attempt int) string {
	return "r" + strconv.FormatInt(seq, 36) + "-" + strconv.Itoa(attempt)
}

// parseCustomID reads one back; false when s is not one.
func parseCustomID(s string) (seq int64, attempt int, ok bool) {
	rest, found := strings.CutPrefix(s, "r")
	if !found {
		return 0, 0, false
	}
	seqText, attemptText, found := strings.Cut(rest, "-")
	if !found {
		return 0, 0, false
	}
	seq, err := strconv.ParseInt(seqText, 36, 64)
	if err != nil || seq < 0 {
		return 0, 0, false
	}
	attempt, err = strconv.Atoi(attemptText)
	if err != nil || attempt < 1 || customID(seq, attempt) != s { // only the form customID writes
		return 0, 0, false
	}
	return seq, attempt, true
}

// tick is a Tick of e at now, with the bound API and its parts when the server has bound it.
func (e *Env) tick(now time.Time) *Tick {
	t := &Tick{API: e.API(), Env: e, Now: now, Node: e.Node}
	if t.API != nil {
		t.Parts = t.API.Parts()
	}
	return t
}

func (t *Tick) clock() core.Clock {
	if t.Parts.Clock != nil {
		return t.Parts.Clock
	}
	return t.Env.Clock
}

func (t *Tick) registry() *registry.Memory {
	if t.Parts.Registry != nil {
		return t.Parts.Registry
	}
	return t.Env.Registry
}

// round is one run of the batch.scheduler job.
func (b *Batch) round(ctx context.Context, a *api.API) error {
	if a == nil {
		return errors.New("batch: a scheduler round needs the server's API")
	}
	t := &Tick{API: a, Parts: a.Parts(), Env: b.env, Node: b.env.Node}
	t.Now = t.clock().Now().UTC()
	ctx = withRoundPredictions(ctx)
	b.guard(t, "cleaner", func() error { return b.env.Steps.Cleaner.Clean(ctx, t) })
	b.guard(t, "late", func() error { return b.env.Steps.Escalator.Late(ctx, t) })
	leased, err := t.store().TakeDueJobs(ctx, t.Node, t.Now, jobLease, jobsPerRound)
	if err != nil {
		return fmt.Errorf("batch: take the due jobs: %w", err)
	}
	for _, lj := range leased {
		if err := ctx.Err(); err != nil {
			return err // the server stops: the leases lapse and another process goes on
		}
		jt := *t
		jt.Now = t.clock().Now().UTC()
		b.runJob(ctx, &jt, lj)
	}
	return nil
}

// guard runs a step that is not one job's, logging its error or panic at Warn.
func (b *Batch) guard(t *Tick, step string, fn func() error) {
	defer func() {
		if recover() != nil {
			t.log().Warn("batch: a scheduler step panicked", "step", step, "stack", string(debug.Stack()))
		}
	}()
	if err := fn(); err != nil {
		t.log().Warn("batch: a scheduler step failed", "step", step, "err", err)
	}
}

// runJob runs the phases of one leased job in order. The job is its own failure boundary: a panic is logged at
// Warn with the job id and the round goes on with the next job; a phase's error is logged with the phase and
// the job, and the job's round goes on.
func (b *Batch) runJob(ctx context.Context, t *Tick, lj core.LeasedJob) {
	job := &lj.Job
	defer func() {
		if recover() != nil {
			// The stack names the step; the panic value is never logged, as it might hold row text.
			t.log().Warn("batch: a job's round panicked", "job", job.ID, "stack", string(debug.Stack()))
		}
	}()
	phase := func(name string, fn func() error) {
		if err := fn(); err != nil && ctx.Err() == nil {
			t.log().Warn("batch: a scheduler step failed", "step", name, "job", job.ID, "err", err)
		}
	}
	phase("lease", func() error { return t.lease(ctx, job, lj.From) })
	if job.State == core.JobCanceling {
		phase("cancel", func() error { return t.cancel(ctx, job) })
	} else {
		phase("poll", func() error { return t.poll(ctx, job) })
		phase("escalate", func() error { return t.escalate(ctx, job) })
		phase("plan", func() error { return t.plan(ctx, job) })
		lost := false
		phase("submit", func() (err error) { lost, err = t.submit(ctx, job); return err })
		if lost {
			t.log().Warn("batch: another process took the job's lease; its round stops here", "job", job.ID)
			return
		}
		phase("finish", func() error { return t.finish(ctx, job) })
	}
	phase("renew", func() error { return t.renew(ctx, job) })
}

// lease writes taken_over and tells the Recoverer of a job taken from another process, then gives every leased
// job to the Recoverer.
func (t *Tick) lease(ctx context.Context, job *core.BatchJob, from string) error {
	var errs []error
	if from != "" {
		t.event(ctx, job.ID, eventTakenOver, 0, map[string]string{"from": from, "to": t.Node})
		errs = append(errs, t.Env.Steps.Recoverer.Taken(ctx, t, job, from))
	}
	errs = append(errs, t.Env.Steps.Recoverer.Each(ctx, t, job))
	return errors.Join(errs...)
}

// cancel does one round of a canceling job: its vendor batches cancelled and ingested, its chunks never sent
// ended, and the job canceled once no chunk is in flight (cancel.go).
func (t *Tick) cancel(ctx context.Context, job *core.BatchJob) error {
	return cancelJob(ctx, t, job)
}

// poll reads the status of each of the job's vendor batches that is due, under a poll lease.
func (t *Tick) poll(ctx context.Context, job *core.BatchJob) error {
	chunks, err := t.store().TakePollableChunks(ctx, job.ID, t.Now, pollLease, chunksPerPoll)
	if err != nil || len(chunks) == 0 {
		return err
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range chunks {
		errs = append(errs, t.pollChunk(ctx, job, snap, c))
	}
	return errors.Join(errs...)
}

// pollChunk reads one vendor batch's status and acts on it. An error reading it changes no row: the next poll,
// backed off, tries again.
func (t *Tick) pollChunk(ctx context.Context, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk) error {
	_, a := batchAPI(t.Env, snap.Vendors[c.Vendor])
	if a == nil {
		return errors.Join(fmt.Errorf("chunk %s: vendor %s has no batch API bobr can use", c.ID, c.Vendor), t.nextPoll(ctx, c, false))
	}
	tg, err := vendorTarget(t, snap, c)
	if err != nil {
		return errors.Join(fmt.Errorf("chunk %s: %w", c.ID, err), t.nextPoll(ctx, c, false))
	}
	st, err := a.Status(ctx, tg, core.VendorBatchRef{ID: c.VendorBatchID, Files: c.VendorFiles})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return errors.Join(fmt.Errorf("chunk %s: the vendor batch's status: %s", c.ID, redact.Text(err.Error(), tg.APIKey)), t.nextPoll(ctx, c, false))
	}
	if err := t.Env.Steps.Outcome.Polled(ctx, t, job, c, st); err != nil {
		t.log().Warn("batch: a scheduler step failed", "step", "polled", "job", job.ID, "err", err)
	}
	counts := vendorCounts(st, c.Rows)
	switch st.State {
	case "ended", "expired", "canceled":
		if c.EndedAt == nil { // set once, before the first read: failed reads are retried from it
			moved, err := t.store().MoveChunk(ctx, c.ID, c.State, c.State, core.ChunkMove{EndedAt: &t.Now})
			if err != nil {
				return ignoreConflict(err)
			}
			c = *moved
		}
		if err := ingest(ctx, t, job, c); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return t.Env.Steps.Outcome.IngestFailed(ctx, t, job, c, err)
		}
		return nil
	case "failed":
		msg := cut(redact.Text(cmp.Or(st.Message, "the vendor batch failed"), tg.APIKey), maxMessage)
		moved, err := t.store().MoveChunk(ctx, c.ID, c.State, core.ChunkFailed, core.ChunkMove{Error: &msg, EndedAt: &t.Now, Counts: &counts})
		if err != nil {
			return ignoreConflict(err)
		}
		return t.failChunkRows(ctx, job, snap, moved, tg, core.ErrServer, msg, nil)
	}
	changed := c.Counts == (core.RowCounts{}) || int64(st.Done) != c.Counts.Succeeded // the first read counts as a change
	if counts != c.Counts {
		if _, err := t.store().MoveChunk(ctx, c.ID, c.State, c.State, core.ChunkMove{Counts: &counts}); err != nil {
			return ignoreConflict(err)
		}
	}
	return t.nextPoll(ctx, c, changed)
}

// nextPoll sets the chunk's next poll: in 30 seconds after a change, else at twice its interval, at most 5 minutes.
func (t *Tick) nextPoll(ctx context.Context, c core.BatchChunk, changed bool) error {
	every := pollFirst
	if !changed {
		every = min(max(time.Duration(c.PollEveryS)*time.Second, pollFirst)*2, pollMax)
	}
	return t.store().SetChunkPoll(ctx, c.ID, t.Now.Add(every), int(every/time.Second))
}

// vendorCounts are a chunk's counts as a vendor batch's status gives them; Total is the chunk's rows when the
// vendor gives none.
func vendorCounts(st core.VendorBatchStatus, rows int) core.RowCounts {
	c := core.RowCounts{Total: int64(cmp.Or(st.Total, rows)), Succeeded: int64(st.Done), Failed: int64(st.Failed)}
	c.Running = max(c.Total-c.Succeeded-c.Failed, 0)
	return c
}

// failChunkRows records a failed attempt, with kind and msg and cost 0, for each row still running in a failed
// chunk and hands them to the Outcome step; in a canceling job they are canceled instead. ve, when set, is the
// vendor's own answer (failRows). Every admission left for the chunk is settled with 0.
func (t *Tick) failChunkRows(ctx context.Context, job *core.BatchJob, snap *core.Snapshot, c *core.BatchChunk, tg core.Target,
	kind core.ErrorKind, msg string, ve *core.VendorError) error {
	defer settleRest(c.ID)
	all, err := t.store().ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	var rows []core.BatchRow
	for _, r := range all {
		if r.State == core.RowRunning && r.ChunkID == c.ID {
			rows = append(rows, r)
		}
	}
	return newRecorder(t, job, snap, c, tg, rows).failRows(ctx, rows, kind, msg, ve)
}

// escalate gives the job's running vendor batches to the Escalator.
func (t *Tick) escalate(ctx context.Context, job *core.BatchJob) error {
	running, err := t.store().ListChunks(ctx, job.ID, core.ChunkRunning)
	if err != nil {
		return err
	}
	running = slices.DeleteFunc(running, func(c core.BatchChunk) bool { return c.Lane != core.LaneBatch })
	return t.Env.Steps.Escalator.Escalate(ctx, t, job, running)
}

// plan plans the job's queued rows and cuts their chunks. A job whose operation now says no_batch plans nothing:
// its queued rows fail, and their text goes.
func (t *Tick) plan(ctx context.Context, job *core.BatchJob) error {
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	rows, err := t.store().QueuedRows(ctx, job.ID, rowsPerRound)
	if err != nil || len(rows) == 0 {
		return err
	}
	if op, ok := snap.Operations[job.Operation]; ok && op.NoBatch {
		moves := make([]core.RowMove, len(rows))
		for i, r := range rows {
			moves[i] = core.RowMove{Seq: r.Seq, From: core.RowQueued, To: core.RowFailed, ErrorKind: core.ErrBadRequest,
				ErrorMessage: reasonBatchRefused, DropText: true}
		}
		_, err := t.store().MoveRows(ctx, job.ID, moves)
		return err
	}
	if job.Open && t.Env.Steps.Spooler.Wait(t, job, rows) {
		return nil
	}
	in, _, failed, sensitive := planInput(ctx, t, job, snap, rows)
	var errs []error
	if len(failed) > 0 {
		errs = append(errs, t.Env.Steps.Outcome.RowsFailed(ctx, t, job, failed))
	}
	if len(in.Groups) == 0 {
		return errors.Join(errs...)
	}
	plan := t.Env.Steps.Planner.Plan(in)
	if len(sensitive) > 0 {
		// Marked before any chunk holds them, so no crash sends one unmarked.
		var moves []core.RowMove
		for _, r := range rows {
			if sensitive[r.Seq] {
				moves = append(moves, core.RowMove{Seq: r.Seq, From: core.RowQueued, To: core.RowQueued, Sensitive: true})
			}
		}
		if _, err := t.store().MoveRows(ctx, job.ID, moves); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	return errors.Join(append(errs, t.makeChunks(ctx, job, plan))...)
}

// plannedChunk is one chunk in a planned event.
type plannedChunk struct {
	ChunkID string `json:"chunk_id"`
	Target  string `json:"target"`
	Rows    int    `json:"rows"`
}

// makeChunks makes one planned chunk per assignment and writes the planned event.
func (t *Tick) makeChunks(ctx context.Context, job *core.BatchJob, plan core.BatchPlan) error {
	var errs []error
	made := []plannedChunk{}
	rows := 0
	for _, a := range plan.Assignments {
		c := core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: job.Project, Lane: a.Target.Lane, Model: a.Model,
			Vendor: a.Target.Vendor, VendorModel: a.Target.VendorModel, Tier: a.Tier, EstUSD: a.EstUSD}
		out, err := t.store().CreateChunk(ctx, c, a.Rows)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if out != nil {
			made = append(made, plannedChunk{ChunkID: out.ID, Target: a.Target.String(), Rows: out.Rows})
			rows += out.Rows
		}
	}
	if len(made) > 0 {
		t.event(ctx, job.ID, eventPlanned, rows, map[string]any{"chunks": made})
	}
	return errors.Join(errs...)
}

// submit sends the job's planned chunks: vendor batches through their adapter, sync and flex chunks to the
// Executor. It renews the job's lease first; lost is true when another process holds it.
func (t *Tick) submit(ctx context.Context, job *core.BatchJob) (lost bool, err error) {
	planned, err := t.store().ListChunks(ctx, job.ID, core.ChunkPlanned)
	if err != nil || len(planned) == 0 {
		return false, err
	}
	now := t.clock().Now().UTC()
	ok, err := t.store().RenewJobLease(ctx, job.ID, t.Node, now, jobLease, now.Add(t.Env.Tick))
	if err != nil || !ok {
		return !ok && err == nil, err
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return false, err
	}
	var errs []error
	for _, c := range planned {
		if c.Lane == core.LaneBatch {
			errs = append(errs, t.submitBatch(ctx, job, snap, c))
			continue
		}
		moved, err := t.store().MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkRunning, core.ChunkMove{SubmittedAt: &t.Now})
		if err != nil {
			errs = append(errs, ignoreConflict(err))
			continue
		}
		errs = append(errs, t.Env.Steps.Executor.Run(ctx, t, job, *moved))
	}
	return false, errors.Join(errs...)
}

// submitBatch sends one planned chunk as a vendor batch with the vendor's own key: each row prepared as a call
// is, admitted once, then the rows in the Orderer's order, warmed, and sent. The vendor batch id is stored in
// the same write that marks the chunk running; a chunk left submitting is found again by recovery.
func (t *Tick) submitBatch(ctx context.Context, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk) error {
	moved, err := t.store().MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkSubmitting, core.ChunkMove{})
	if err != nil {
		return ignoreConflict(err) // another process took it
	}
	c = *moved
	vb, a := batchAPI(t.Env, snap.Vendors[c.Vendor])
	if a == nil {
		return t.failSubmit(ctx, job, snap, c, core.Target{}, &core.VendorError{Kind: core.ErrBadRequest,
			Message: "vendor " + c.Vendor + " has no batch API bobr can use"})
	}
	tg, err := vendorTarget(t, snap, c)
	if err != nil {
		return t.failSubmit(ctx, job, snap, c, core.Target{}, err)
	}
	rows, err := t.store().ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	// A refused row whose record failed does not stop the others: they are sent, and the error is told.
	sends, admitErr := newRecorder(t, job, snap, &c, tg, rows).admit(ctx, vb, rows)
	if len(sends) == 0 {
		if admitErr != nil {
			return admitErr // its refused rows are not all recorded: the chunk stays submitting for recovery
		}
		_, err := t.store().MoveChunk(ctx, c.ID, core.ChunkSubmitting, core.ChunkEnded, core.ChunkMove{EndedAt: &t.Now})
		return ignoreConflict(err)
	}
	sends = t.order(job, sends)
	items, sent := make([]core.BatchItem, len(sends)), make([]core.BatchRow, len(sends))
	for i, p := range sends {
		items[i], sent[i] = p.Item, p.Row
	}
	t.Env.Steps.Warmer.Warm(ctx, t, job, &c, sent, items)
	ref, err := a.Submit(ctx, tg, vb, c.ID, items)
	if err != nil {
		if ctx.Err() != nil {
			return admitErr // stopped mid-send: the chunk stays submitting for recovery to find
		}
		return errors.Join(admitErr, t.failSubmit(ctx, job, snap, c, tg, err))
	}
	now := t.clock().Now().UTC()
	next, every := now.Add(pollFirst), int(pollFirst/time.Second)
	if _, err := t.store().MoveChunk(ctx, c.ID, core.ChunkSubmitting, core.ChunkRunning, core.ChunkMove{VendorBatchID: &ref.ID,
		VendorFiles: ref.Files, SubmittedAt: &now, NextPollAt: &next, PollEveryS: &every}); err != nil {
		return errors.Join(admitErr, fmt.Errorf("chunk %s: its vendor batch was sent but not recorded; recovery finds it: %w", c.ID, err))
	}
	t.event(ctx, job.ID, eventSubmitted, len(items), map[string]string{"vendor_batch_id": ref.ID}, c.ID)
	return admitErr
}

// order is sends in the order the Orderer answers; in their own order when its answer is not a permutation.
func (t *Tick) order(job *core.BatchJob, sends []prepared) []prepared {
	items := make([]core.BatchItem, len(sends))
	for i, p := range sends {
		items[i] = p.Item
	}
	perm := t.Env.Steps.Orderer.Order(items)
	out := make([]prepared, 0, len(sends))
	used := make([]bool, len(sends))
	for _, i := range perm {
		if i < 0 || i >= len(sends) || used[i] {
			break
		}
		used[i] = true
		out = append(out, sends[i])
	}
	if len(perm) != len(sends) || len(out) != len(sends) {
		t.log().Warn("batch: the Orderer did not answer a permutation; the rows go in their own order", "job", job.ID)
		return sends
	}
	return out
}

// failSubmit moves a chunk whose submit failed to failed, with err's message redacted with the target's key, and
// records a failed attempt of err's kind for every row still running in it before the Outcome step. A vendor's
// own answer (a *core.VendorError with an HTTP status) reaches each row's ledger row as the call pipeline keeps it.
func (t *Tick) failSubmit(ctx context.Context, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk, tg core.Target, err error) error {
	kind, msg := kindOf(err), cut(redact.Text(errText(err), tg.APIKey), maxMessage)
	t.log().Warn("batch: a vendor batch was not sent", "job", job.ID, "chunk", c.ID, "vendor", c.Vendor, "kind", kind, "err", msg)
	moved, mErr := t.store().MoveChunk(ctx, c.ID, core.ChunkSubmitting, core.ChunkFailed, core.ChunkMove{Error: &msg, EndedAt: &t.Now})
	if mErr != nil {
		return ignoreConflict(mErr)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.HTTPStatus == 0 {
		ve = nil
	}
	return t.failChunkRows(ctx, job, snap, moved, tg, kind, msg, ve)
}

// finish completes a running job that takes no more rows and whose rows are all terminal.
func (t *Tick) finish(ctx context.Context, job *core.BatchJob) error {
	fresh, err := t.store().GetBatchJob(ctx, job.Project, job.ID)
	if err != nil {
		return err
	}
	*job = *fresh
	if c := job.Counts; job.State != core.JobRunning || job.Open || c.Total == 0 || c.Queued > 0 || c.Running > 0 {
		return nil
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	expire := resultsExpire(snap, t.Now)
	moved, err := t.store().MoveBatchJob(ctx, job.Project, job.ID, core.JobRunning, core.JobCompleted,
		core.JobMove{EndedAt: &t.Now, ResultsExpireAt: &expire})
	if err != nil {
		return ignoreConflict(err)
	}
	t.event(ctx, job.ID, eventCompleted, int(moved.Counts.Total), nil)
	*job = *moved
	t.Env.Steps.Announcer.Announce(ctx, t, moved)
	return nil
}

// renew renews the job's lease and sets its next tick.
func (t *Tick) renew(ctx context.Context, job *core.BatchJob) error {
	now := t.clock().Now().UTC()
	ok, err := t.store().RenewJobLease(ctx, job.ID, t.Node, now, jobLease, now.Add(t.Env.Tick))
	if err == nil && !ok {
		t.log().Warn("batch: another process took the job's lease", "job", job.ID)
	}
	return err
}

// event appends one event to the job, written by this process. An error is logged and never fails the round.
func (t *Tick) event(ctx context.Context, jobID, kind string, rows int, detail any, chunkID ...string) {
	var raw json.RawMessage
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			t.log().Warn("batch: an event detail does not encode", "job", jobID, "kind", kind, "err", err)
		}
		raw = b
	}
	e := core.BatchEvent{JobID: jobID, At: t.Now, Kind: kind, Rows: rows, Detail: raw, Node: t.Node}
	if len(chunkID) > 0 {
		e.ChunkID = chunkID[0]
	}
	if err := t.store().AddBatchEvent(ctx, e); err != nil {
		t.log().Warn("batch: an event was not written", "job", jobID, "kind", kind, "err", err)
	}
}

// kindOf is an error's kind: a vendor error's own, else server_error.
func kindOf(err error) core.ErrorKind {
	var ve *core.VendorError
	if errors.As(err, &ve) && ve.Kind != "" {
		return ve.Kind
	}
	return core.ErrServer
}

// ignoreConflict drops a lost compare-and-set: another process moved the thing first.
func ignoreConflict(err error) error {
	if errors.Is(err, core.ErrConflict) {
		return nil
	}
	return err
}
