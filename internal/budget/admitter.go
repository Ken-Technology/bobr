// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// admitter records each attempt's money in flight on the enforced budgets it adds to, until its ledger
// row is counted. On every hard bucket the attempt adds to, it also holds the attempt's expected cost,
// drawn from this process's lease on the bucket, all or nothing: an attempt no lease can cover is
// refused with kind budget, and the route engine moves on to the next vendor.
type admitter struct {
	s      *Service
	leases *leaseTable
	wait   time.Duration // grantWait; a test lowers it before the first attempt
	renew  time.Duration // renewWait; a test raises it before the first renewal
}

func newAdmitter(s *Service) *admitter {
	return &admitter{s: s, leases: newLeaseTable(), wait: grantWait, renew: renewWait}
}

// hardPart is one hard bucket an attempt holds on.
type hardPart struct {
	name string
	spec core.BudgetSpec
	key  bucketKey
	hold float64   // never negative
	end  time.Time // the window's end; zero for total
	l    *lease
}

// Admit records the attempt's expected cost on every bucket of every enforced budget it adds to, holds
// it on every hard bucket, and answers a Settle that replaces it with the priced cost. A budget the
// resolver switched the call for (in.Resolved.BudgetSwitch) counts the attempt and takes no hold. A
// budget that exempts the call's model now (ExemptAt) is left out: the attempt adds nothing to it. A
// hard budget the call's values name no bucket of refuses the attempt. A panic is logged and answers as
// unreadable state would: refused when a hard budget the attempt adds to fails closed, else the zero
// Admission. Budget code never fails a call by itself.
//
// An admitted attempt carries the budget router's mark for the call (rerouted, over, switched or
// exempt), so a stream, whose headers are written before the router reports the attempt, sends it too.
func (a *admitter) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	adm := a.admit(ctx, in)
	if m := routeMark(ctx); adm.Refused == nil && adm.Budget == nil && m != nil {
		c := *m
		adm.Budget = &c
	}
	return adm
}

// admit is Admit without the router's mark.
func (a *admitter) admit(ctx context.Context, in core.AdmitInput) (adm core.Admission) {
	s := a.s
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("budget: admit panicked; budget state counts as unavailable for this attempt", "call_id", in.CallID, "panic", fmt.Sprint(p))
			adm = a.afterPanic(in)
		}
	}()
	if s.store == nil || s.reg == nil || in.Resolved == nil {
		return core.Admission{}
	}
	snap, err := s.reg.Snapshot(in.Project)
	if err != nil || !hasEnforced(snap) {
		return core.Admission{}
	}
	now := s.clock.Now()
	r := in.Resolved
	scope := core.CallScope{Project: in.Project, Group: r.Group, Operation: r.Operation, Variant: r.Variant, Model: r.ModelName, Tenant: in.Tenant, Caller: in.Caller}
	payer, _ := core.PayerOf(in.Target.Route)
	hashes := s.hashesOf(snap)
	var parts []flightPart
	var hard, unbucketed []hardPart
	for name, spec := range snap.Budgets {
		if spec.ExemptAt(r.ModelName, now) || !enforced(spec) || !spec.MatchesCall(scope, in.Target.Vendor, payer) {
			continue
		}
		start, end := spec.WindowAt(now)
		bucket, ok := spec.BucketOf(scope, in.Target.Vendor)
		if !ok {
			if spec.Hard && !switchedFor(r, name) {
				unbucketed = append(unbucketed, hardPart{name: name, spec: spec, key: bucketKey{budget: name, hash: hashes[name], window: start}, end: end})
			} else {
				s.fire(unbucketedAlert(in.Project, name, hashes[name], spec, start), end)
			}
			continue
		}
		k := bucketKey{budget: name, hash: hashes[name], bucket: bucket, window: start}
		hold := s.est.Hold(in, spec.Metric)
		if !(hold >= 0) || math.IsInf(hold, 0) { // NaN, infinite or negative: no money in flight, no store write
			hold = 0
		}
		parts = append(parts, flightPart{key: k, metric: spec.Metric, amount: hold})
		switch {
		case spec.Hard && !switchedFor(r, name):
			hard = append(hard, hardPart{name: name, spec: spec, key: k, hold: hold, end: end})
		case a.pastCap(in.Project, k, now):
			// A soft budget past its bucket cap counts nothing new: it alerts once and lets the attempt go.
			s.fire(unbucketedAlert(in.Project, name, hashes[name], spec, start), end)
		}
	}
	if len(unbucketed) > 0 {
		// As past the bucket cap: a caller could otherwise dodge a per-tenant cap with a tenant too long
		// for a bucket. No window reset makes the value fit, so the refusal names no time to retry.
		p := slices.MinFunc(unbucketed, func(x, y hardPart) int { return strings.Compare(x.name, y.name) })
		return a.refuse(in.Project, p, now, "budget "+p.name+" cannot name a bucket for this call", 0, core.BudgetAlertUnbucketed, true)
	}
	if len(parts) == 0 {
		return core.Admission{}
	}
	f := &flight{until: now.Add(holdFor(in.HoldFor)), parts: parts}
	if len(hard) == 0 {
		s.exp.add(in.Project, flightKey{callID: in.CallID, vendor: in.Target.Vendor}, f)
		return core.Admission{Settle: a.settle(in, f, nil, now)}
	}
	return a.admitHard(ctx, in, f, hard, now)
}

