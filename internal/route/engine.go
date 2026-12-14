// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package route is the route engine: it runs one call across the tiers of its effective route.
package route

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// MaxWeight is the largest weight the pick uses; a larger one counts as MaxWeight.
const MaxWeight = 1_000_000

// Engine implements core.Router.
//
// It walks the tiers of r.Model.Route in order. Inside a tier it draws the
// vendors it has not tried yet, by weight. After a failed or refused attempt it
// follows the route vendor's rule for the failure kind (ActionFor): retry the
// same vendor, try another vendor of the tier, go to the next tier, or stop.
//
// With a reserve (RouteHints.Reserve) and a deadline on ctx, an attempt on a
// tier before the last ends at the deadline less the reserve, or at its own
// timeout_ms when sooner, and one that would start later is skipped: the last
// tier keeps the reserve. A cut or skipped attempt is a timeout that moves on
// to the next vendor, whatever its rule, and never counts toward a circuit.
// So does an attempt that declined a field the caller set (VendorError.Declined).
//
// A route vendor whose max_input_tokens the call's input estimate (RouteHints.InputEstimate) is over is skipped
// before the gate: nothing goes to it, and it is reported as a refused attempt of kind context_length with
// VendorError.OverInput. The engine moves on to the next vendor, whatever its rule. The call answers that error only
// when it is all there is: when every vendor the call reached was skipped for its input.
//
// A route vendor with retry_ms (RouteVendor.RetryMS) retries by that budget instead of MaxRetries and MaxWait: its
// tries and the waits between them take at most retry_ms of wall time from its first try in the call, over every run
// of the engine inside Rule, and no more than core.MaxRetryMS from the call's first try, whichever ends first. No
// retry starts with less than MinRetryLeft of the budget, and each retry's timeout_ms is cut to what is left of it. A
// later run's first try of an entry an earlier run started counts as a retry: it is cut the same, and skipped when
// no more than MinRetryLeft is left. An entry's first try in the call always runs with its own timeout_ms.
type Engine struct {
	Gate       core.Gate
	MaxRetries int                                              // retries of one target in one call; 0 means 2, below 0 means none
	MaxWait    time.Duration                                    // the longest wait before a retry; 0 means 10 seconds
	Rand       func() float64                                   // a number in [0, 1), for the pick and the jitter; nil means math/rand/v2's Float64
	Sleep      func(ctx context.Context, d time.Duration) error // nil means a timer that ends early with ctx.Err() when ctx ends
	Now        func() time.Time                                 // the clock of a retry_ms budget; nil means time.Now
	Log        *slog.Logger                                     // where a send that panicked logs its stack; nil means slog.Default()
}

var _ core.Router = (*Engine)(nil)

// New returns an engine on gate g with every default.
func New(g core.Gate) *Engine { return &Engine{Gate: g} }

// ActionFor is what the engine does after a failure of kind k on rv:
// rv.On[k] when set, else core.DefaultActions[k], else core.ActionNextVendor.
func ActionFor(rv core.RouteVendor, k core.ErrorKind) core.Action {
	if a := rv.On[k]; a != "" {
		return a
	}
	if a, ok := core.DefaultActions[k]; ok {
		return a
	}
	return core.ActionNextVendor
}

