// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

const (
	defaultInitial = 4 // where a member starts when its pool sets no initial and nothing was saved
	maxPasses      = 8 // runs of one call at most: the last goes as configured
)

// member is one (vendor credential, vendor model) of this process's pools. Every pool entry that goes out
// with the same credential to the same vendor model is this one member, whatever model or project it is in.
type member struct {
	key         string  // credential + "\x00" + vendor model
	credential  string  // Fingerprint of the vendor's base URL and key
	vendorModel string  // the vendor's id of the model
	initial     float64 // where the learner starts with no seed: PoolSpec.Initial, else 4
	min         float64 // PoolSpec.Min; 0 means 1
	ceiling     float64 // limits.concurrency of the entry that made the member; 0 means 256

	// Guarded by Pool.mu.
	learner         *Learner
	inFlight        int
	coolUntil       time.Time // a vendor 429 asked to wait until then: the gate holds the member's circuit open
	halfOpen        bool      // after a cool-down the gate lets one try through until one succeeds
	lastUsed        time.Time // the last try or wait, or when the member was made
	project, vendor string    // of the last try: a saved row names them
	saved           bool      // a round saved this member: a later round that finds no row of it saw a reset
}

// entry is how the send watcher finds the member of a target: its vendor, its vendor model, and the
// tenant key id it runs on ("" for the operator's key).
type entry struct{ vendor, vendorModel, keyID string }

// router is the pool's core.Router wrapper. See Pool.Wrap.
type router struct {
	p     *Pool
	inner core.Router
}

var _ core.Router = (*router)(nil)

// Do hands the call to the inner router: unchanged when its route has no pool tier, else on a copy of the
// route where each pool tier holds its members with room, weighted by their free share, with the learned
// limits. A panic or error while building the copy hands the call on unchanged.
//
// When a run on the copy fails before anything was committed, with a pool member it never sent to and a
// failure the engine would move past (a vendor 429 while learning, say), the call runs again on a fresh
// copy, waiting for a free slot in what is left of its queue_ms, and its last run goes as configured: a
// pool never makes a call fail that its route as configured would have served. A call waits queue_ms at
// most over all its runs, and runs maxPasses times at most.
func (r *router) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	if !hasPool(res.Model.Route) {
		return r.inner.Do(ctx, snap, res, h, send, onAttempt)
	}
	var queue time.Duration // what the call may still wait for a free slot, over all its runs
	if first := res.Model.Route[0].Pool; first != nil {
		queue = time.Duration(first.QueueMS) * time.Millisecond
	}
	var members map[entry]*member
	for pass := 1; ; pass++ {
		run, tr := res, &tracker{sent: map[*member]bool{}}
		if pass < maxPasses {
			var err error
			start := time.Now()
			run, members, err = r.p.plan(ctx, snap, res, start.Add(queue), tr)
			queue -= time.Since(start)
			if err != nil {
				r.p.locked(func() { r.p.unreserveLocked(tr) })
				r.p.warn(res.ModelName, err)
				return r.inner.Do(ctx, snap, res, h, send, onAttempt)
			}
		}
		err := r.inner.Do(ctx, snap, run, h, r.p.watch(members, send, tr), r.p.observe(members, tr, onAttempt))
		r.p.locked(func() { r.p.unreserveLocked(tr) })
		if err == nil || run == res || ctx.Err() != nil || !r.p.rescue(tr, members) {
			return err
		}
		r.p.log.Debug("pool: the call runs again", "model", res.ModelName, "pass", pass+1)
	}
}

// hasPool reports whether a tier of route is a pool.
func hasPool(route []core.Tier) bool {
	for _, t := range route {
		if t.Pool != nil {
			return true
		}
	}
	return false
}

// targetModel is the vendor's id of the model rv serves: its vendor model, or the model's own name when it
// sets none, as the route engine's target has it.
func targetModel(model string, rv core.RouteVendor) string {
	if rv.VendorModel != "" {
		return rv.VendorModel
	}
	return model
}