// admitHard is Admit for an attempt that adds to hard buckets: it draws every hold from its lease, all
// or nothing. When a lease cannot cover its hold, it grants the short leases, once per call and within
// grantWait in all, and draws again; while other calls draw what a grant got before this one draws, and
// the bucket did not cut the grant short, it grants that lease again within the same wait. A part is
// spent only when its lease holds a live grant the bucket cut short. A grant that fails or runs out of
// time, or a lease the attempt may not wait on that was never granted, expired, failed its last grant,
// is being granted or was drawn down by other calls, is unreadable state: the part is let through
// without a draw when its budget fails open, and refuses the attempt otherwise.
func (a *admitter) admitHard(ctx context.Context, in core.AdmitInput, f *flight, hard []hardPart, now time.Time) core.Admission {
	slices.SortFunc(hard, func(x, y hardPart) int {
		return cmp.Or(strings.Compare(x.name, y.name), strings.Compare(x.key.bucket, y.key.bucket))
	})
	for _, p := range hard {
		if a.pastCap(in.Project, p.key, now) {
			return a.refuse(in.Project, p, now, "budget "+p.name+" has too many buckets in this window", retryOf(p, now), core.BudgetAlertUnbucketed, false)
		}
	}
	fk := flightKey{callID: in.CallID, vendor: in.Target.Vendor}
	drew, failed, short, wait := a.firstDraw(in, fk, f, hard, now)
	if failed < 0 {
		return core.Admission{Settle: a.settle(in, f, drew, now)}
	}

	errs := make([]error, len(hard))
	if wait {
		wctx, cancel := context.WithTimeout(ctx, a.wait)
		defer cancel()
		for {
			a.grantAll(wctx, in.Project, hard, short, errs)
			for _, i := range short {
				if unreadable(errs[i]) {
					a.grantFailed(in.Project, hard[i].name, errs[i], now)
				}
			}
			var again bool
			if drew, failed, again = a.draw(wctx, in.Project, fk, f, hard, errs, true, now); !again {
				break
			}
			short = []int{failed}
		}
	} else {
		drew, failed, _ = a.draw(ctx, in.Project, fk, f, hard, errs, false, now)
	}
	if failed < 0 {
		return core.Admission{Settle: a.settle(in, f, drew, now)}
	}
	p := hard[failed]
	switch err := errs[failed]; {
	case errors.Is(err, core.ErrConflict):
		return a.refuse(in.Project, p, now, "budget "+p.name+" has too many buckets in this window", retryOf(p, now), core.BudgetAlertUnbucketed, false)
	case err != nil:
		return a.refuse(in.Project, p, now, errUnreadable.Error(), unavailableRetry, core.BudgetAlertBlocked, true)
	}
	msg := "budget " + p.name + " is spent"
	if p.key.bucket != "" {
		msg += " for bucket " + p.key.bucket
	}
	return a.refuse(in.Project, p, now, msg, retryOf(p, now), core.BudgetAlertBlocked, false)
}