// Do runs one call. It implements core.Router: it never reads the route from
// snap, never writes into r.Model.Route, and reports every try, sent or
// refused, to onAttempt exactly once. A send that panics is a try that failed
// with a server_error (see send).
func (e *Engine) Do(ctx context.Context, snap *core.Snapshot, r *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	if !hasVendor(r.Model.Route) {
		return core.Errorf(core.ErrInvalid, "model %s has no route", r.ModelName)
	}
	reserveAt, last := reserveFor(ctx, r.Model.Route, h.Reserve)
	budgets := budgetsOf(ctx)
	c := callErr{budgets: budgets}
	for tier, tr := range r.Model.Route {
		var cut time.Time // when an attempt on this tier ends to keep the reserve; zero for none
		if tier < last {
			cut = reserveAt
		}
		tried := make([]bool, len(tr.Vendors))
	vendors:
		for {
			i := pick(tr.Vendors, tried, e.rand())
			if i < 0 {
				break // every vendor of this tier was tried
			}
			tried[i] = true
			rv := tr.Vendors[i]
			for retries := 0; ; retries++ {
				if err := ctx.Err(); err != nil {
					return c.stopped(err)
				}
				if rv.OverInput(h.InputEstimate) {
					// Never on a retry: the skip moves on, and the vendor could not take the input on any try.
					att := overInput(snap, r.ModelName, tier, rv, h.InputEstimate)
					onAttempt(att)
					c.add(att, false)
					continue vendors
				}
				target := rv
				// A retry, or the first try in this run of an entry the call tried before (an earlier run, or another
				// tier with the same entry), runs on the entry's budget: cut to what is left of it. The latter is
				// skipped when no more than MinRetryLeft is left; a retry's wait already kept it that much.
				left, started := budgets.left(rv, e.now())
				budgeted := rv.RetryMS > 0 && (retries > 0 || started)
				if budgeted {
					if retries == 0 && left <= MinRetryLeft {
						budgets.spend()
						c.skipped = true
						continue vendors
					}
					target.TimeoutMS = cutTimeout(rv.TimeoutMS, left) // it runs no longer than its budget
				}
				att, sent, missing := e.try(ctx, snap, r.ModelName, tier, target, h.CallID, send, cut)
				onAttempt(att)
				if att.Err == nil {
					return nil
				}
				if att.Committed {
					return att.Err
				}
				c.add(att, sent)
				left, _ = budgets.left(rv, e.now())
				action := ActionFor(rv, att.Err.Kind)
				if missing || att.Err.Reserve || att.Err.Declined != "" {
					// A reserve cut skips every other try before the last tier, down to it. A declined field came
					// from the caller's request, not the vendor's health, and another vendor may take it.
					action = core.ActionNextVendor
				}
				if rv.RetryMS > 0 && left <= MinRetryLeft && (budgeted || action == core.ActionRetry) {
					// The budget stopped a retry: this try ran on it, or its rule says retry. Whatever ends the
					// call, it waited as long as the route allows. A first try refused at once whose kind no rule
					// retries waited nothing, whatever the budget.
					budgets.spend()
				}
				if action == core.ActionRetry {
					wait, ok, spent := e.retryWait(ctx, rv, retries, att.Err.RetryAfter, cut, left)
					if spent {
						budgets.spend()
					}
					if ok {
						if err := e.sleep(ctx, wait); err != nil {
							return c.stopped(err)
						}
						continue
					}
					action = core.ActionNextVendor
				}
				switch action {
				case core.ActionStop:
					return c.err()
				case core.ActionNextTier:
					break vendors
				default:
					continue vendors
				}
			}
		}
	}
	return c.err()
}

