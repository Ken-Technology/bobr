// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// Escalation: a vendor batch running late is cancelled at its cancel point, so the rows it has not answered can
// still run on a faster lane before the job's deadline; when the cancel has finished, or at the last responsible
// moment, they go. Only a job with a deadline and escalate auto is escalated, only to a fast lane it allows, and
// never past its cost cap (the Capper step). For a job with n rows not yet answered in a vendor batch:
//
//	time left     L = deadline - now
//	margin        m = max(30 s, 5% of L)
//	fast time     F(n) = the least, over the job's sync and flex targets, of n / rate + p95,
//	              rate = max_concurrency (0 means 8) x 60 / p50 rows a minute
//	cancel time   C = the batch target's cancel time at the job's confidence
//	cancel point  = deadline - m - F(n) - C
//	last moment   = deadline - m - F(n)

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Escalator = escalator{} })
}

// The events escalation writes.
const (
	eventCancelAhead    = "cancel_ahead"
	eventEscalated      = "escalated"
	eventBudgetExceeded = "budget_exceeded"
)

// The errors escalation gives rows. They are bobr's own words.
const (
	msgCanceledAhead  = "the vendor batch was cancelled to meet the job's deadline; the row moves to a faster lane"
	msgDeadlinePassed = "the deadline passed before the row ran"
	msgBudgetHeld     = "the job's max_cost_usd kept the row in its vendor batch, and the deadline passed"
)

const (
	minMargin   = 30 * time.Second
	marginShare = 0.05
	expirePage  = 10_000 // queued rows failed per store write at the deadline
)

// escalator is the Escalator step: Escalate here, Late in late.go.
type escalator struct{}

