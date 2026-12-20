// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/route"
)

// The executor: sync and flex chunks run through the in-process call pipeline, (*api.API).Call, so a batch row
// gets the resolution, cache, admitter, route engine, limits, pricing, capture, ledger rows and observer of any
// call. Call records the ledger rows; the executor appends them to the row's attempt list in the same store
// write as the row's move. The calls run in the executor's own goroutines; a round never waits for one.

func init() {
	registerStep(func(s *Steps, d Deps) { s.Executor = newExecutor(d.Workers) })
}

const (
	flexRowDeadline  = 15 * time.Minute // a flex row's own deadline, unless the job's time left is less (escalate auto)
	flexBusyWait     = 30 * time.Second // the wait before a busy flex row is sent again, when the vendor names none
	escalateMargin   = 30 * time.Second // the least margin before a job's deadline; else 5% of the time left
	slotPoll         = 50 * time.Millisecond
	storeTimeout     = 10 * time.Second       // a store write after a call, which a stop does not cut off
	storeTries       = 3                      // the tries of a row's store write, so a billed answer is not lost
	storeRetryWait   = 500 * time.Millisecond // the wait before the second try, doubled before each next one
	backOffFor       = time.Minute            // how long a limited refusal halves an entry's cap
	limitedHold      = time.Second            // the least time a limited refusal holds an entry
	tenantSpellIdle  = time.Minute            // how long a tenant's spell at an entry lasts after its turn came with no row
	heldTouch        = 5 * time.Minute        // how often the rows a tenant's spell holds in a chunk are stamped, well within staleRow
	maxTargetRetries = 2                      // the retries of one target a rule "retry" allows a row
	maxCallMS        = 600_000                // the largest deadline Call takes
	maxRowCalls      = 100                    // the most ledger rows a row bobr keeps refusing may hold: Call's attempt base
)

// The errors the executor gives rows itself: bobr's own words, never the row's.
const (
	msgNotStored  = "the row's answer could not be stored"
	msgCallFailed = "the call failed: "
)

// executor runs the sync and flex chunks of one process. Its counters cap the rows in flight: Workers in the
// process, max_concurrency per job, and half of each route entry's concurrency and RPM limits, so live traffic
// keeps the other half.
type executor struct {
	workers int

	mu       sync.Mutex
	running  int                     // goroutines started and not returned: what Wait waits for
	inFlight int                     // rows holding a slot
	jobs     map[string]int          // rows holding a slot, by job
	entries  map[string]int          // rows holding a slot, by entry
	starts   map[string][]time.Time  // slots taken in the last minute, by entry
	halved   map[string]time.Time    // until when a limited refusal halves an entry's cap
	busy     map[string]*busySpell   // entries held: a busy flex vendor, or a limited refusal
	tenants  map[string]*tenantSpell // tenants held at an entry by their own full bucket, by tenantKey
}

// tenantSpell holds one tenant's rows at one entry after the rate limits at entry refused one of them with every
// full bucket the tenant's own (api.CallResult.TenantRateRefused): the tenant's minute is spent, not the entry's. A
// row of the tenant starts on the entry only from until on, and each start moves until on by every, the pace at which
// the bucket refills, so the tenant's backlog goes at its rate without a refusal for each row that waits. The spell
// ends tenantSpellIdle after until with no row of the tenant started.
type tenantSpell struct {
	until time.Time
	every time.Duration
}

// busySpell is an entry held back: a flex entry the vendor said was busy, or any entry bobr's own limits refused.
// No row starts on it until until, and then one probe row alone until it answers, as the gate lets one trial
// through a circuit that opened.
type busySpell struct {
	until time.Time
	probe bool // a probe row is in flight
}

func newExecutor(workers int) *executor {
	return &executor{workers: max(workers, 1), jobs: map[string]int{}, entries: map[string]int{},
		starts: map[string][]time.Time{}, halved: map[string]time.Time{}, busy: map[string]*busySpell{},
		tenants: map[string]*tenantSpell{}}
}

// chunkRun is one sync or flex chunk being run: what its goroutines need, copied out of the round's tick,
// which ends with the round.
type chunkRun struct {
	x       *executor
	tk      Tick
	st      core.Store
	log     *slog.Logger
	clock   core.Clock
	job     core.BatchJob
	c       core.BatchChunk
	snap    *core.Snapshot
	spec    core.ModelSpec // the snapshot's spec of the chunk's model
	entry   string         // the chunk's route entry: vendor/vendor_model@lane
	limits  core.Limits    // that entry's limits
	maxConc int
	p95     time.Duration // the sync p95 latency of the model's first sync target
}

