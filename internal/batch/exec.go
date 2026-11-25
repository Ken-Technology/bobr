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
	storeTimeout     = 10 * time.Second // a store write after a call, which a stop does not cut off
	backOffFor       = time.Minute      // how long a limited refusal halves an entry's cap
	maxTargetRetries = 2                // the retries of one target a rule "retry" allows a row
	maxCallMS        = 600_000          // the largest deadline Call takes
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
	running  int                    // goroutines started and not returned: what Wait waits for
	inFlight int                    // rows holding a slot
	jobs     map[string]int         // rows holding a slot, by job
	entries  map[string]int         // rows holding a slot, by entry
	starts   map[string][]time.Time // slots taken in the last minute, by entry
	halved   map[string]time.Time   // until when a limited refusal halves an entry's cap
	busy     map[string]*busySpell  // flex entries the vendor said were busy
}

// busySpell is a flex entry the vendor said was busy: no row starts on it until until, and then one probe
// row alone until it answers, as the gate lets one trial through a circuit that opened.
type busySpell struct {
	until time.Time
	probe bool // a probe row is in flight
}

func newExecutor(workers int) *executor {
	return &executor{workers: max(workers, 1), jobs: map[string]int{}, entries: map[string]int{},
		starts: map[string][]time.Time{}, halved: map[string]time.Time{}, busy: map[string]*busySpell{}}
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
	if t.API == nil {
		return errors.New("batch: the executor needs the server's API")
	}
	st := t.store()
	if c.State == core.ChunkPlanned {
		moved, err := st.MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkRunning, core.ChunkMove{SubmittedAt: &t.Now})
		if err != nil {
			return ignoreConflict(err)
		}
		c = *moved
	}
	rows, err := st.ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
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

// run starts each row still running in the chunk as a slot frees, waits for them all, then ends the chunk. Rows
// not started when ctx ends go back to queued.
func (r *chunkRun) run(ctx context.Context, rows []core.BatchRow) {
	var wg sync.WaitGroup
	for i, row := range rows {
		if row.State != core.RowRunning || row.ChunkID != r.c.ID {
			continue
		}
		probe, ok := r.x.acquire(ctx, r)
		if !ok {
			for _, left := range rows[i:] {
				if left.State == core.RowRunning && left.ChunkID == r.c.ID {
					r.store(ctx, left, nil, outcome{to: core.RowQueued})
				}
			}
			break
		}
		wg.Add(1)
		r.x.goroutine(r, func() {
			defer wg.Done()
			r.runRow(ctx, row, probe)
		})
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

// runRow runs one row, holding a slot, until it leaves the chunk: answered, failed, or back to queued.
func (r *chunkRun) runRow(ctx context.Context, row core.BatchRow, probe bool) {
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
			if ctx.Err() != nil {
				r.store(ctx, row, nil, outcome{to: core.RowQueued})
			} else if err != nil {
				r.log.Warn("batch: a row's state could not be read; it is not sent", "job", r.job.ID, "chunk", r.c.ID, "err", err)
			}
			return
		}
		if openErr != nil {
			r.store(ctx, row, nil, outcome{to: core.RowFailed, kind: core.ErrBadRequest, msg: msgRowNotOpened})
			return
		}
		res, embed := r.call(ctx, row, txt)
		o := r.decide(ctx, row, res, embed)
		r.x.flexBusy(r, o, res)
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
		if probe, held = r.x.acquire(ctx, r); !held {
			r.store(ctx, row, nil, outcome{to: core.RowQueued})
			return
		}
	}
}

