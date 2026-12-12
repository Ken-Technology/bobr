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
type Engine struct {
	Gate       core.Gate
	MaxRetries int                                              // retries of one target in one call; 0 means 2, below 0 means none
	MaxWait    time.Duration                                    // the longest wait before a retry; 0 means 10 seconds
	Rand       func() float64                                   // a number in [0, 1), for the pick and the jitter; nil means math/rand/v2's Float64
	Sleep      func(ctx context.Context, d time.Duration) error // nil means a timer that ends early with ctx.Err() when ctx ends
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
	var c callErr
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
				att, sent, missing := e.try(ctx, snap, r.ModelName, tier, rv, h.CallID, send, cut)
				onAttempt(att)
				if att.Err == nil {
					return nil
				}
				if att.Committed {
					return att.Err
				}
				c.add(att, sent)
				action := ActionFor(rv, att.Err.Kind)
				if missing || att.Err.Reserve {
					action = core.ActionNextVendor // every other try before the last tier is skipped, down to it
				}
				if action == core.ActionRetry {
					if wait, ok := e.retryWait(ctx, retries, att.Err.RetryAfter, cut); ok {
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

// retryWait is the wait before retry number retries+1 of one target, and
// whether that retry may be made: under MaxRetries, a wait of at most MaxWait,
// and a wait that ends before the call's deadline and before cut, when set.
func (e *Engine) retryWait(ctx context.Context, retries int, retryAfter time.Duration, cut time.Time) (time.Duration, bool) {
	maxRetries, maxWait := e.MaxRetries, e.MaxWait
	if maxRetries == 0 {
		maxRetries = 2
	}
	if maxWait == 0 {
		maxWait = 10 * time.Second
	}
	if retries >= maxRetries {
		return 0, false
	}
	wait := retryAfter
	if wait <= 0 {
		// The backoff, with a jitter of plus or minus 20%, so calls that failed together do not retry together.
		b := 250 * time.Millisecond << retries
		wait = b*4/5 + time.Duration(e.rand()*float64(b*2/5))
	}
	if wait > maxWait {
		return 0, false
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= wait {
		return 0, false
	}
	if !cut.IsZero() && time.Until(cut) <= wait {
		return 0, false
	}
	return wait, true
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
// and what decides whether it keeps the field a vendor declined (Declines).
type callErr struct {
	tried    []string
	last     *core.VendorError
	lastSent *core.VendorError
	Declines
}

func (c *callErr) add(att core.Attempt, sent bool) {
	c.tried = append(c.tried, att.Target.Vendor+": "+string(att.Err.Kind))
	c.last = att.Err
	if sent {
		c.lastSent = att.Err
	}
	c.Add(att)
}

// Declines decides whether a failed call's error keeps the field a vendor declined (VendorError.Declined): it
// keeps the last error a vendor declined, and whether a vendor failed, was skipped or was left out for a reason a
// retry can change (open). The engine counts one run's attempts with it. A router around the engine that runs it
// more than once, or drops a vendor before it runs, counts the whole call with one of its own and rules on the last
// run's error with Apply. Rule, the outermost router, counts the whole call once more, and a router inside it marks
// that count for a vendor it left out for a reason a retry can change (LeftOut, Opened).
//
// A target, a vendor, vendor model and credential, is open when one of its attempts failed for a reason a retry
// can change and none declined the field: a target that declined it cannot serve the call as asked, whatever else
// it answered, such as the 429 a pool absorbed before it ran the same target again. An entry a router left out of
// a tier is open unless the engine would not have reached it: a settled failure whose rule is stop ended the call
// in that tier or an earlier one, or one whose rule is next_tier left that tier.
type Declines struct {
	declined *core.VendorError
	failed   map[target]bool // the targets that failed or were skipped for a reason a retry can change
	settled  map[target]bool // the targets that declined the field
	left     map[int]bool    // the tiers a router left an entry out of (LeftOut)
	passed   map[int]bool    // the tiers a settled failure's next_tier rule left
	stopped  bool            // a settled failure's stop rule ended the call
	stopTier int             // the tier it ended in
	opened   bool            // a vendor the call did not try, wherever it is, may serve it later (Open)
}

// target is what Declines tells attempts apart by: the pool's and the gate's key of a target.
type target struct{ vendor, vendorModel, credential string }

// Add counts one attempt that failed, sent or not. An attempt that did not fail counts nothing.
func (d *Declines) Add(a core.Attempt) {
	e := a.Err
	if e == nil {
		return
	}
	k := target{a.Target.Vendor, a.Target.VendorModel, a.Target.Route.Credential}
	switch {
	case e.Declined != "":
		d.declined = e
		set(&d.settled, k)
	case !settled(e.Kind):
		set(&d.failed, k)
		return
	}
	// A settled failure: the route's rule for it is what the engine did next.
	switch ActionFor(a.Target.Route, e.Kind) {
	case core.ActionStop:
		d.stopped, d.stopTier = true, a.Target.Tier
	case core.ActionNextTier:
		set(&d.passed, a.Target.Tier)
	}
}

func set[K comparable](m *map[K]bool, k K) {
	if *m == nil {
		*m = map[K]bool{}
	}
	(*m)[k] = true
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

// Open counts a vendor the call did not try for a reason a retry can change, such as its time running out, a spent
// budget, or a budget's switch away from the model whose vendors it would have tried. It counts wherever the
// vendor would have been.
func (d *Declines) Open() { d.opened = true }

// LeftOut counts an entry of tier tier of the call's route that a router left out for a reason a retry can change,
// such as a billing hold, a full pool member or a hard budget. It counts as open only where the engine would have
// reached it (Declines).
func (d *Declines) LeftOut(tier int) { set(&d.left, tier) }

// isOpen reports whether a vendor of the call failed, was skipped or was left out for a reason a retry can change.
func (d *Declines) isOpen() bool {
	if d.opened {
		return true
	}
	for k := range d.failed {
		if !d.settled[k] {
			return true
		}
	}
	for t := range d.left {
		if !d.passed[t] && (!d.stopped || t < d.stopTier) {
			return true
		}
	}
	return false
}

// keep reports whether the call's error keeps Declined: a vendor declined the call, and none is open.
func (d *Declines) keep() bool { return d.declined != nil && !d.isOpen() }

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
	if e == nil {
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: no attempt was made"}
	}
	keep := c.keep()
	if keep {
		e = c.declined
	}
	if len(c.tried) < 2 && (keep || e.Declined == "") {
		return e
	}
	msg := e.Message
	if len(c.tried) > 1 {
		msg = "tried " + strings.Join(c.tried, ", ")
		if e.Message != "" {
			msg = e.Message + "; " + msg
		}
	}
	out := &core.VendorError{Kind: e.Kind, HTTPStatus: e.HTTPStatus, RetryAfter: e.RetryAfter, Message: msg}
	if keep {
		out.Declined = e.Declined
	}
	return out
}

// stopped is the call's error when ctx ended before a try: the call's error
// when an attempt was reported, else a timeout or a cancellation of its own.
// The try ctx ended before was skipped for time, which a retry can change.
func (c *callErr) stopped(ctxErr error) error {
	if len(c.tried) > 0 {
		c.Open()
		return c.err()
	}
	kind := core.ErrCanceled
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		kind = core.ErrTimeout
	}
	return &core.VendorError{Kind: kind, Message: "bobr: the call ended before an attempt could start"}
}