// Run starts a sync or flex chunk's rows in the executor's own goroutines and returns at once. The calls run
// under ctx, the round's context, which ends at stop.
func (x *executor) Run(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk) error {
	st := t.store()
	if t.API == nil {
		return replan(ctx, st, c, errors.New("batch: the executor needs the server's API"))
	}
	if c.State == core.ChunkPlanned {
		moved, err := st.MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkRunning, core.ChunkMove{SubmittedAt: &t.Now})
		if err != nil {
			return ignoreConflict(err)
		}
		c = *moved
	}
	rows, err := st.ChunkRows(ctx, c.ID)
	if err != nil {
		return replan(ctx, st, c, err)
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return replan(ctx, st, c, err)
	}
	r := &chunkRun{x: x, tk: *t, st: st, log: t.log(), clock: t.clock(), job: *job, c: c, snap: snap,
		spec: snap.Models[c.Model], entry: entryKey(c.Vendor, c.VendorModel, c.Lane),
		maxConc: cmp.Or(job.Spec.MaxConcurrency, defaultMaxConcurrency), p95: syncLatencyP95MS * time.Millisecond}
	if rv, ok := laneEntry(r.spec.Route, c.Vendor, c.Lane); ok {
		r.limits = rv.Limits
	}
	if sync := LaneRoute(r.spec.Route, nil, core.LaneSync); len(sync) > 0 && c.Lane == core.LaneFlex {
		rv := sync[0].Vendors[0]
		k := core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: core.LaneSync}
		s := t.Env.Steps.Stats.Stats(ctx, job.Project, k, c.Model, cmp.Or(job.Spec.Confidence, defaultConfidence),
			priorStats(core.LaneSync, core.VendorBatch{}))
		if s.LatencyP95MS > 0 {
			r.p95 = time.Duration(s.LatencyP95MS * float64(time.Millisecond))
		}
	}
	x.goroutine(r, func() { r.run(ctx, rows) })
	return nil
}

// replan puts a running chunk whose rows or snapshot could not be read back to planned, so the next round's
// submit runs it again: no chunk is left running with no goroutine of its own.
func replan(ctx context.Context, st core.Store, c core.BatchChunk, err error) error {
	wctx, cancel := storeCtx(ctx)
	defer cancel()
	if _, merr := st.MoveChunk(wctx, c.ID, core.ChunkRunning, core.ChunkPlanned, core.ChunkMove{}); ignoreConflict(merr) != nil {
		return errors.Join(err, merr)
	}
	return err
}

// Wait returns when every goroutine the executor started has returned, or ctx ended.
func (x *executor) Wait(ctx context.Context) {
	for {
		x.mu.Lock()
		n := x.running
		x.mu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(slotPoll):
		}
	}
}

// goroutine runs fn in a goroutine Wait counts. A panic is logged with the stack, never its value, which might
// hold row text.
func (x *executor) goroutine(r *chunkRun, fn func()) {
	x.mu.Lock()
	x.running++
	x.mu.Unlock()
	go func() {
		defer func() {
			if recover() != nil {
				r.log.Warn("batch: an executor goroutine panicked", "job", r.job.ID, "chunk", r.c.ID, "stack", string(debug.Stack()))
			}
			x.mu.Lock()
			x.running--
			x.mu.Unlock()
		}()
		fn()
	}()
}

// run starts each row still running in the chunk as a slot frees, waits for them all, then ends the chunk. A row
// whose tenant is held at the chunk's entry (tenantSpell) waits for its turn without a slot, while the rows behind it
// go on; the rows held come up again when the first of their turns comes. Meanwhile, a row behind them waiting for a
// slot included, they are stamped every heldTouch (touchHeld), so the recoverer does not take them for rows a dead
// process left. A row that took its tenant's turn
// and made no call gives it back. Rows not started when ctx ends go back to queued.
func (r *chunkRun) run(ctx context.Context, rows []core.BatchRow) {
	var wg sync.WaitGroup
	pending := slices.DeleteFunc(slices.Clone(rows), func(row core.BatchRow) bool {
		return row.State != core.RowRunning || row.ChunkID != r.c.ID
	})
	requeue := func(rows []core.BatchRow) {
		for _, row := range rows {
			r.store(ctx, row, nil, outcome{to: core.RowQueued})
		}
	}
	touched := r.clock.Now()
	touch := func(held []core.BatchRow) []core.BatchRow { // stamps held once heldTouch has passed since the last stamp
		if now := r.clock.Now(); now.Sub(touched) >= heldTouch {
			held, touched = r.touchHeld(ctx, held), now
		}
		return held
	}
	given := make(chan struct{}, 1) // a row gave its tenant's turn back: a held row may start now
rows:
	for len(pending) > 0 {
		var held []core.BatchRow
		var turn time.Time // when the first held row's turn comes
		for i, row := range pending {
			if until, ok := r.x.tenantTurn(r, row.Tenant, r.clock.Now(), false); !ok {
				held, turn = append(held, row), earliest(turn, until)
				continue
			}
			probe, ok := r.x.acquire(ctx, r, func() { held = touch(held) }) // held rows wait while this row waits for a slot
			if !ok {
				requeue(append(held, pending[i:]...))
				break rows
			}
			taken, ok := r.x.tenantTurn(r, row.Tenant, r.clock.Now(), true)
			if !ok { // another chunk's row took the turn
				r.x.release(r, probe)
				held, turn = append(held, row), earliest(turn, taken)
				continue
			}
			wg.Add(1)
			r.x.goroutine(r, func() {
				defer wg.Done()
				if !r.runRow(ctx, row, probe) && r.x.giveTurn(r, row.Tenant, taken) {
					select {
					case given <- struct{}{}:
					default:
					}
				}
			})
		}
		pending = held
		for len(pending) > 0 {
			if pending = touch(pending); len(pending) == 0 || !r.clock.Now().Before(turn) {
				break
			}
			select {
			case <-ctx.Done():
				requeue(pending)
				break rows
			case <-given:
				turn = time.Time{}
			case <-time.After(min(turn.Sub(r.clock.Now()), slotPoll)):
			}
		}
	}
	wg.Wait()
	wctx, cancel := storeCtx(ctx)
	defer cancel()
	now := r.clock.Now().UTC()
	if _, err := r.st.MoveChunk(wctx, r.c.ID, core.ChunkRunning, core.ChunkEnded, core.ChunkMove{EndedAt: &now}); ignoreConflict(err) != nil {
		r.log.Warn("batch: a sync or flex chunk was not ended", "job", r.job.ID, "chunk", r.c.ID, "err", err)
	}
}