// firstDraw finds or makes each part's lease and draws every hold, as draw does. When a lease cannot
// cover its hold, it answers the parts whose leases are short, and whether this attempt may wait on
// their grants: once per call id, which it then records.
func (a *admitter) firstDraw(in core.AdmitInput, fk flightKey, f *flight, hard []hardPart, now time.Time) (drew []*lease, failed int, short []int, wait bool) {
	lt := a.leases
	lt.mu.Lock()
	defer lt.mu.Unlock()
	for i := range hard {
		hard[i].l = lt.get(in.Project, hard[i].key, hard[i].spec)
	}
	if drew, failed = lt.take(hard, nil, now); failed < 0 {
		a.s.exp.add(in.Project, fk, f)
		return drew, failed, nil, false
	}
	for i, p := range hard {
		if !p.l.covers(p.hold, now) {
			short = append(short, i)
		}
	}
	if in.CallID == "" {
		return nil, failed, short, true
	}
	if _, waited := lt.waited[in.CallID]; waited {
		return nil, failed, short, false
	}
	lt.waited[in.CallID] = now
	return nil, failed, short, true
}

// draw draws every hold, as take does, and registers the attempt's flight when it may go, in one step
// under mu: a grant then finds every try either in the money in flight or drawn after it looked. errs
// holds each part's grant error. With wait set (the attempt waits on grants, within ctx), a part that
// cannot draw, has no error and whose lease another grant may still cover (drained) answers again: the
// attempt grants that part once more before anything decides it. Otherwise draw sets why the part's
// lease is short (see why). A part whose state is unreadable is let through without a draw when its
// budget fails open. Without wait (the call already waited), an unreadable lease no grant runs on is
// granted in the background, so the next call finds it ready.
func (a *admitter) draw(ctx context.Context, project string, fk flightKey, f *flight, hard []hardPart, errs []error, wait bool, now time.Time) (drew []*lease, failed int, again bool) {
	lt := a.leases
	lt.mu.Lock()
	defer lt.mu.Unlock()
	optional := make([]bool, len(hard))
	for i, err := range errs {
		optional[i] = unreadable(err) && failOpen(hard[i].spec)
	}
	for {
		if drew, failed = lt.take(hard, optional, now); failed < 0 {
			a.s.exp.add(project, fk, f)
			return drew, -1, false
		}
		p := hard[failed]
		if errs[failed] == nil {
			if wait && ctx.Err() == nil && p.l.drained(now) {
				return nil, failed, true
			}
			errs[failed] = p.l.why(now)
			if !wait && errors.Is(errs[failed], errUnreadable) && p.l.granting == nil {
				go a.warm(ctx, project, p)
			}
		}
		if !unreadable(errs[failed]) || !failOpen(p.spec) {
			return nil, failed, false
		}
		optional[failed] = true // each round lets one more part go, so this ends
	}
}

// warm grants p's lease off the call path, within grantWait, for the attempts that come after one that
// could not wait on it.
func (a *admitter) warm(ctx context.Context, project string, p hardPart) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.wait)
	defer cancel()
	if err := a.grant(ctx, project, p.key, p.l, p.hold); unreadable(err) {
		a.grantFailed(project, p.name, err, a.s.clock.Now())
	}
}

// unreadable reports whether err makes a bucket's state unreadable: any error but the bucket cap's.
func unreadable(err error) bool { return err != nil && !errors.Is(err, core.ErrConflict) }