// Escalate cancels each running vendor batch of the job at its cancel point (or holds it when the Capper
// refuses), moves the unanswered rows of a cancelled one to a fast lane at the last moment, and at the deadline
// fails the job's queued rows and the rows held in a vendor batch. Rows already in a sync or flex chunk are never
// touched. A job with escalate never (the default) or no deadline is left as it is.
func (escalator) Escalate(ctx context.Context, t *Tick, job *core.BatchJob, running []core.BatchChunk) error {
	if job.State != core.JobRunning || job.DeadlineAt == nil || job.Spec.Escalate != core.EscalateAuto {
		return nil
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	var errs []error
	if lanes := fastLanes(job); len(lanes) > 0 {
		canceling, err := t.store().ListChunks(ctx, job.ID, core.ChunkCanceling)
		if err != nil {
			return err
		}
		x := &escalation{t: t, job: job, snap: snap, lanes: lanes, conf: cmp.Or(job.Spec.Confidence, defaultConfidence),
			fast: map[string]fastSet{}}
		for _, c := range append(slices.Clone(running), canceling...) {
			switch {
			case c.Lane != core.LaneBatch:
			case c.State == core.ChunkRunning && c.Error == "":
				errs = append(errs, x.cancelAhead(ctx, c))
			case c.State == core.ChunkCanceling && c.Error == core.ChunkCanceledAhead:
				errs = append(errs, x.lastMoment(ctx, c))
			}
		}
	}
	if !t.Now.Before(*job.DeadlineAt) {
		errs = append(errs, atDeadline(ctx, t, job, snap))
	}
	return errors.Join(errs...)
}

// fastLanes are the lanes the job allows that are faster than batch: flex and sync, in that order.
func fastLanes(job *core.BatchJob) []string {
	return slices.DeleteFunc(jobLanes(job), func(lane string) bool { return lane == core.LaneBatch })
}

// margin is the time kept back before the deadline: 5% of the time left, at least 30 seconds.
func margin(left time.Duration) time.Duration {
	return max(minMargin, time.Duration(float64(left)*marginShare))
}

// fastTime is how long n rows take on a sync or flex target with stats st: n at maxConc x 60 / p50 rows a minute
// (a p50 of 0 is the lane's prior, 5 s on sync and 10 s on flex), plus its p95 latency (the prior's when 0).
func fastTime(lane string, st core.TargetStats, n, maxConc int) time.Duration {
	prior := priorStats(lane, core.VendorBatch{})
	p50, p95 := st.LatencyP50MS, st.LatencyP95MS
	if p50 <= 0 {
		p50 = prior.LatencyP50MS
	}
	if p95 <= 0 {
		p95 = prior.LatencyP95MS
	}
	perMinute := float64(cmp.Or(maxConc, defaultMaxConcurrency)) * 60 / (p50 / 1000)
	return time.Duration((float64(n)/perMinute*60 + p95/1000) * float64(time.Second))
}

// fastest is the least fastTime of n rows over targets; false when there is none.
func fastest(targets []core.PlanTarget, n, maxConc int) (time.Duration, bool) {
	var best time.Duration
	for i, pt := range targets {
		if f := fastTime(pt.Key.Lane, pt.Stats, n, maxConc); i == 0 || f < best {
			best = f
		}
	}
	return best, len(targets) > 0
}

// escalation is one job's escalation in one round.
type escalation struct {
	t     *Tick
	job   *core.BatchJob
	snap  *core.Snapshot
	lanes []string
	conf  float64
	fast  map[string]fastSet // by model
}

// fastSet is a model's fast targets for the job, and the output tokens a row is estimated at.
type fastSet struct {
	targets []core.PlanTarget
	output  int
}

// fastOf is the fast targets of the chunk's model as the planner builds them: the job's operation resolved with no
// tenant (the chunk's model when that resolves to another), its sync and flex entries with their stats and price.
func (x *escalation) fastOf(ctx context.Context, c core.BatchChunk) fastSet {
	if fs, ok := x.fast[c.Model]; ok {
		return fs
	}
	res, err := resolveGroup(ctx, x.t, x.job, x.snap, groupKey{})
	if err != nil || res.ModelName != c.Model {
		res = chunkResolved(x.job, x.snap, &c)
	}
	b := targetBuilder{t: x.t, job: x.job, snap: x.snap, conf: x.conf}
	targets, _ := b.targets(ctx, res, x.lanes, 0)
	out := x.t.Env.Steps.Stats.OutputTokens(ctx, x.job.Project, x.job.Operation)
	if out <= 0 {
		out = res.Settings.MaxTokens / 4
	}
	if out <= 0 {
		out = defaultOutputTokens
	}
	fs := fastSet{targets: targets, output: out}
	x.fast[c.Model] = fs
	return fs
}

// moments are the chunk's cancel point and last moment with n rows unanswered; false when the job has no fast
// target for its model.
func (x *escalation) moments(ctx context.Context, c core.BatchChunk, n int) (cancelAt, lastAt time.Time, ok bool) {
	f, ok := fastest(x.fastOf(ctx, c).targets, n, x.job.Spec.MaxConcurrency)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	deadline := *x.job.DeadlineAt
	lastAt = deadline.Add(-margin(deadline.Sub(x.t.Now)) - f)
	return lastAt.Add(-x.cancelTime(ctx, c)), lastAt, true
}

// cancelTime is the batch target's cancel time at the job's confidence: measured, else its cancel_minutes, else
// 10 minutes.
func (x *escalation) cancelTime(ctx context.Context, c core.BatchChunk) time.Duration {
	vb, _ := batchAPI(x.t.Env, x.snap.Vendors[c.Vendor])
	prior := priorStats(core.LaneBatch, vb)
	s := x.t.Env.Steps.Stats.Stats(ctx, x.job.Project, chunkKey(c), c.Model, x.conf, prior).CancelS
	if s <= 0 {
		s = prior.CancelS
	}
	return time.Duration(s * float64(time.Second))
}

// moveUSD is what moving rows costs: their estimated input and output tokens at the cheapest fast target.
func (x *escalation) moveUSD(ctx context.Context, c core.BatchChunk, rows []core.BatchRow) float64 {
	fs := x.fastOf(ctx, c)
	plan := make([]core.PlanRow, len(rows))
	for i, r := range rows {
		plan[i] = core.PlanRow{EstInputTokens: r.EstInputTokens, EstOutputTokens: fs.output}
	}
	best := 0.0
	for i, pt := range fs.targets {
		if usd := rowsUSD(plan, pt.Price); i == 0 || usd < best {
			best = usd
		}
	}
	return best
}

// cancelAhead cancels a running vendor batch at its cancel point, when the Capper allows the move; when it
// refuses (a *core.VendorError of kind budget), the chunk is held (once, with one budget_exceeded event) and its
// rows wait in it. Any other Capper error holds nothing: the Capper is asked again next round. The cancel point is
// read first with every row of the chunk (the earliest it can be), so the rows are read only once it is near. A
// cancel the vendor does not take is tried again next round.
func (x *escalation) cancelAhead(ctx context.Context, c core.BatchChunk) error {
	if at, _, ok := x.moments(ctx, c, c.Rows); !ok || x.t.Now.Before(at) {
		return nil
	}
	rows, err := runningRows(ctx, x.t, c)
	if err != nil || len(rows) == 0 {
		return err
	}
	if at, _, _ := x.moments(ctx, c, len(rows)); x.t.Now.Before(at) {
		return nil
	}
	usd := x.moveUSD(ctx, c, rows)
	if err := x.t.Env.Steps.Capper.BeforeEscalation(ctx, x.t, x.job, usd); err != nil {
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrBudget {
			// Not a refusal: the Capper could not answer. The rows stay in their vendor batch, and it is asked
			// again next round.
			if ctx.Err() == nil {
				x.t.log().Warn("batch: the cost cap did not answer before an escalation; it is asked again next round",
					"job", x.job.ID, "chunk", c.ID, "err", err)
			}
			return nil
		}
		held, herr := x.t.store().LateHoldChunk(ctx, c.ID)
		if held {
			x.t.event(ctx, x.job.ID, eventBudgetExceeded, len(rows), map[string]any{"chunk": c.ID, "rows": len(rows),
				"est_usd": usd, "message": cut(errText(err), maxMessage)}, c.ID)
		}
		return herr
	}
	a, tg, err := chunkVendor(x.t, x.snap, c)
	if err != nil {
		return err
	}
	if err := a.Cancel(ctx, tg, chunkRef(c)); err != nil {
		if ctx.Err() == nil {
			x.t.log().Warn("batch: a vendor batch was not cancelled ahead of the deadline; it is tried again next round",
				"job", x.job.ID, "chunk", c.ID, "vendor", c.Vendor, "err", redact.Text(err.Error(), tg.APIKey))
		}
		return nil
	}
	now, ahead := x.t.Now, core.ChunkCanceledAhead
	next, every := now.Add(pollFirst), int(pollFirst/time.Second)
	if _, err := x.t.store().MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkCanceling, core.ChunkMove{CancelRequestedAt: &now,
		Error: &ahead, NextPollAt: &next, PollEveryS: &every}); err != nil {
		return ignoreConflict(err)
	}
	x.t.event(ctx, x.job.ID, eventCancelAhead, len(rows), map[string]any{"chunk": c.ID, "target": chunkKey(c).String(),
		"rows": len(rows)}, c.ID)
	return nil
}