// outcome is what follows one call of a row.
type outcome struct {
	to      core.RowState // succeeded, failed or queued; running: a busy flex row, sent again after wait
	kind    core.ErrorKind
	msg     string
	exclude []string // targets the row may no longer go to
	result  []byte   // the sealed answer
	wait    time.Duration
}

// touchHeld stamps each row of held, rows a tenant's spell holds in the chunk, that is still running there
// (ExecRowRunning), and answers those: a row that left the chunk meanwhile, answered, stopped or put back in the queue by
// the recoverer, is not sent. A row whose state could not be read stays: its call reads it again.
func (r *chunkRun) touchHeld(ctx context.Context, held []core.BatchRow) []core.BatchRow {
	return slices.DeleteFunc(held, func(row core.BatchRow) bool {
		ok, err := r.st.ExecRowRunning(ctx, r.job.ID, row.Seq, r.c.ID)
		return err == nil && !ok
	})
}

// runRow runs one row, holding a slot, until it leaves the chunk: answered, failed, or back to queued. called is
// false when it made no call: the row had left the chunk, or could not be read or opened.
func (r *chunkRun) runRow(ctx context.Context, row core.BatchRow, probe bool) (called bool) {
	held := true
	defer func() {
		if held {
			r.x.release(r, probe)
		}
	}()
	txt, openErr := r.tk.Env.OpenText(r.job.ID, row.ID, row.Request)
	if openErr == nil && txt.Request == nil && txt.Embed == nil {
		openErr = errors.New("the row holds no request")
	}
	for {
		// The first answer wins: a row answered meanwhile is never sent.
		if ok, err := r.st.ExecRowRunning(ctx, r.job.ID, row.Seq, r.c.ID); err != nil || !ok {
			// A stop, or a state that could not be read: back to queued (by compare-and-set, so an answered row
			// stays answered), to be planned again rather than left running with nothing to send it.
			if err != nil && ctx.Err() == nil {
				r.log.Warn("batch: a row's state could not be read; it goes back to queued", "job", r.job.ID, "chunk", r.c.ID, "err", err)
			}
			if err != nil || ctx.Err() != nil {
				r.store(ctx, row, nil, outcome{to: core.RowQueued})
			}
			return
		}
		if openErr != nil {
			r.store(ctx, row, nil, outcome{to: core.RowFailed, kind: core.ErrBadRequest, msg: msgRowNotOpened})
			return
		}
		called = true
		res, embed := r.call(ctx, row, txt)
		o := r.decide(ctx, row, res, embed)
		r.x.hold(r, row.Tenant, o, res, probe)
		if !r.store(ctx, row, res, o) || o.to != core.RowRunning {
			return
		}
		// A busy flex row is sent again on flex after the wait, without a slot meanwhile.
		row.Attempts += len(res.Rows)
		for _, cr := range res.Rows {
			row.AttemptLog = append(row.AttemptLog, core.BatchAttemptOf(cr))
		}
		r.x.release(r, probe)
		held = false
		select {
		case <-ctx.Done():
		case <-time.After(o.wait):
		}
		if probe, held = r.x.acquire(ctx, r, nil); !held {
			r.store(ctx, row, nil, outcome{to: core.RowQueued})
			return
		}
	}
}

// rowCallInput is the call a row makes on lane: the job's operation as the key that created the job, with the
// row's tenant, entity, unit and privacy requirement, and the row's id as the call id.
func rowCallInput(job *core.BatchJob, lane string, row core.BatchRow) api.CallInput {
	return api.CallInput{
		Principal: core.Principal{Project: job.Project, Name: job.CreatedBy, Kind: job.CreatedByKind, Role: core.RoleCall},
		Operation: job.Operation, Tenant: row.Tenant, Entity: row.Entity, Unit: row.Unit, Privacy: row.Privacy,
		Lane: lane, CallID: row.ID, AttemptBase: row.Attempts, JobID: job.ID,
	}
}