// try makes one try of rv: it builds the target, asks the gate, and sends with
// the route vendor's timeout, and the try's score when the gate is a
// core.ScoringGate. sent is false for a refused target and for a
// vendor missing from the registry; missing is true for the latter.
//
// cut, when set, is when the route's reserve for its last tier ends the try: a try that would start then or
// later is skipped, and one that fails uncommitted after its context ended there is a reserve timeout. Both
// carry VendorError.Reserve, which the gate never counts. A skipped try also carries NotSent: nothing went to
// the vendor, so its row is refused and a calls budget never counts it.
func (e *Engine) try(ctx context.Context, snap *core.Snapshot, model string, tier int, rv core.RouteVendor, callID string, send core.Send, cut time.Time) (att core.Attempt, sent, missing bool) {
	t, err := simple.TargetFor(snap, model, tier, rv)
	if err != nil {
		return core.Attempt{
			Target: core.Target{Project: snap.Project, Model: model, Vendor: rv.Vendor, VendorModel: rv.VendorModel, Route: rv, Tier: tier},
			Err:    &core.VendorError{Kind: core.ErrServer, Message: "bobr: vendor " + rv.Vendor + " is not registered"},
		}, false, true
	}
	if !cut.IsZero() && !time.Now().Before(cut) {
		return core.Attempt{Target: t, Err: &core.VendorError{Kind: core.ErrTimeout, Reserve: true, NotSent: true,
			Message: "bobr: skipped to keep the route's reserve_ms for its last tier"}}, false, false
	}
	var score func(*core.VendorError)
	var done func(core.Usage, *core.VendorError)
	var refused *core.VendorError
	if sg, ok := e.Gate.(core.ScoringGate); ok {
		score, done, refused = sg.AllowScored(t)
	} else {
		done, refused = e.Gate.Allow(t)
	}
	if refused != nil {
		return core.Attempt{Target: t, Err: refused}, false, false
	}
	sctx, cancel := ctx, context.CancelFunc(func() {})
	if rv.TimeoutMS > 0 {
		sctx, cancel = context.WithTimeout(ctx, timeout(rv.TimeoutMS))
	}
	if !cut.IsZero() {
		var stop context.CancelFunc
		sctx, stop = core.WithReserve(sctx, cut)
		cancelTimeout := cancel
		cancel = func() { stop(); cancelTimeout() }
	}
	if score != nil {
		sctx = core.WithScore(sctx, score) // a realtime socket scores its 101 (core.ScoreAttempt)
	}
	att = e.send(sctx, t, callID, send)
	att.Err = core.ReserveCut(sctx, att.Err, att.Committed)
	cancel()
	done(att.Usage, att.Err)
	return att, true, false
}

// overInput is the attempt of rv skipped because the call's input estimate n is over its max_input_tokens: kind
// context_length, NotSent and OverInput, with bobr's own message, which holds no request text. A vendor missing from
// the registry gets the bare target try would report: the skip, not the registry, is why nothing went to it.
func overInput(snap *core.Snapshot, model string, tier int, rv core.RouteVendor, n int) core.Attempt {
	t, err := simple.TargetFor(snap, model, tier, rv)
	if err != nil {
		t = core.Target{Project: snap.Project, Model: model, Vendor: rv.Vendor, VendorModel: rv.VendorModel, Route: rv, Tier: tier}
	}
	return core.Attempt{Target: t, Err: &core.VendorError{Kind: core.ErrContextLength, NotSent: true, OverInput: true,
		Message: fmt.Sprintf("bobr: skipped: the input is about %d tokens, over this entry's max_input_tokens of %d", n, *rv.MaxInputTokens)}}
}

// send is send(ctx, t), with a panic turned into an attempt that failed with a server_error. A send that
// panics (an adapter tripping on a vendor's garbage) may have been billed, so it is reported like any failed
// try: its row is written, the gate gets back its concurrency slot and its trial, and the route's rule for a
// server_error runs. Only the panic's type and the stack are logged: its value might hold request or answer text.
func (e *Engine) send(ctx context.Context, t core.Target, callID string, send core.Send) (att core.Attempt) {
	start := time.Now()
	defer func() {
		if p := recover(); p != nil {
			log := e.Log
			if log == nil {
				log = slog.Default()
			}
			log.Error("panic", "call_id", callID, "vendor", t.Vendor, "model", t.Model, "type", fmt.Sprintf("%T", p), "stack", string(debug.Stack()))
			att = core.Attempt{Target: t, Latency: time.Since(start),
				Err: &core.VendorError{Kind: core.ErrServer, Message: "bobr: the attempt panicked"}}
		}
	}()
	return send(ctx, t)
}

// timeout is a route vendor's timeout_ms as a Duration. It is capped first, in 64 bits on every platform:
// a larger value would wrap to a Duration that is negative or far too short.
func timeout(ms int) time.Duration {
	return time.Duration(min(int64(ms), math.MaxInt64/int64(time.Millisecond))) * time.Millisecond
}