// call sends one row through the call pipeline on the chunk's lane, with the chunk's vendor first and never a
// target that failed the row, under the row's own deadline on flex. embed is an embedding's answer.
func (r *chunkRun) call(ctx context.Context, row core.BatchRow, txt RowText) (res *api.CallResult, embed *core.EmbedResponse) {
	in := api.CallInput{
		Principal: core.Principal{Project: r.job.Project, Name: r.job.CreatedBy, Kind: r.job.CreatedByKind, Role: core.RoleCall},
		Operation: r.job.Operation, Tenant: row.Tenant, Entity: row.Entity, Unit: row.Unit,
		Lane: r.c.Lane, CallID: row.ID, AttemptBase: row.Attempts, JobID: r.job.ID,
	}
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
		in.DeadlineMS = min(d.Milliseconds(), maxCallMS)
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
	attempts := row.Attempts + len(res.Rows)
	flex := r.c.Lane == core.LaneFlex
	switch {
	case ctx.Err() != nil: // the server stops: the call was cut off
		return outcome{to: core.RowQueued, kind: kind, msg: msg}
	case kind == core.ErrLimited: // back-pressure from bobr's own limits
		r.x.backOff(r, res.Rows)
		return outcome{to: core.RowQueued, kind: kind, msg: msg}
	case flex && kind == core.ErrPrivacy: // a privacy requirement runs on sync only
		return r.requeue(row, res, kind, msg, r.flexTargets(), true)
	case flex && busyKind(kind) && attempts < core.BatchMaxAttempts:
		wait := flexBusyWait
		var ve *core.VendorError
		if errors.As(res.Err, &ve) && ve.RetryAfter > 0 {
			wait = ve.RetryAfter
		}
		now := r.clock.Now()
		if last, ok := r.lastMoment(now); ok && !now.Add(wait).Before(last) {
			return r.requeue(row, res, kind, msg, r.flexTargets(), false) // escalated to sync
		}
		return outcome{to: core.RowRunning, kind: kind, msg: msg, wait: wait}
	}
	// The failure table: the rule of the entry the last attempt used.
	rv, _ := r.entryOf(last)
	action := route.ActionFor(rv, kind)
	if action == core.ActionStop || attempts >= core.BatchMaxAttempts {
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
	return r.requeue(row, res, kind, msg, exclude, false)
}

// requeue sends a row back to queued with exclude added to its excluded targets; it fails with kind when that
// leaves it no target in the job's lanes (syncOnly: on sync only).
func (r *chunkRun) requeue(row core.BatchRow, res *api.CallResult, kind core.ErrorKind, msg string, exclude []string, syncOnly bool) outcome {
	excluded := append(slices.Clone(row.Excluded), exclude...)
	var vendors []string
	if res.Resolved != nil {
		vendors = res.Resolved.Settings.Vendors
		syncOnly = syncOnly || !res.Resolved.Privacy.Empty()
	}
	for _, lane := range jobLanes(&r.job) {
		if syncOnly && lane != core.LaneSync {
			continue
		}
		for _, tier := range LaneRoute(r.spec.Route, vendors, lane) {
			for _, rv := range tier.Vendors {
				if _, a := batchAPI(r.tk.Env, r.snap.Vendors[rv.Vendor]); lane == core.LaneBatch && a == nil {
					continue
				}
				if k := (core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: lane}); !slices.Contains(excluded, k.String()) {
					return outcome{to: core.RowQueued, kind: kind, msg: msg, exclude: exclude}
				}
			}
		}
	}
	return outcome{to: core.RowFailed, kind: kind, msg: msg, exclude: exclude}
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
	wctx, cancel := storeCtx(ctx)
	defer cancel()
	moved, err := r.st.ExecMoveRow(wctx, r.job.ID, r.c.ID, row.Seq, moves)
	if err != nil {
		r.log.Warn("batch: a row's move was not stored", "job", r.job.ID, "chunk", r.c.ID, "seq", row.Seq, "err", err)
		return false
	}
	if !moved && n > 0 {
		lt := core.LaneTotals{Attempts: int64(n), CostUSD: res.CostUSD, SupersededUSD: res.CostUSD}
		if err := r.st.AddJobTotals(wctx, r.job.ID, r.c.Lane, lt); err != nil {
			r.log.Warn("batch: the cost of a superseded call was not added to the job", "job", r.job.ID, "err", err)
		}
	}
	return moved
}

// syncEquivalent is what an attempt would have cost on sync: its own cost on sync, else the Accountant's price.
func (r *chunkRun) syncEquivalent(res *api.CallResult, cr core.CallRow) float64 {
	if cr.Lane == "" || cr.Lane == core.LaneSync {
		return cr.CostUSD
	}
	if res.Resolved == nil || !hasUsage(cr.Usage) {
		return 0
	}
	usd, _ := r.tk.Env.Steps.Accountant.SyncEquivalent(&r.tk, res.Resolved, cr.Vendor, cr.Usage)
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

// acquire waits for a slot for one of r's rows, in steps of 50 ms; false when ctx ended first. probe is true
// when the row is the probe of a busy flex entry.
func (x *executor) acquire(ctx context.Context, r *chunkRun) (probe, ok bool) {
	for {
		if probe, ok = x.take(r, r.clock.Now()); ok {
			return probe, true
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

// release gives back a slot; a probe's end leaves the entry's busy spell to its answer (flexBusy).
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

// flexBusy starts or extends a busy spell of a flex chunk's entry when a row found the vendor busy (for the
// vendor's Retry-After, else 30 seconds), and ends it when a row was answered.
func (x *executor) flexBusy(r *chunkRun, o outcome, res *api.CallResult) {
	if r.c.Lane != core.LaneFlex {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	switch {
	case o.to == core.RowSucceeded:
		delete(x.busy, r.entry)
	case busyKind(o.kind):
		b := x.busy[r.entry]
		if b == nil {
			b = &busySpell{}
			x.busy[r.entry] = b
		}
		wait := flexBusyWait
		var ve *core.VendorError
		if errors.As(res.Err, &ve) && ve.RetryAfter > 0 {
			wait = ve.RetryAfter
		}
		if until := r.clock.Now().Add(wait); until.After(b.until) {
			b.until = until
		}
	}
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
// circuit_open, which a rate_limit with Retry-After opens for that long.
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