// call sends one row through the call pipeline on the chunk's lane, with the chunk's vendor first and never a
// target that failed the row, under the row's own deadline on flex. embed is an embedding's answer.
func (r *chunkRun) call(ctx context.Context, row core.BatchRow, txt RowText) (res *api.CallResult, embed *core.EmbedResponse) {
	in := rowCallInput(&r.job, r.c.Lane, row)
	if txt.Request != nil {
		in.Type, in.Request = core.TypeChat, txt.Request
	} else {
		req := txt.Embed
		in.Type, in.Dimensions = core.TypeEmbedding, req.Dimensions
		in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
			out, err := ad.Embed(ctx, t, req)
			if errors.Is(err, core.ErrUnsupported) {
				return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve embedding"}
			}
			if out == nil {
				if err == nil {
					err = errors.New("the adapter returned no answer")
				}
				return core.Usage{}, err
			}
			if err == nil {
				embed = out
			}
			return out.Usage, err
		}
	}
	cctx := WithRouteHint(registry.WithoutRegistering(ctx), r.c.Vendor, row.Excluded)
	if r.c.Lane == core.LaneFlex {
		d := r.flexDeadline(r.clock.Now())
		var cancel context.CancelFunc
		cctx, cancel = context.WithTimeout(cctx, d)
		defer cancel()
		in.SetBatchDeadline(min(d.Milliseconds(), maxCallMS)) // bobr's bound, not the caller's: no reserve_ms from it
	}
	res = r.tk.API.Call(cctx, in)
	if res.Err != nil {
		embed = nil
	}
	return res, embed
}

// decide is what follows a row's call: the answer stored; back to queued (a stop, back-pressure, a busy flex
// vendor at the last moment, a target to try next); a busy flex row sent again after its wait; or failed.
func (r *chunkRun) decide(ctx context.Context, row core.BatchRow, res *api.CallResult, embed *core.EmbedResponse) outcome {
	if res.Err == nil {
		sealed, err := r.tk.Env.SealAnswer(r.job.ID, row.ID, RowAnswer{Response: res.Response, Embed: embed})
		if err != nil {
			return outcome{to: core.RowFailed, kind: core.ErrServer, msg: msgNotStored}
		}
		return outcome{to: core.RowSucceeded, result: sealed}
	}
	kind, last := callKind(res.Err), core.CallRow{}
	if n := len(res.Rows); n > 0 {
		last = res.Rows[n-1]
	}
	msg := cut(cmp.Or(last.ErrorMessage, msgCallFailed+string(kind)), maxMessage)
	attempts := row.Attempts + len(res.Rows) // the row's ledger rows, from which Call numbers the next
	placed := placements(row, res.Rows...)   // those the planner counts toward core.BatchMaxAttempts (attempts.go)
	flex := r.c.Lane == core.LaneFlex
	var ve *core.VendorError
	switch {
	case errors.As(res.Err, &ve) && ve.Committed:
		// The vendor's stream failed after its first output (upstream stream): it made and billed that output, so the
		// row is not sent again, as the call itself is not.
		return outcome{to: core.RowFailed, kind: kind, msg: msg}
	case ctx.Err() != nil: // the server stops: the call was cut off
		return outcome{to: core.RowQueued, kind: kind, msg: msg}
	case kind == core.ErrLimited: // back-pressure from bobr's own limits; the entry is held meanwhile (hold)
		// The refusal sent nothing, so it is not one of the row's 4; maxRowCalls bounds a limiter that never lets
		// the row through. A try a rate limit at entry refused writes no row, so it backs off no entry: the
		// bucket, often one tenant's, is what was full, not the entry.
		r.x.backOff(r, res.Rows)
		if placed >= core.BatchMaxAttempts || attempts >= maxRowCalls {
			return outcome{to: core.RowFailed, kind: kind, msg: msg}
		}
		return outcome{to: core.RowQueued, kind: kind, msg: msg}
	case flex && kind == core.ErrPrivacy: // a privacy requirement runs on sync only
		return r.requeue(ctx, row, placed, kind, msg, r.flexTargets())
	// A busy flex row stays on flex while it has vendor attempts left: bobr's own refusals (an open circuit) never
	// reached the vendor, so they are not of the row's 4, only of the ledger rows Call numbers.
	case flex && busyKind(kind) && sentAttempts(row, res) < core.BatchMaxAttempts && attempts < maxRowCalls:
		wait := flexBusyWait
		if errors.As(res.Err, &ve) && ve.RetryAfter > 0 {
			wait = ve.RetryAfter
		}
		now := r.clock.Now()
		if last, ok := r.lastMoment(now); ok && !now.Add(wait).Before(last) {
			return r.requeue(ctx, row, placed, kind, msg, r.flexTargets()) // escalated to sync
		}
		return outcome{to: core.RowRunning, kind: kind, msg: msg, wait: wait}
	}
	// The failure table: the rule of the entry the last attempt used.
	rv, _ := r.entryOf(last)
	action := route.ActionFor(rv, kind)
	if action == core.ActionStop || placed >= core.BatchMaxAttempts {
		return outcome{to: core.RowFailed, kind: kind, msg: msg}
	}
	lastKey := targetOf(last)
	var exclude []string
	for _, cr := range res.Rows {
		k := targetOf(cr)
		switch {
		case cr.Status == "ok" || cr.Vendor == "" || slices.Contains(exclude, k):
		case action == core.ActionRetry && k == lastKey && failuresOn(row, res, k) <= maxTargetRetries:
		default:
			exclude = append(exclude, k)
		}
	}
	// A target a rate limit at entry left out (api.CallResult.RateLeftOut) wrote no row, so it is never excluded: its
	// bucket refills. A target the call left out for the input's size (api.CallResult.LeftOut) cannot take the row
	// either, unless another entry of it stayed in the call's route. A call that left out every entry sent nothing:
	// its kind, context_length, moves on, so the row goes back to queued for another lane, or fails with no target
	// left.
	for _, rv := range res.LeftOut {
		k := core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: rv.LaneOf()}.String()
		if !slices.Contains(exclude, k) && !inRoute(res.Resolved, k) {
			exclude = append(exclude, k)
		}
	}
	return r.requeue(ctx, row, placed, kind, msg, exclude)
}