// reserveFor is when an attempt on a tier before last, the route's last tier with a vendor, ends to keep reserve
// for that tier: the call's deadline less reserve. It is zero, keeping nothing, with no reserve or no deadline.
func reserveFor(ctx context.Context, route []core.Tier, reserve time.Duration) (at time.Time, last int) {
	last = core.LastTier(route)
	if dl, ok := ctx.Deadline(); ok && reserve > 0 {
		at = dl.Add(-reserve)
	}
	return at, last
}

// MinRetryLeft is the least of a route vendor's retry_ms a retry starts with. No retry starts with less: a try cut
// that short would often only be billed and cut off. The last wait is cut so its try still has it, so a retry_ms of
// MinRetryLeft or less makes no retry.
const MinRetryLeft = core.MinRetryLeftMS * time.Millisecond

// The backoff of a route vendor with retry_ms: from budgetFirst, doubling up to budgetMax.
const (
	budgetFirst = time.Second
	budgetMax   = 30 * time.Second
)

// retryWait is the wait before retry number retries+1 of rv, and whether that retry may be made: a wait that
// ends before the call's deadline and before cut, when set, and by rv's budget when it sets retry_ms, else under
// MaxRetries and at most MaxWait.
//
// With retry_ms, left is what is left of rv's budget. The wait is the backoff, from budgetFirst doubling up to
// budgetMax, cut so that the retry's try still has MinRetryLeft of the budget, or retryAfter when that is longer; a
// wait that leaves less makes no retry. spent reports that the budget, not the deadline or cut, made none.
func (e *Engine) retryWait(ctx context.Context, rv core.RouteVendor, retries int, retryAfter time.Duration, cut time.Time, left time.Duration) (wait time.Duration, ok, spent bool) {
	if rv.RetryMS > 0 {
		wait = max(retryAfter, min(e.jitter(min(budgetFirst<<min(retries, 5), budgetMax)), left-MinRetryLeft))
		if wait <= 0 || wait+MinRetryLeft > left {
			return 0, false, true
		}
	} else {
		maxRetries, maxWait := e.MaxRetries, e.MaxWait
		if maxRetries == 0 {
			maxRetries = 2
		}
		if maxWait == 0 {
			maxWait = 10 * time.Second
		}
		if retries >= maxRetries {
			return 0, false, false
		}
		wait = retryAfter
		if wait <= 0 {
			wait = e.jitter(250 * time.Millisecond << retries)
		}
		if wait > maxWait {
			return 0, false, false
		}
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= wait {
		return 0, false, false
	}
	if !cut.IsZero() && time.Until(cut) <= wait {
		return 0, false, false
	}
	return wait, true, false
}

// jitter is backoff b moved by up to 20% either way, so calls that failed together do not retry together.
func (e *Engine) jitter(b time.Duration) time.Duration {
	return b*4/5 + time.Duration(e.rand()*float64(b*2/5))
}

// cutTimeout is a route vendor's timeout_ms ms cut to left, what is left of its retry budget: in whole milliseconds,
// rounded up so the try ends at or after the budget does, and at least 1, since 0 means no timeout.
func cutTimeout(ms int, left time.Duration) int {
	l := int(max((left+time.Millisecond-1)/time.Millisecond, 1))
	if ms > 0 && ms < l {
		return ms
	}
	return l
}

// budgetsKey is the context key of a call's retryBudgets (Rule).
type budgetsKey struct{}

// retryBudgets keeps when the call made its first try, which starts its bound on every budget (core.MaxRetryMS),
// and, for each route vendor with retry_ms, when the call first tried it, which starts its budget, and whether any
// of those budgets ran out. Rule keeps one for the whole call, so a router inside that runs the engine again does
// not start a budget over, and every error of the call after a budget ran out says so.
type retryBudgets struct {
	mu    sync.Mutex
	begun bool      // the call made its first try
	first time.Time // when, once begun
	start map[string]time.Time
	out   bool
}

// budgetsOf is the call's retryBudgets from ctx (Rule), or a new one for this run when no Rule is around the engine.
func budgetsOf(ctx context.Context) *retryBudgets {
	if b, ok := ctx.Value(budgetsKey{}).(*retryBudgets); ok {
		return b
	}
	return &retryBudgets{}
}

// budgetKey names a route entry across runs: a run can reorder the route, and a pool or a tenant key copies it.
func budgetKey(rv core.RouteVendor) string {
	return rv.Vendor + "\x00" + rv.VendorModel + "\x00" + rv.Credential + "\x00" + rv.LaneOf() + "\x00" + rv.ServiceTier
}

// left is what is left at now of rv's retry_ms, counted from rv's first try in the call, and never more than what is
// left of core.MaxRetryMS from the call's first try. It is asked for before every try: the first time it is asked
// starts the call's bound, and the first time it is asked for rv starts rv's budget. started reports that rv's
// budget had started before this ask, at a try of an earlier run or an earlier tier. It is 0, false for a route
// vendor with no retry_ms.
func (b *retryBudgets) left(rv core.RouteVendor, now time.Time) (left time.Duration, started bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.begun {
		b.begun, b.first = true, now
	}
	if rv.RetryMS <= 0 {
		return 0, false
	}
	k := budgetKey(rv)
	start, started := b.start[k]
	if !started {
		if b.start == nil {
			b.start = map[string]time.Time{}
		}
		start, b.start[k] = now, now
	}
	return min(timeout(rv.RetryMS)-now.Sub(start), timeout(core.MaxRetryMS)-now.Sub(b.first)), started
}

// spend records that a route vendor's budget ran out: no retry of it fits in what is left.
func (b *retryBudgets) spend() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.out = true
}