// lastMoment moves the unanswered rows of a vendor batch cancelled ahead to a fast lane once its last moment
// came and the cancel has not finished (Late moves them when it finishes first), and abandons the chunk: it is
// polled late until the vendor ends it.
func (x *escalation) lastMoment(ctx context.Context, c core.BatchChunk) error {
	if _, last, ok := x.moments(ctx, c, c.Rows); !ok || x.t.Now.Before(last) {
		return nil
	}
	rows, err := runningRows(ctx, x.t, c)
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		if _, last, _ := x.moments(ctx, c, len(rows)); x.t.Now.Before(last) {
			return nil
		}
		if err := escalateRows(ctx, x.t, x.job, x.snap, c, rows); err != nil {
			return err
		}
	}
	_, err = x.t.store().MoveChunk(ctx, c.ID, core.ChunkCanceling, core.ChunkAbandoned, core.ChunkMove{})
	return ignoreConflict(err)
}

// escalateRows moves rows still running in a vendor batch cancelled ahead to queued, with every batch target of
// the chunk's model excluded, so the plan sends them to flex or sync. Each gets a ledger row for its batch
// attempt: status error, kind canceled, cost 0. One escalated event says how many moved; the next planned event
// says where. A row another step moved first is not moved again, and keeps one ledger row.
func escalateRows(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk, rows []core.BatchRow) error {
	if len(rows) == 0 {
		return nil
	}
	own := chunkKey(c).String()
	// The model's other batch targets are excluded first, while the rows are still running, so no row is ever
	// queued without them.
	for _, key := range batchKeys(snap.Models[c.Model].Route) {
		if key == own {
			continue
		}
		moves := make([]core.RowMove, len(rows))
		for i, r := range rows {
			moves[i] = core.RowMove{Seq: r.Seq, From: core.RowRunning, To: core.RowRunning, Exclude: key}
		}
		if _, err := t.store().MoveRows(ctx, job.ID, moves); err != nil {
			return err
		}
	}
	moved, err := recordRows(ctx, t, job, snap, c, rows, func(a *attempt) {
		a.Status, a.Kind, a.Message = "error", core.ErrCanceled, msgCanceledAhead
		a.Move = core.RowMove{From: core.RowRunning, To: core.RowQueued, Exclude: own}
	})
	if moved > 0 {
		t.event(ctx, job.ID, eventEscalated, moved, map[string]any{"chunk": c.ID, "from": own, "rows": moved,
			"lanes": fastLanes(job)}, c.ID)
	}
	return err
}