// plan builds the route copy one run of a call goes with, and the members its targets map to. Each pool
// tier keeps its members with room (spill); a tier whose members are all full is put back as configured.
// When the first tier is a pool, the call first waits its turn for a free slot (take). It answers res
// itself when every pool tier went back as configured. It writes nothing into res: the route's slices are
// shared with the registry snapshot.
func (p *Pool) plan(ctx context.Context, snap *core.Snapshot, res *core.Resolved, until time.Time, tr *tracker) (run *core.Resolved, byEntry map[entry]*member, err error) {
	defer func() {
		if v := recover(); v != nil {
			run, byEntry, err = nil, nil, fmt.Errorf("pool: panic while building the route: %v", v)
		}
	}()
	if p.buildHook != nil {
		p.buildHook()
	}
	rt := res.Model.Route

	// The credentials first, outside p.mu: the key cache opens keys under its own lock.
	creds := make([][]string, len(rt))
	for i, tier := range rt {
		if tier.Pool == nil {
			continue
		}
		creds[i] = make([]string, len(tier.Vendors))
		for j, rv := range tier.Vendors {
			creds[i][j] = p.keys.credential(snap, rv)
		}
	}

	tiers := make([][]*member, len(rt)) // each pool tier's members, by entry; nil for a tier that is not a pool
	byEntry = map[entry]*member{}
	p.locked(func() {
		now := p.now()
		for i, tier := range rt {
			if tier.Pool == nil {
				continue
			}
			tiers[i] = make([]*member, len(tier.Vendors))
			for j, rv := range tier.Vendors {
				vm := targetModel(res.ModelName, rv)
				m := p.memberLocked(creds[i][j], vm, *tier.Pool, rv, snap.Project, now)
				tiers[i][j] = m
				byEntry[entry{rv.Vendor, vm, rv.Credential}] = m
			}
		}
	})
	out, full := p.take(ctx, snap.Project+"\x00"+res.ModelName, until, rt, tiers, tr)
	narrowed := false
	for i := range out {
		switch {
		case full[i]:
			out[i] = rt[i] // as configured: the call goes on as it would without the pool
		case rt[i].Pool != nil:
			narrowed = true
		}
	}
	if !narrowed {
		return res, byEntry, nil
	}
	cp := *res
	cp.Model.Route = out
	return &cp, byEntry, nil
}

// memberLocked returns the member of credential and vendor model vm, made from the pool entry rv when it
// is new: its ceiling is rv's limits.concurrency, its min the pool's, and it starts at the seed of its
// key, else the pool's initial, else 4. p.mu is held.
func (p *Pool) memberLocked(credential, vm string, spec core.PoolSpec, rv core.RouteVendor, project string, now time.Time) *member {
	key := credential + "\x00" + vm
	if m := p.members[key]; m != nil {
		return m
	}
	initial := float64(spec.Initial)
	if initial <= 0 {
		initial = defaultInitial
	}
	start := initial
	if s, ok := p.seed[key]; ok {
		start = s
	}
	m := &member{key: key, credential: credential, vendorModel: vm, initial: initial, min: float64(spec.Min),
		ceiling: float64(rv.Limits.Concurrency), lastUsed: now, project: project, vendor: rv.Vendor}
	m.learner = NewLearner(start, m.min, m.ceiling, p.o.Clock)
	p.members[key] = m
	return m
}

// limitOf is m's learned limit L for the entry rv, never above rv's own limits.concurrency, and the whole
// number of tries it may have in flight: max(1, floor(L)), or 1 while the gate holds its circuit half open.
// p.mu is held.
func limitOf(m *member, rv core.RouteVendor) (l float64, slots int) {
	l = m.learner.Limit()
	if c := rv.Limits.Concurrency; c > 0 {
		l = min(l, float64(c))
	}
	if m.halfOpen {
		return l, 1
	}
	return l, max(1, int(math.Floor(l)))
}