// spent reports whether a route vendor's budget ran out in the call.
func (b *retryBudgets) spent() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) rand() float64 {
	if e.Rand != nil {
		return e.Rand()
	}
	return rand.Float64()
}

func (e *Engine) sleep(ctx context.Context, d time.Duration) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// pick draws one vendor not yet tried, with probability proportional to its
// weight, from u in [0, 1). It returns -1 when every vendor was tried.
func pick(vs []core.RouteVendor, tried []bool, u float64) int {
	total, last := 0, -1
	for i, v := range vs {
		if !tried[i] {
			total += weight(v)
			last = i
		}
	}
	if last < 0 {
		return -1
	}
	x := min(max(int(u*float64(total)), 0), total-1)
	for i, v := range vs {
		if tried[i] {
			continue
		}
		if x < weight(v) {
			return i
		}
		x -= weight(v)
	}
	return last
}

// weight is a route vendor's weight in the pick: below 1 counts as 1, above MaxWeight as MaxWeight.
func weight(v core.RouteVendor) int {
	return min(max(v.Weight, 1), MaxWeight)
}

func hasVendor(route []core.Tier) bool {
	for _, t := range route {
		if len(t.Vendors) > 0 {
			return true
		}
	}
	return false
}

// callErr keeps what the call's error is made of: why each reported attempt
// failed, the last reported error, the last error of an attempt that was sent,
// the last speed decline (core.DeclineSpeed), which last and lastSent leave out,
// the last skip for the input's size (VendorError.OverInput), which they leave out too,
// whether the run skipped an entry whose retry_ms an earlier run spent, and what
// decides whether it keeps the field a vendor declined (Declines).
type callErr struct {
	tried    []string
	last     *core.VendorError
	lastSent *core.VendorError
	speed    *core.VendorError
	over     *core.VendorError // an entry skipped because the input is over its max_input_tokens
	skipped  bool              // an entry was skipped, not tried: no retry of it fit what was left of its retry_ms
	budgets  *retryBudgets     // whether a route vendor's retry_ms ran out (VendorError.Waited)
	Declines
}