// recordRows records one attempt for each of a chunk's rows, set by set, a page at a time, through the ledger
// function; it answers how many rows moved. Each moved row's admission leaves the book, settled with the cost.
func recordRows(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk, rows []core.BatchRow,
	set func(a *attempt)) (int, error) {
	tg, err := vendorTarget(t, snap, c)
	if err != nil {
		tg = core.Target{} // these attempts bill nothing: no key or price is needed
	}
	rc := newRecorder(t, job, snap, &c, tg, rows)
	n := 0
	for len(rows) > 0 {
		page := rows[:min(len(rows), ingestPage)]
		rows = rows[len(page):]
		as := make([]attempt, len(page))
		for i, r := range page {
			as[i] = rc.attempt(ctx, r)
			set(&as[i])
		}
		moved, err := recordAttempts(ctx, t, as)
		for seq := range moved {
			book.take(c.ID, seq)
		}
		n += len(moved)
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// atDeadline fails, once the deadline passed, every row of the job still queued (kind expired, no ledger row: no
// attempt was made) and every row the cost cap held in a vendor batch, which is cancelled and abandoned (kind
// budget, with a ledger row for its batch attempt at cost 0). Rows already sent on a fast lane finish.
func atDeadline(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot) error {
	var errs []error
	for {
		rows, err := t.store().QueuedRows(ctx, job.ID, expirePage)
		if err != nil || len(rows) == 0 {
			errs = append(errs, err)
			break
		}
		moves := make([]core.RowMove, len(rows))
		for i, r := range rows {
			moves[i] = core.RowMove{Seq: r.Seq, From: core.RowQueued, To: core.RowFailed, ErrorKind: core.ErrExpired,
				ErrorMessage: msgDeadlinePassed}
		}
		n, err := t.store().MoveRows(ctx, job.ID, moves)
		if err != nil || n == 0 || len(rows) < expirePage {
			errs = append(errs, err)
			break
		}
	}
	running, err := t.store().ListChunks(ctx, job.ID, core.ChunkRunning)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, c := range running {
		if c.Lane == core.LaneBatch && c.Error == core.ChunkHeld {
			errs = append(errs, abandonHeld(ctx, t, job, snap, c))
		}
	}
	return errors.Join(errs...)
}

// abandonHeld cancels a held vendor batch at the deadline, fails its rows with kind budget and abandons it: it is
// polled late until the vendor ends it. A cancel the vendor does not take is tried again next round.
func abandonHeld(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk) error {
	a, tg, err := chunkVendor(t, snap, c)
	if err != nil {
		return err
	}
	if err := a.Cancel(ctx, tg, chunkRef(c)); err != nil {
		if ctx.Err() == nil {
			t.log().Warn("batch: a held vendor batch was not cancelled at the deadline; it is tried again next round",
				"job", job.ID, "chunk", c.ID, "vendor", c.Vendor, "err", redact.Text(err.Error(), tg.APIKey))
		}
		return nil
	}
	rows, err := runningRows(ctx, t, c)
	if err != nil {
		return err
	}
	if _, err := recordRows(ctx, t, job, snap, c, rows, func(a *attempt) {
		a.Status, a.Kind, a.Message = "error", core.ErrBudget, msgBudgetHeld
		a.Move = core.RowMove{From: core.RowRunning, To: core.RowFailed, ErrorKind: core.ErrBudget, ErrorMessage: msgBudgetHeld}
	}); err != nil {
		return err
	}
	settleRest(c.ID)
	now := t.Now
	next, every := now.Add(pollFirst), int(pollFirst/time.Second)
	_, err = t.store().MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkAbandoned, core.ChunkMove{CancelRequestedAt: &now,
		NextPollAt: &next, PollEveryS: &every})
	return ignoreConflict(err)
}

// runningRows are the rows still running in a chunk, read without their text.
func runningRows(ctx context.Context, t *Tick, c core.BatchChunk) ([]core.BatchRow, error) {
	return t.store().LateChunkRows(ctx, c.JobID, c.ID)
}

// batchKeys are the batch targets of a route, as BatchRow.Excluded holds them, in route order.
func batchKeys(route []core.Tier) []string {
	var out []string
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if key := (core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: core.LaneBatch}).String(); rv.LaneOf() == core.LaneBatch &&
				!slices.Contains(out, key) {
				out = append(out, key)
			}
		}
	}
	return out
}

// chunkKey is the chunk's target.
func chunkKey(c core.BatchChunk) core.TargetKey {
	return core.TargetKey{Vendor: c.Vendor, VendorModel: c.VendorModel, Lane: c.Lane}
}

// chunkRef is the chunk's vendor batch.
func chunkRef(c core.BatchChunk) core.VendorBatchRef {
	return core.VendorBatchRef{ID: c.VendorBatchID, Files: c.VendorFiles}
}

// chunkVendor is the batch adapter of a chunk's vendor and the chunk's target with the vendor's key.
func chunkVendor(t *Tick, snap *core.Snapshot, c core.BatchChunk) (core.BatchAdapter, core.Target, error) {
	_, a := batchAPI(t.Env, snap.Vendors[c.Vendor])
	if a == nil {
		return nil, core.Target{}, fmt.Errorf("chunk %s: vendor %s has no batch API bobr can use", c.ID, c.Vendor)
	}
	tg, err := vendorTarget(t, snap, c)
	if err != nil {
		return nil, core.Target{}, fmt.Errorf("chunk %s: %w", c.ID, err)
	}
	return a, tg, nil
}