// hasRoom reports whether m may take one more try of the entry rv now: its tries in flight are under its
// learned limit, and it is not cooling down after a vendor 429. p.mu is held.
func hasRoom(m *member, rv core.RouteVendor, now time.Time) bool {
	_, slots := limitOf(m, rv)
	return m.inFlight < slots && !now.Before(m.coolUntil)
}

// buildLocked is route with each pool tier's members that have room, each weighted by its free share and
// given its learned limits, and which pool tiers have none left. tiers holds each pool tier's members.
// p.mu is held.
func buildLocked(rt []core.Tier, tiers [][]*member, now time.Time) (out []core.Tier, full []bool) {
	out = make([]core.Tier, len(rt))
	full = make([]bool, len(rt))
	for i, tier := range rt {
		if tier.Pool == nil {
			out[i] = tier
			continue
		}
		vendors := make([]core.RouteVendor, 0, len(tier.Vendors))
		for j, rv := range tier.Vendors {
			m := tiers[i][j]
			if !hasRoom(m, rv, now) {
				continue // spill: the member is full
			}
			l, slots := limitOf(m, rv)
			free := (l - float64(m.inFlight)) / l
			cp := rv
			cp.Weight = max(1, int(math.Round(1000*float64(max(rv.Weight, 1))*free)))
			cp.Limits = learnedLimits(rv.Limits, slots, m.learner.State())
			vendors = append(vendors, cp)
		}
		out[i] = core.Tier{Vendors: vendors, Pool: tier.Pool}
		full[i] = len(vendors) == 0
	}
	return out, full
}

// learnedLimits is the limits the gate enforces on a pool entry configured with cfg: concurrency at the
// learned slots, and the learned rpm and tpm when known and not above a configured one.
func learnedLimits(cfg core.Limits, slots int, st LearnerState) core.Limits {
	out := core.Limits{Concurrency: slots, RPM: cfg.RPM, TPM: cfg.TPM}
	if st.RPM > 0 && (cfg.RPM <= 0 || st.RPM <= cfg.RPM) {
		out.RPM = st.RPM
	}
	if st.TPM > 0 && (cfg.TPM <= 0 || st.TPM <= int64(cfg.TPM)) {
		out.TPM = int(st.TPM)
	}
	return out
}

// waiter is one call in a pool's queue for a free slot.
type waiter struct{ _ byte }