// inRoute reports whether an entry of res's route is the target k (core.TargetKey.String()).
func inRoute(res *core.Resolved, k string) bool {
	for _, tier := range res.Model.Route {
		for _, rv := range tier.Vendors {
			if (core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: rv.LaneOf()}).String() == k {
				return true
			}
		}
	}
	return false
}

// requeue sends a row with placed attempts (placements) back to queued with exclude added to its excluded
// targets; it fails with kind when the planner would not place it again: no target left, or
// core.BatchMaxAttempts placed, which a busy flex row's refusals may have reached.
func (r *chunkRun) requeue(ctx context.Context, row core.BatchRow, placed int, kind core.ErrorKind, msg string, exclude []string) outcome {
	to := core.RowQueued
	if placed >= core.BatchMaxAttempts || !r.targetLeft(ctx, row, append(slices.Clone(row.Excluded), exclude...)) {
		to = core.RowFailed
	}
	return outcome{to: to, kind: kind, msg: msg, exclude: exclude}
}

// sentAttempts counts the row's attempts that reached a vendor, this call's included: not bobr's own refusals
// (core.CallRow.Sent).
func sentAttempts(row core.BatchRow, res *api.CallResult) int {
	n := 0
	for _, a := range row.AttemptLog {
		if (core.CallRow{Status: a.Status, ErrorKind: a.ErrorKind, HTTPStatus: a.HTTPStatus}).Sent() {
			n++
		}
	}
	for _, cr := range res.Rows {
		if cr.Sent() {
			n++
		}
	}
	return n
}

// targetLeft reports whether the planner has a target for the row that is not in excluded. It reads the targets
// as targetBuilder.targets builds them, from the row's own resolve: on sync its resolved route (tenancy's filter
// and tenant keys applied), on flex and batch the snapshot model's lane route when LaneAllowed lets the resolve
// use the lane, a batch entry only with a batch API for the operation's type. A resolve that fails answers true:
// the planner fails the row with its error.
func (r *chunkRun) targetLeft(ctx context.Context, row core.BatchRow, excluded []string) bool {
	res, err := resolveGroup(ctx, &r.tk, &r.job, r.snap, rowGroup(row))
	if err != nil {
		return true
	}
	for _, lane := range jobLanes(&r.job) {
		if LaneAllowed(res, lane) != nil {
			continue
		}
		route := res.Model.Route
		if lane != core.LaneSync {
			route = r.snap.Models[res.ModelName].Route
		}
		for _, tier := range LaneRoute(route, laneVendors(res, lane), lane) {
			for _, rv := range tier.Vendors {
				if lane == core.LaneBatch {
					_, a := batchAPI(r.tk.Env, r.snap.Vendors[rv.Vendor])
					if a == nil || !slices.Contains(a.Types(), opType(r.snap.Operations[r.job.Operation])) {
						continue
					}
				}
				if !slices.Contains(excluded, core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: lane}.String()) {
					return true
				}
			}
		}
	}
	return false
}