// take draws every part's hold from its lease, all or nothing, and answers the leases drawn from with
// failed -1. When a part that is not optional cannot draw, it gives back what it took and answers that
// part's index. An optional part draws when its lease covers it, and lets the attempt go when not. The
// caller holds mu.
func (t *leaseTable) take(parts []hardPart, optional []bool, now time.Time) (drew []*lease, failed int) {
	var took []int
	for i, p := range parts {
		if p.l.covers(p.hold, now) {
			p.l.unused -= p.hold
			p.l.drawn += p.hold
			took = append(took, i)
			continue
		}
		if i < len(optional) && optional[i] {
			continue
		}
		for _, j := range took {
			parts[j].l.unused += parts[j].hold
			parts[j].l.drawn -= parts[j].hold
		}
		return nil, i
	}
	drew = make([]*lease, len(took))
	for n, j := range took {
		l := parts[j].l
		l.inFlight++
		l.used = now
		drew[n] = l
	}
	return drew, -1
}

// release ends the tries a settled attempt drew from each lease.
func (t *leaseTable) release(drew []*lease) {
	if len(drew) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range drew {
		l.inFlight = max(0, l.inFlight-1)
	}
}

// grantAll grants the short parts' leases one by one in key order, within ctx's deadline (the attempt's
// grantWait), and sets each one's error in errs: the grant's, or context.DeadlineExceeded for a part the
// time ran out on. The grants run on a goroutine of their own, so the attempt waits no longer than its
// deadline even on a store that does not stop there; a grant that ends later still sets its lease.
func (a *admitter) grantAll(ctx context.Context, project string, hard []hardPart, short []int, errs []error) {
	type result struct {
		i   int
		err error
	}
	results := make(chan result, len(short))
	go func() {
		for _, i := range short {
			p := hard[i]
			results <- result{i, a.grant(ctx, project, p.key, p.l, p.hold)}
		}
	}()
	for _, i := range short {
		errs[i] = context.DeadlineExceeded
	}
	for range short {
		select {
		case r := <-results:
			errs[r.i] = r.err
		case <-ctx.Done():
			return
		}
	}
}

// refuse is the Admission of an attempt refused by the budget of p: kind budget with msg and retry, the
// blocked mark, and one alert of kind for its bucket and window (an unbucketed alert names no bucket,
// so it fires once per budget and window). The mark's numbers count what this process sees spent and
// in flight, and the other processes' leases at the last grant; unavailable leaves them 0, as the state
// could not be read or the call names no bucket.
func (a *admitter) refuse(project string, p hardPart, now time.Time, msg string, retry time.Duration, kind core.BudgetAlertKind, unavailable bool) core.Admission {
	s := a.s
	mark := &core.BudgetMark{Action: core.BudgetBlocked, Budget: p.name, Bucket: p.key.bucket}
	limit := p.spec.LimitFor(p.key.bucket)
	spent := 0.0
	if !unavailable {
		if v, err := s.viewOf(project, p.name, p.spec.Defaults(), p.key.hash, p.key.bucket, now); err == nil {
			spent = v.Spent()
			if p.l != nil {
				spent = max(spent, a.leases.granted(p.l)+v.InFlight)
			}
			if limit > 0 {
				mark.Used = spent / limit
			}
			mark.Remaining = max(0, limit-spent)
		}
	}
	if !p.end.IsZero() {
		end := p.end
		mark.ResetsAt = &end
	}
	alert := core.BudgetAlert{Project: project, Budget: p.name, DefHash: p.key.hash, Bucket: p.key.bucket, WindowStart: p.key.window,
		Kind: kind, Spent: spent, Limit: limit, Metric: p.spec.Metric, Mode: p.spec.Mode}
	if kind == core.BudgetAlertUnbucketed {
		alert = unbucketedAlert(project, p.name, p.key.hash, p.spec, p.key.window)
	}
	s.fire(alert, p.end)
	return core.Admission{Refused: &core.VendorError{Kind: core.ErrBudget, RetryAfter: retry, Message: msg}, Budget: mark}
}

// retryOf is how long a refused attempt of p waits: until its window resets, 0 for total.
func retryOf(p hardPart, now time.Time) time.Duration {
	if p.end.IsZero() {
		return 0
	}
	return max(0, p.end.Sub(now))
}