// take builds the route copy of one run of a call. When the first tier is a pool, its free slots go first
// come, first served: a call whose turn has not come (the slots free now, less those reserved, are no more
// than the calls queued before it) joins the pool's queue (key), and waits for a slot to free or a
// cool-down to end, until until and never past ctx. At most 4 times the members' total slots wait per
// pool: past that, and when its wait is over, a call goes on with what the tier has now, its members with
// room, or the tier as configured when none has.
//
// A call that goes on with the pool's first tier reserves one of its slots, in tr, until the run's first
// attempt: calls planned at the same moment, or woken by the same free slot, then see each other, instead
// of all taking one slot the gate then refuses to all but one.
func (p *Pool) take(ctx context.Context, key string, until time.Time, rt []core.Tier, tiers [][]*member, tr *tracker) (out []core.Tier, full []bool) {
	me := &waiter{}
	queued := false
	defer func() {
		if queued {
			p.locked(func() { p.dequeueLocked(key, me) })
		}
	}()
	for {
		var freed chan struct{}
		var wake time.Duration
		p.locked(func() {
			now := p.now()
			wake = time.Until(until)
			if rt[0].Pool != nil {
				q := p.queues[key]
				ahead := len(q)
				if i := slices.Index(q, me); i >= 0 {
					ahead = i
				}
				room, slots, cool := roomLocked(rt[0].Vendors, tiers[0], now)
				room -= p.reserved[key]
				wake = min(wake, cool)
				if room <= ahead && wake > 0 && ctx.Err() == nil && (queued || ahead < 4*slots) {
					if !queued {
						p.queues[key], queued = append(q, me), true
					}
					for _, m := range tiers[0] {
						m.lastUsed = now
					}
					freed = p.freed
					return
				}
			}
			if queued {
				p.dequeueLocked(key, me)
				queued = false
			}
			out, full = buildLocked(rt, tiers, now)
			if rt[0].Pool != nil && !full[0] && tr.key == "" {
				p.reserved[key]++
				tr.key = key
			}
		})
		if freed == nil {
			return out, full
		}
		timer := time.NewTimer(wake)
		select {
		case <-freed:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	}
}

// roomLocked is the free slots of a pool tier's members now (a member cooling down has none), their total
// slots, and how long until the first cool-down ends (a day when none does). p.mu is held.
func roomLocked(vendors []core.RouteVendor, ms []*member, now time.Time) (room, slots int, cool time.Duration) {
	cool = 24 * time.Hour
	for j, m := range ms {
		_, s := limitOf(m, vendors[j])
		slots += s
		if d := m.coolUntil.Sub(now); d > 0 {
			cool = min(cool, d)
			continue
		}
		room += max(0, s-m.inFlight)
	}
	return room, slots, cool
}

// dequeueLocked takes me out of the pool's queue (key), and wakes the calls behind it. p.mu is held.
func (p *Pool) dequeueLocked(key string, me *waiter) {
	q := slices.DeleteFunc(p.queues[key], func(w *waiter) bool { return w == me })
	if len(q) == 0 {
		delete(p.queues, key)
	} else {
		p.queues[key] = q
	}
	p.wakeLocked()
}

// tracker is what one run of a call did with its pool members: the slot it reserved, the members it sent
// to, whether a stream committed, and the last attempt's failure.
type tracker struct {
	key string // the pool whose slot the run holds until its first attempt; "" for none. Guarded by Pool.mu

	mu        sync.Mutex
	sent      map[*member]bool
	committed bool
	failed    bool
	lastKind  core.ErrorKind
	lastRoute core.RouteVendor
}

// unreserveLocked gives back the slot tr holds, and wakes the waiters when it held one. p.mu is held.
func (p *Pool) unreserveLocked(tr *tracker) {
	if tr.key == "" {
		return
	}
	if p.reserved[tr.key]--; p.reserved[tr.key] <= 0 {
		delete(p.reserved, tr.key)
	}
	tr.key = ""
	p.wakeLocked()
}

// wakeLocked wakes every caller waiting for a free slot. p.mu is held.
func (p *Pool) wakeLocked() {
	close(p.freed)
	p.freed = make(chan struct{})
}

// observe passes each attempt on to onAttempt unchanged, after noting how it ended. The run's first
// attempt, sent or refused, ends its reservation. A pool member the gate refused with its circuit open
// cools down for the refusal's Retry-After, so the next copy waits for a member the gate takes instead of
// failing on this one. It moves no learned limit: bobr's own refusals never do.
func (p *Pool) observe(byEntry map[entry]*member, tr *tracker, onAttempt func(core.Attempt)) func(core.Attempt) {
	return func(att core.Attempt) {
		p.locked(func() {
			p.unreserveLocked(tr)
			if e := att.Err; e != nil && e.Kind == core.ErrCircuitOpen && e.RetryAfter > 0 {
				if m := byEntry[entry{att.Target.Vendor, att.Target.VendorModel, att.Target.Route.Credential}]; m != nil {
					p.coolLocked(m, e.RetryAfter)
				}
			}
		})
		tr.mu.Lock()
		tr.committed = tr.committed || att.Committed
		tr.failed, tr.lastRoute = att.Err != nil, att.Target.Route
		if att.Err != nil {
			tr.lastKind = att.Err.Kind
		}
		tr.mu.Unlock()
		onAttempt(att)
	}
}

// rescue reports whether a failed run of a call runs again: nothing was committed, the last failure is one
// the engine moves past (not a stop, and not bobr's own budget, privacy or expiry), and a pool member got
// no try in the run. A panic answers false.
func (p *Pool) rescue(tr *tracker, members map[entry]*member) (again bool) {
	defer func() {
		if recover() != nil {
			again = false
		}
	}()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.committed || !tr.failed || route.ActionFor(tr.lastRoute, tr.lastKind) == core.ActionStop {
		return false
	}
	switch tr.lastKind {
	case core.ErrBudget, core.ErrPrivacy, core.ErrExpired:
		return false
	}
	for _, m := range members {
		if !tr.sent[m] {
			return true
		}
	}
	return false
}

// watch wraps send to count the tries in flight of each pool member and feed its learner with each try
// it sends. A target that is no pool member's goes to send untouched. The learner is fed here, not from
// onAttempt: only here is the member's count at the try's start known, and a target the gate refused
// never reaches send, so bobr's own refusals never move a limit.
//
// A target is matched by its vendor, vendor model and tenant key id, not by Target.Tier: session pinning,
// inside this wrapper, hands send the tier of its reordered route.
func (p *Pool) watch(byEntry map[entry]*member, send core.Send, tr *tracker) core.Send {
	return func(ctx context.Context, t core.Target) core.Attempt {
		m := byEntry[entry{t.Vendor, t.VendorModel, t.Route.Credential}]
		if m == nil {
			return send(ctx, t)
		}
		tr.mu.Lock()
		tr.sent[m] = true
		tr.mu.Unlock()
		var before, live int
		var l *Learner
		trial := false // the gate's one try after a cool-down
		p.locked(func() {
			p.unreserveLocked(tr) // the reserved slot becomes this try's, with no gap a planner could see
			now := p.now()
			before = m.inFlight
			m.inFlight++
			m.lastUsed = now
			m.project, m.vendor = t.Project, t.Vendor
			l, live = m.learner, p.live
			trial = m.halfOpen && !now.Before(m.coolUntil)
		})
		defer p.release(m) // also when send panics

		wctx, read := core.WatchRateLimit(ctx)
		att := send(wctx, t)
		p.learn(m, l, att, before, read, live, trial)
		return att
	}
}

// release ends one try of m and wakes the callers waiting for a free slot.
func (p *Pool) release(m *member) {
	p.locked(func() {
		m.inFlight--
		p.wakeLocked()
	})
}

// learn feeds one sent attempt and its rate-limit headers to l, and cools m down for a vendor 429's
// Retry-After, as the gate holds the circuit open for it. A trial that succeeded closes the circuit, and
// m takes its full slots again. A panic is logged and dropped: learning never fails a call.
func (p *Pool) learn(m *member, l *Learner, att core.Attempt, before int, read func() (core.VendorRateLimit, bool), live int, trial bool) {
	defer func() {
		if v := recover(); v != nil {
			p.warn(att.Target.Model, fmt.Errorf("pool: panic while learning: %v", v))
		}
	}()
	l.Observe(att, before)
	if rl, ok := read(); ok {
		l.RateLimit(rl, live)
	}
	switch e := att.Err; {
	case e == nil && trial:
		p.locked(func() { m.halfOpen = false })
	case e != nil && e.Kind == core.ErrRateLimit && e.RetryAfter > 0:
		p.locked(func() { p.coolLocked(m, e.RetryAfter) })
	}
}

// coolLocked keeps m out of the copies for d from now, or longer when it already cools longer, and then
// lets one try at a time through until one succeeds, as the gate does with an open circuit. p.mu is held.
func (p *Pool) coolLocked(m *member, d time.Duration) {
	if until := p.now().Add(d); until.After(m.coolUntil) {
		m.coolUntil = until
	}
	m.halfOpen = true
}

// warn logs a pool failure at Warn, at most once a minute, with the model and the error and nothing else.
func (p *Pool) warn(model string, err error) {
	now := p.now()
	logIt := false
	p.locked(func() {
		if p.warnAt.IsZero() || now.Sub(p.warnAt) >= time.Minute {
			p.warnAt, logIt = now, true
		}
	})
	if logIt {
		p.log.Warn("pool: the tier goes on unchanged", "model", model, "error", err.Error())
	}
}