// store applies a row's outcome in one store write, while the row is running in the chunk: each of the call's
// rows appended to its attempt list, each excluded target added, then its move. A move that finds the row
// answered already is hedge tax: the call's cost is added to the job's superseded_usd. It answers whether the
// row moved. The write is not cut off by a stop.
func (r *chunkRun) store(ctx context.Context, row core.BatchRow, res *api.CallResult, o outcome) bool {
	var moves []core.RowMove
	n := 0
	if res != nil {
		n = len(res.Rows)
		for _, cr := range res.Rows {
			at := core.BatchAttemptOf(cr)
			moves = append(moves, core.RowMove{From: core.RowRunning, To: core.RowRunning, Attempt: &at, SyncEquivUSD: r.syncEquivalent(res, cr)})
		}
	}
	for _, k := range o.exclude {
		moves = append(moves, core.RowMove{From: core.RowRunning, To: core.RowRunning, Exclude: k})
	}
	switch m := (core.RowMove{From: core.RowRunning, To: o.to}); o.to {
	case core.RowSucceeded:
		m.Result, m.Lane = o.result, &r.c.Lane
		moves = append(moves, m)
	case core.RowFailed:
		m.ErrorKind, m.ErrorMessage = o.kind, o.msg
		moves = append(moves, m)
	case core.RowQueued:
		none := ""
		m.ChunkID = &none
		moves = append(moves, m)
	}
	// A failed write is tried again, so a billed answer is not lost to a store that blinked.
	var moved bool
	var err error
	try := 0
	for ; try < storeTries; try++ {
		if try > 0 {
			time.Sleep(storeRetryWait << (try - 1))
		}
		wctx, cancel := storeCtx(ctx)
		moved, err = r.st.ExecMoveRow(wctx, r.job.ID, r.c.ID, row.Seq, moves)
		cancel()
		if err == nil {
			break
		}
		r.log.Warn("batch: a row's move was not stored", "job", r.job.ID, "chunk", r.c.ID, "seq", row.Seq, "try", try+1, "err", err)
	}
	if err != nil {
		return false
	}
	// After a failed try, a row found moved may be that try's own write, which answered an error: not hedge tax.
	if !moved && n > 0 && try == 0 {
		wctx, cancel := storeCtx(ctx)
		defer cancel()
		lt := core.LaneTotals{Attempts: int64(n), CostUSD: res.CostUSD, SupersededUSD: res.CostUSD}
		if err := r.st.AddJobTotals(wctx, r.job.ID, r.c.Lane, lt); err != nil {
			r.log.Warn("batch: the cost of a superseded call was not added to the job", "job", r.job.ID, "err", err)
		}
	}
	return moved
}

// syncEquivalent is what an attempt would have cost on sync: its own cost on sync, else the Accountant's price,
// which it reads from the model's sync route: a flex call's resolved route holds flex entries only.
func (r *chunkRun) syncEquivalent(res *api.CallResult, cr core.CallRow) float64 {
	if cr.Lane == "" || cr.Lane == core.LaneSync {
		return cr.CostUSD
	}
	if res.Resolved == nil || !hasUsage(cr.Usage) {
		return 0
	}
	onSync := *res.Resolved
	onSync.Model.Route = LaneRoute(r.spec.Route, res.Resolved.Settings.Vendors, core.LaneSync)
	usd, _ := r.tk.Env.Steps.Accountant.SyncEquivalent(&r.tk, &onSync, cr.Vendor, cr.Usage)
	return usd
}

// flexDeadline is a flex row's own deadline: 15 minutes, or the job's time left when that is less and the job
// escalates, never under the margin.
func (r *chunkRun) flexDeadline(now time.Time) time.Duration {
	d := flexRowDeadline
	if r.job.Spec.Escalate == core.EscalateAuto && r.job.DeadlineAt != nil {
		if left := r.job.DeadlineAt.Sub(now); left < d {
			d = max(left, escalateMargin)
		}
	}
	return d
}

// lastMoment is when a busy flex row of an escalating job goes to sync: the deadline less the margin (30 s or
// 5% of the time left) and the sync p95 latency. false when the job does not escalate.
func (r *chunkRun) lastMoment(now time.Time) (time.Time, bool) {
	if r.job.Spec.Escalate != core.EscalateAuto || r.job.DeadlineAt == nil {
		return time.Time{}, false
	}
	left := r.job.DeadlineAt.Sub(now)
	return r.job.DeadlineAt.Add(-max(escalateMargin, left/20) - r.p95), true
}

// flexTargets are the model's flex targets, the chunk's own among them.
func (r *chunkRun) flexTargets() []string {
	out := []string{core.TargetKey{Vendor: r.c.Vendor, VendorModel: r.c.VendorModel, Lane: core.LaneFlex}.String()}
	for _, tier := range LaneRoute(r.spec.Route, nil, core.LaneFlex) {
		for _, rv := range tier.Vendors {
			if k := (core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: core.LaneFlex}).String(); !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// entryOf is the model's route entry an attempt used; false when there is none.
func (r *chunkRun) entryOf(cr core.CallRow) (core.RouteVendor, bool) {
	lane := cmp.Or(cr.Lane, core.LaneSync)
	for _, tier := range r.spec.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == cr.Vendor && rv.VendorModel == cr.VendorModel && rv.LaneOf() == lane {
				return rv, true
			}
		}
	}
	return core.RouteVendor{}, false
}