func (c *callErr) add(att core.Attempt, sent bool) {
	c.tried = append(c.tried, att.Target.Vendor+": "+string(att.Err.Kind))
	switch {
	case att.Err.Declined == core.DeclinedSpeed:
		c.speed = att.Err
	case att.Err.OverInput:
		c.over = att.Err
	case sent:
		c.last, c.lastSent = att.Err, att.Err
	default:
		c.last = att.Err
	}
	c.Add(att.Err)
}

// Declines decides whether a failed call's error keeps the field a vendor declined (VendorError.Declined): it
// keeps the last error a vendor declined, and whether a vendor failed or was skipped for a reason a retry can
// change (open). The engine counts one run's attempts with it. The budget router, which can run the engine more
// than once and drops entries before it runs, counts the whole call with one of its own and rules on the last
// run's error with Apply. Rule, the outermost router, counts the whole call once more. The pool, which can rerun
// the engine, and the billing hold, which drops held entries, use no Declines of their own: they mark Rule's count
// open for an entry they left out for a reason a retry can change (Opened).
//
// It errs toward open on purpose: a 429 before a decline from the same vendor counts as open, and so does a vendor
// left out where the engine would not have reached it. A false 5xx costs the caller a retry; a false 400 loses a
// call a retry could serve.
type Declines struct {
	declined *core.VendorError
	open     bool
}

// Add counts the error of one failed attempt, sent or not. A fast entry's speed decline (core.DeclineSpeed) names no
// field the caller set, so it is never the declined error: it counts as its kind, unavailable, which is settled.
func (d *Declines) Add(e *core.VendorError) {
	switch {
	case e.Declined == core.DeclinedSpeed:
	case e.Declined != "":
		d.declined = e
	case !settled(e.Kind):
		d.open = true
	}
}

// settled reports whether a failure of kind k, sent or not, says the vendor cannot serve the call as asked, which
// no retry changes: unavailable (a request shape its adapter cannot send, or a model it does not serve), privacy,
// bad_request and context_length. Every other kind can change: a 5xx, an open circuit, a limit, a budget, a
// timeout, a vendor missing from the registry.
func settled(k core.ErrorKind) bool {
	switch k {
	case core.ErrUnavailable, core.ErrPrivacy, core.ErrBadRequest, core.ErrContextLength:
		return true
	}
	return false
}

// Open counts a vendor the call did not try for a reason a retry can change, such as its time running out or a
// spent budget.
func (d *Declines) Open() { d.open = true }

// keep reports whether the call's error keeps Declined: a vendor declined the call, and none is open.
func (d *Declines) keep() bool { return d.declined != nil && !d.open }

// Apply is err, a call's error built from part of what d counted, ruled on by all of it: a copy without Declined
// when a vendor is open, or a copy of the last declined error when err has no Declined and no vendor is open.
// Any other err comes back as it is.
func (d *Declines) Apply(err error) error {
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		return err
	}
	switch keep := d.keep(); {
	case keep && ve.Declined == "":
		out := *d.declined
		return &out
	case !keep && ve.Declined != "":
		out := *ve
		out.Declined = ""
		return &out
	}
	return err
}