// settle is the Settle of an admitted attempt: it prices the attempt's money in flight, feeds the
// estimator, and ends the tries it drew from each lease. The hold stays in the money in flight until
// the attempt's row is counted, so the next grant's Pending still holds it.
func (a *admitter) settle(in core.AdmitInput, f *flight, drew []*lease, now time.Time) func(costUSD float64) {
	s, r := a.s, in.Resolved
	return func(costUSD float64) {
		defer func() {
			if p := recover(); p != nil {
				s.log.Error("budget: settle panicked", "call_id", in.CallID, "panic", fmt.Sprint(p))
			}
		}()
		defer a.leases.release(drew)
		s.exp.settle(f, costUSD)
		s.est.Observe(core.TryCost{Project: in.Project, Operation: r.Operation, Model: r.ModelName, Vendor: in.Target.Vendor,
			CostUSD: costUSD, Tokens: -1, StartedAt: now})
	}
}

// afterPanic is admit's answer after it panicked: the budget state counts as unavailable, so the
// attempt is refused when a hard budget it adds to fails closed, and goes ahead otherwise. A second
// panic answers the zero Admission.
func (a *admitter) afterPanic(in core.AdmitInput) (adm core.Admission) {
	s := a.s
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("budget: admit panicked twice; the attempt goes ahead", "call_id", in.CallID, "panic", fmt.Sprint(p))
			adm = core.Admission{}
		}
	}()
	if s.reg == nil || in.Resolved == nil {
		return core.Admission{}
	}
	snap, err := s.reg.Snapshot(in.Project)
	if err != nil {
		return core.Admission{}
	}
	now := s.clock.Now()
	r := in.Resolved
	scope := core.CallScope{Project: in.Project, Group: r.Group, Operation: r.Operation, Variant: r.Variant, Model: r.ModelName, Tenant: in.Tenant, Caller: in.Caller}
	payer, _ := core.PayerOf(in.Target.Route)
	for _, name := range slices.Sorted(maps.Keys(snap.Budgets)) {
		spec := snap.Budgets[name]
		if !enforced(spec) || !spec.Hard || failOpen(spec) || switchedFor(r, name) || spec.ExemptAt(r.ModelName, now) ||
			!spec.MatchesCall(scope, in.Target.Vendor, payer) {
			continue
		}
		bucket, ok := spec.BucketOf(scope, in.Target.Vendor)
		if !ok {
			continue
		}
		start, end := spec.WindowAt(now)
		p := hardPart{name: name, spec: spec, key: bucketKey{budget: name, hash: spec.CountHash(), bucket: bucket, window: start}, end: end}
		return a.refuse(in.Project, p, now, errUnreadable.Error(), unavailableRetry, core.BudgetAlertBlocked, true)
	}
	return core.Admission{}
}

// unbucketedAlert is the alert of an attempt a budget counts in no bucket.
func unbucketedAlert(project, name, hash string, spec core.BudgetSpec, start time.Time) core.BudgetAlert {
	return core.BudgetAlert{Project: project, Budget: name, DefHash: hash, WindowStart: start,
		Kind: core.BudgetAlertUnbucketed, Limit: spec.Limit, Metric: spec.Metric, Mode: spec.Mode}
}

// switchedFor reports whether the resolver moved the call to a cheaper model because the budget was
// spent: the budget then counts the call and never acts on it.
func switchedFor(r *core.Resolved, name string) bool {
	return r.BudgetSwitch != nil && slices.Contains(r.BudgetSwitch.Budgets, name)
}

// failOpen reports whether a budget lets calls through when its state cannot be read: fail open, or
// fail unset on a soft budget.
func failOpen(spec core.BudgetSpec) bool {
	return spec.Fail == core.BudgetFailOpen || (spec.Fail == core.BudgetFailDefault && !spec.Hard)
}

// Admitter is the service's admitter, for the admitter chain in wire.go.
func (s *Service) Admitter() core.Admitter { return s.adm }

// enforced reports whether a budget acts on calls: mode enforce, or unset.
func enforced(spec core.BudgetSpec) bool { return spec.Mode != core.BudgetObserve }

// hasEnforced reports whether the snapshot holds a budget that acts on calls.
func hasEnforced(snap *core.Snapshot) bool {
	if snap == nil {
		return false
	}
	for _, spec := range snap.Budgets {
		if enforced(spec) {
			return true
		}
	}
	return false
}