// acquire waits for a slot for one of r's rows, in steps of 50 ms, calling poll (when not nil) at each; false when
// ctx ended first. probe is true when the row is the probe of a busy flex entry.
func (x *executor) acquire(ctx context.Context, r *chunkRun, poll func()) (probe, ok bool) {
	for {
		if probe, ok = x.take(r, r.clock.Now()); ok {
			return probe, true
		}
		if poll != nil {
			poll()
		}
		select {
		case <-ctx.Done():
			return false, false
		case <-time.After(slotPoll):
		}
	}
}

// take takes a slot for one of r's rows when the process, the job and the entry are under their caps, and the
// entry is not busy.
func (x *executor) take(r *chunkRun, now time.Time) (probe, ok bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	starts := slices.DeleteFunc(x.starts[r.entry], func(s time.Time) bool { return !s.After(now.Add(-time.Minute)) })
	x.starts[r.entry] = starts
	if x.inFlight >= x.workers || x.jobs[r.job.ID] >= r.maxConc ||
		x.entries[r.entry] >= x.capOf(r.entry, r.limits.Concurrency, now) || len(starts) >= x.capOf(r.entry, r.limits.RPM, now) {
		return false, false
	}
	if b := x.busy[r.entry]; b != nil {
		if now.Before(b.until) || b.probe {
			return false, false
		}
		b.probe, probe = true, true
	}
	x.inFlight++
	x.jobs[r.job.ID]++
	x.entries[r.entry]++
	x.starts[r.entry] = append(starts, now)
	return probe, true
}

// capOf is the executor's cap on an entry with limit: half of it, halved again while a limited refusal backs it
// off, at least 1; no cap for a limit of 0.
func (x *executor) capOf(entry string, limit int, now time.Time) int {
	if limit <= 0 {
		return int(^uint(0) >> 1)
	}
	c := limit / 2
	if now.Before(x.halved[entry]) {
		c /= 2
	}
	return max(c, 1)
}

// release gives back a slot; a probe's end leaves the entry's spell to its answer (hold).
func (x *executor) release(r *chunkRun, probe bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.inFlight--
	if x.jobs[r.job.ID]--; x.jobs[r.job.ID] <= 0 {
		delete(x.jobs, r.job.ID)
	}
	if x.entries[r.entry]--; x.entries[r.entry] <= 0 {
		delete(x.entries, r.entry)
	}
	if b := x.busy[r.entry]; probe && b != nil {
		b.probe = false
	}
}