// err is the call's error: the last sent attempt's error, or the last reported
// one when none was sent. With more than one attempt it is a copy whose
// message ends with why each target was dropped. An attempt's own error is
// never changed, since its row was built from it.
//
// It carries Waited when a route vendor's retry_ms ran out in the call, whatever ended it. A run that tried nothing,
// as every entry it reached had spent its retry_ms in an earlier run of the call, answers a timeout that says so.
//
// A skip for the input's size (VendorError.OverInput) loses to any error a retry can change, sent or refused, since
// that vendor might take the input, and to a vendor's own answer (SkipWins). It wins over a speed decline and over a
// refusal no vendor answered of a kind no retry changes (settled), such as an adapter that cannot send the call's
// shape: neither says anything about the input, which is what the caller has to change. So a run whose every entry
// was skipped for it answers context_length, as a vendor that refused the input itself would.
//
// A speed decline (core.DeclineSpeed) is bobr's reading of a vendor's 4xx to a fast entry, made only to move the
// call on to a standard tier. It is not the caller's error, so the call never answers it while another attempt
// failed: the standard tier's own error wins, sent or not, so a standard tier whose circuit is open or that is limited
// answers that, which says when to retry. A call whose every attempt declined its speed answers the last decline as
// a vendor failure, server_error: the vendor refused bobr's fast mode, not a field the caller set.
//
// It keeps the field a vendor declined (Declined), which the caller's answer
// depends on, only when no other attempt is open: every vendor the route
// considered declined the call or could not serve it either (settled). Then
// the error is the last declined attempt's, in any route order. A vendor that
// failed or was skipped for a reason a retry can change, such as a 5xx or an
// open circuit, might have served the call, so it is not a request that has
// to change.
func (c *callErr) err() error {
	e := c.lastSent
	if e == nil {
		e = c.last
	}
	if c.over != nil && (e == nil && !c.skipped || e != nil && skipWins(e)) {
		e = c.over // nothing else, or a refusal that says nothing about the input, which is what to fix
	}
	if e == nil && c.speed != nil {
		failed := *c.speed
		failed.Kind, failed.Declined = core.ErrServer, ""
		e = &failed
	}
	if e == nil && c.skipped {
		return &core.VendorError{Kind: core.ErrTimeout, Waited: true,
			Message: "bobr: no try was made: the route's retry_ms ran out earlier in the call"}
	}
	if e == nil {
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: no attempt was made"}
	}
	keep := c.keep()
	if keep {
		e = c.declined
	}
	waited := c.budgets.spent()
	if len(c.tried) < 2 && (keep || e.Declined == "") && !waited {
		return e
	}
	msg := e.Message
	if len(c.tried) > 1 {
		msg = "tried " + strings.Join(c.tried, ", ")
		if e.Message != "" {
			msg = e.Message + "; " + msg
		}
	}
	out := &core.VendorError{Kind: e.Kind, HTTPStatus: e.HTTPStatus, RetryAfter: e.RetryAfter, Message: msg, Waited: waited}
	if keep {
		out.Declined = e.Declined
	}
	return out
}

// SkipWins reports whether a skip for the input's size (VendorError.OverInput) is a call's error over err, the error
// of another attempt or run of the call: err is nil, a fast entry's speed decline, or a refusal no vendor answered
// (no HTTP status) of a kind no retry changes (settled), such as an adapter that cannot send the call's shape. None
// of these says anything about the input. Any other error wins over the skip: a vendor's own answer, or a failure a
// retry can change, since that vendor might take the input. The engine rules on one run's attempts with it; the
// budget router and a flex call that goes on to sync, which run the route more than once, rule on a run's error.
func SkipWins(err error) bool {
	if err == nil {
		return true
	}
	var e *core.VendorError
	return errors.As(err, &e) && skipWins(e)
}

// skipWins is SkipWins for e, which is not nil.
func skipWins(e *core.VendorError) bool {
	return e.Declined == core.DeclinedSpeed || e.HTTPStatus == 0 && settled(e.Kind)
}

// stopped is the call's error when ctx ended before a try: the call's error
// when an attempt was reported, else a timeout or a cancellation of its own.
// The try ctx ended before was skipped for time, which a retry can change.
// Entries skipped for the input's size were never tried: with nothing else
// reported, the call ended before an attempt could start.
func (c *callErr) stopped(ctxErr error) error {
	if c.last != nil || c.speed != nil {
		c.Open()
		return c.err()
	}
	kind := core.ErrCanceled
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		kind = core.ErrTimeout
	}
	return &core.VendorError{Kind: kind, Message: "bobr: the call ended before an attempt could start"}
}