// hold starts or extends a spell on the chunk's entry when a row found it busy: a flex vendor's busy answer (for
// its Retry-After, else 30 seconds), or a limited refusal on any lane (for its Retry-After, at least 1 second),
// so the chunk's other rows wait for the entry instead of each being refused. A refusal by the rate limits at entry
// holds it for the wait of the bucket that has room first, unless every one of those buckets was the row's
// tenant's (api.CallResult.TenantRateRefused): then only the tenant's rows are held, by a spell of the tenant's at the
// entry (tenantSpell) that paces them at the bucket's rate, and other tenants' rows go on. Under no_tenant: count, the
// calls with no tenant share one bucket, and the rows with no tenant one spell. A row answered ends the entry's
// spell, and so does any other answer of the spell's probe row.
func (x *executor) hold(r *chunkRun, tenant string, o outcome, res *api.CallResult, probe bool) {
	var after time.Duration
	var ve *core.VendorError
	var rf *core.Refusal
	switch {
	case errors.As(res.Err, &ve):
		after = ve.RetryAfter
	case errors.As(res.Err, &rf): // the rate limits at entry left out every entry, nothing sent
		after = rf.RetryAfter
	}
	var wait time.Duration
	switch {
	case res.Err != nil && o.kind == core.ErrLimited && res.TenantRateRefused():
		// One tenant's full minute: the entry is free for the chunk's other tenants, and this row goes back to queued.
		x.holdTenant(r, tenant, after, res.RateLimit)
	case res.Err != nil && o.kind == core.ErrLimited:
		wait = max(after, limitedHold)
	case res.Err != nil && r.c.Lane == core.LaneFlex && busyKind(o.kind):
		wait = flexBusyWait
		if after > 0 {
			wait = after
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	switch {
	case wait > 0:
		b := x.busy[r.entry]
		if b == nil {
			b = &busySpell{}
			x.busy[r.entry] = b
		}
		if until := r.clock.Now().Add(wait); until.After(b.until) {
			b.until = until
		}
	case o.to == core.RowSucceeded || probe:
		delete(x.busy, r.entry)
	}
}

// holdTenant starts or extends tenant's spell at the chunk's entry after the rate limits at entry refused its row
// for the tenant's own full bucket: its next row starts after the refusal's wait, and each row after it a refill of
// the bucket later, at least a minute over the bucket's rpm (mark's) and never sooner than an earlier refusal said.
// Starting a spell ends every other one idle for tenantSpellIdle past its turn, so spells of tenants gone quiet do
// not pile up.
func (x *executor) holdTenant(r *chunkRun, tenant string, after time.Duration, mark *core.RateLimitMark) {
	every := max(after, limitedHold)
	if mark != nil && mark.RPM > 0 {
		every = max(after, time.Minute/time.Duration(mark.RPM))
	}
	now := r.clock.Now()
	x.mu.Lock()
	defer x.mu.Unlock()
	k := tenantKey(r.entry, tenant)
	s := x.tenants[k]
	if s == nil {
		for ok, os := range x.tenants {
			if now.Sub(os.until) > tenantSpellIdle {
				delete(x.tenants, ok)
			}
		}
		s = &tenantSpell{}
		x.tenants[k] = s
	}
	s.every = max(s.every, every)
	if until := now.Add(after); until.After(s.until) {
		s.until = until
	}
}

// tenantTurn reports whether a row of tenant may start on the chunk's entry now: its tenant has no spell there, or
// the spell's turn has come; when not, until is when it comes. take takes the turn: the next row of the tenant
// waits the spell's pace, and until is when that wait ends (giveTurn). A spell idle for tenantSpellIdle past its turn
// ends here.
func (x *executor) tenantTurn(r *chunkRun, tenant string, now time.Time, take bool) (until time.Time, ok bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	k := tenantKey(r.entry, tenant)
	s := x.tenants[k]
	switch {
	case s == nil:
		return time.Time{}, true
	case now.Sub(s.until) > tenantSpellIdle:
		delete(x.tenants, k)
		return time.Time{}, true
	case now.Before(s.until):
		return s.until, false
	}
	if take {
		s.until = now.Add(s.every)
		return s.until, true
	}
	return time.Time{}, true
}

// giveTurn gives back tenant's turn at the chunk's entry that a row took (tenantTurn, until taken) and made no call
// with, and reports whether it did: the tenant's next row may start at once. A spell a refusal moved on since keeps
// its own wait.
func (x *executor) giveTurn(r *chunkRun, tenant string, taken time.Time) bool {
	if taken.IsZero() {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if s := x.tenants[tenantKey(r.entry, tenant)]; s != nil && s.until.Equal(taken) {
		s.until = r.clock.Now()
		return true
	}
	return false
}

// tenantKey names a tenant at a route entry in the executor's tenant spells.
func tenantKey(entry, tenant string) string { return entry + "\x00" + tenant }

// earliest is the earlier of a and b; a zero a is none.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

// backOff halves the executor's cap on the entry of each limited attempt for a minute.
func (x *executor) backOff(r *chunkRun, rows []core.CallRow) {
	until := r.clock.Now().Add(backOffFor)
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, cr := range rows {
		if cr.ErrorKind == core.ErrLimited && cr.Vendor != "" {
			x.halved[entryKey(cr.Vendor, cr.VendorModel, cmp.Or(cr.Lane, core.LaneSync))] = until
		}
	}
}

// busyKind reports whether a flex failure of kind k means the vendor is busy: rate_limit and unavailable, and
// circuit_open, which a rate_limit with Retry-After opens for that long. A circuit_open refusal never reached
// the vendor, so it spends none of the row's vendor attempts (sentAttempts).
func busyKind(k core.ErrorKind) bool {
	return k == core.ErrRateLimit || k == core.ErrUnavailable || k == core.ErrCircuitOpen
}

// callKind is a call's error kind: a vendor error's own; a refusal's; bad_request for an error wrapping
// core.ErrInvalid or core.ErrNotFound; else server_error.
func callKind(err error) core.ErrorKind {
	var ve *core.VendorError
	var rf *core.Refusal
	switch {
	case errors.As(err, &ve) && ve.Kind != "":
		return ve.Kind
	case errors.As(err, &rf) && rf.Kind != "":
		return rf.Kind
	case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrNotFound):
		return core.ErrBadRequest
	}
	return core.ErrServer
}

// failuresOn counts the row's failed attempts on target k, this call's included.
func failuresOn(row core.BatchRow, res *api.CallResult, k string) int {
	n := 0
	for _, a := range row.AttemptLog {
		if a.Status != "ok" && (core.TargetKey{Vendor: a.Vendor, VendorModel: a.VendorModel, Lane: a.Lane}).String() == k {
			n++
		}
	}
	for _, cr := range res.Rows {
		if cr.Status != "ok" && targetOf(cr) == k {
			n++
		}
	}
	return n
}

// targetOf is the target an attempt went to, as vendor@lane.
func targetOf(cr core.CallRow) string {
	return core.TargetKey{Vendor: cr.Vendor, VendorModel: cr.VendorModel, Lane: cmp.Or(cr.Lane, core.LaneSync)}.String()
}

// entryKey names a route entry in the executor's counters: vendor/vendor_model@lane.
func entryKey(vendor, vendorModel, lane string) string {
	return vendor + "/" + vendorModel + "@" + lane
}

// storeCtx is ctx without its cancel, for 10 seconds: a store write after a call that a stop does not cut off.
func storeCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
}
