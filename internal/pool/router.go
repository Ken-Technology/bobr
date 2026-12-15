// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

const (
	defaultInitial = 4 // where a member starts when its pool sets no initial and nothing was saved
	maxPasses      = 4 // runs of one call at most: the last goes as configured
)

// member is one (vendor credential, vendor model) of this process's pools. Every pool entry that goes out
// with the same credential to the same vendor model is this one member, whatever model or project it is in.
type member struct {
	key         string // credential + "\x00" + vendor model
	credential  string // Fingerprint of the vendor's base URL and key
	vendorModel string // the vendor's id of the model

	// Guarded by Pool.mu.
	initial         float64 // where the learner starts again after a reset: the last pool's initial, else 4
	min, ceiling    float64 // the learner's bounds: the lowest min and the highest ceiling of its entries
	lastHi          float64 // the ceiling of the entry last planned with it: a save holds L to it
	learner         *Learner
	inFlight        int
	coolUntil       time.Time // a vendor 429 asked to wait until then: the gate holds the member's circuit open
	halfOpen        bool      // after a cool-down the gate lets one try through until one succeeds
	lastUsed        time.Time // the last try or wait, or when the member was made
	project, vendor string    // of the last try: a saved row names them
	saved           bool      // a round saved this member: a later round that finds no row of it saw a reset
	seeded          bool      // it started at a saved limit: a later round that finds no row of its key saw a reset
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
// failure the engine would move past, the call runs again, so a pool never makes a call fail that its
// route as configured would have served. It runs on a fresh copy, waiting for a free slot in what is left
// of its queue_ms, only when the run's last failure cooled a pool member down (a vendor 429 or the gate's
// open circuit, with a Retry-After): only then does the copy change. After any other failure a fresh copy
// would fail the same way, so the call runs as configured, and that run is its last. A run whose every pool
// member got a try, the last answering a vendor 429 with a Retry-After, also runs again on a fresh copy
// when the cool-down ends before the call's queue_ms and its deadline do: it waits for the cool-down at the
// front of its queue, as it held a slot before the waiting calls, so the pool absorbs the 429. A call waits
// queue_ms at most over all its runs, and runs maxPasses times at most, the last as configured. Its error
// is the last run's, or, when that run sent nothing, the error of the last run that did, as the engine's is.
// A member a copy left out, full or cooling down, that no run sent a try counts as open (route.Opened): it might
// serve the call on a retry, so a field another vendor declined does not make the call answer 400.
//
// A member whose rate limit at entry was full for the call at its start (RouteHints.RateFull) is passed over: each
// copy leaves it out, so the call neither waits in the pool's queue for its slot nor goes to it, and goes on to the
// next member or tier at once. It counts as open, and never makes the call run again: its try would refuse the call.
// It is reported as a try its bucket refused (VendorError.EntryRate, nothing sent) just before the run's first
// attempt at its tier or a later one, so the call's rows name it as they name an entry refused at its try.
func (r *router) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	if !hasPool(res.Model.Route) {
		return r.inner.Do(ctx, snap, res, h, send, onAttempt)
	}
	// The first and last tiers with a vendor: a tier the call's input left empty (max_input_tokens) changes neither.
	var queue time.Duration // what the call may still wait for a free slot, over all its runs
	first := core.FirstTier(res.Model.Route)
	if pool := res.Model.Route[first].Pool; pool != nil {
		queue = time.Duration(pool.QueueMS) * time.Millisecond
	}
	if dl, ok := ctx.Deadline(); ok && h.Reserve > 0 && core.LastTier(res.Model.Route) > first {
		queue = min(queue, time.Until(dl.Add(-h.Reserve))) // waiting past the reserve would eat the last tier's time
	}
	var members map[entry]*member
	var sentErr error // the error of the last run that sent a try to a vendor
	fresh := true     // the next run goes on a fresh copy; false: as configured
	front := false    // the next run waits at the front of its queue: a vendor 429 took the call's slot

	// Over all runs: the members a copy left out, and those a run sent a try.
	left, tried := map[*member]bool{}, map[*member]bool{}
	for pass := 1; ; pass++ {
		run, tr := res, &tracker{sent: map[*member]bool{}, front: front}
		if fresh && pass < maxPasses {
			var err error
			start := time.Now()
			run, members, err = r.p.plan(ctx, snap, res, h.RateFull, start.Add(queue), tr)
			queue -= time.Since(start)
			if err != nil {
				r.p.locked(func() { r.p.unreserveLocked(tr) })
				r.p.warn(res.ModelName, err)
				return r.inner.Do(ctx, snap, res, h, send, onAttempt)
			}
		}
		err := r.inner.Do(ctx, snap, run, h, r.p.watch(members, send, tr, onAttempt), r.p.observe(members, tr, onAttempt))
		r.p.locked(func() { r.p.unreserveLocked(tr) })
		tr.mu.Lock()
		for _, m := range tr.left {
			left[m] = true
		}
		for m := range tr.sent {
			tried[m] = true
		}
		tr.mu.Unlock()
		sent := tr.sentAny()
		if sent {
			sentErr = err
		}
		again := false
		if err != nil && run != res && ctx.Err() == nil {
			left := queue
			if dl, ok := ctx.Deadline(); ok {
				left = min(left, time.Until(dl))
			}
			var first bool
			again, fresh, first = r.p.rescue(tr, members, left)
			front = front || first
		}
		if !again {
			for m := range left {
				if !tried[m] {
					route.Opened(ctx)
					break
				}
			}
			if err != nil && !sent && sentErr != nil {
				return sentErr
			}
			return err
		}
		r.p.log.Debug("pool: the call runs again", "model", res.ModelName, "pass", pass+1, "fresh", fresh)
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
// A member of an entry in rateFull (RouteHints.RateFull) is left out first (passOver), as if the tier never had it.
// When the first tier is a pool, the call first waits its turn for a free slot (take). It answers res
// itself when every pool tier went back as configured and none passed over a member. It writes nothing into res:
// the route's slices are shared with the registry snapshot.
func (p *Pool) plan(ctx context.Context, snap *core.Snapshot, res *core.Resolved, rateFull []core.RouteVendor, until time.Time,
	tr *tracker) (run *core.Resolved, byEntry map[entry]*member, err error) {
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
	tr.early = beforeLast(rt, tiers)
	var passed []passedEntry
	rt, tiers, passed = passOver(rt, tiers, rateFull)
	for _, pe := range passed {
		if !slices.Contains(tr.passed, pe.m) {
			tr.passed = append(tr.passed, pe.m)
		}
		tr.unreported = append(tr.unreported, core.Attempt{
			Target: core.Target{Project: snap.Project, Model: res.ModelName, Vendor: pe.rv.Vendor,
				VendorModel: targetModel(res.ModelName, pe.rv), Route: pe.rv, Tier: pe.tier},
			Err: &core.VendorError{Kind: core.ErrLimited, NotSent: true, EntryRate: true,
				Message: "bobr: passed over by the pool: its rate limit at entry was full for the call at its start"},
		})
	}
	tr.left = append(tr.left, tr.passed...)
	first := core.FirstTier(rt)
	out, full := p.take(ctx, queueKey(tiers[first]), until, rt, first, tiers, tr)
	narrowed := len(tr.passed) > 0
	for i := range out {
		switch {
		case full[i]:
			out[i] = rt[i] // as configured: the call goes on as it would without the pool
		case rt[i].Pool != nil:
			narrowed = true
			kept := map[*member]bool{}
			for _, rv := range out[i].Vendors {
				kept[byEntry[entry{rv.Vendor, targetModel(res.ModelName, rv), rv.Credential}]] = true
			}
			for _, m := range tiers[i] {
				if !kept[m] {
					tr.left = append(tr.left, m) // spilled: full, or cooling down
				}
			}
		}
	}
	if !narrowed {
		return res, byEntry, nil
	}
	cp := *res
	cp.Model.Route = out
	return &cp, byEntry, nil
}

// passedEntry is a pool entry passOver left out, its tier and its member.
type passedEntry struct {
	rv   core.RouteVendor
	tier int
	m    *member
}

// passOver is route and tiers, each pool tier's members, without the entries of rateFull (RouteHints.RateFull), and
// the entries it left out: a pool tier left with none is kept, empty, as core.FirstTier and the route engine pass it
// over. route and tiers come back as they are when no pool tier has such an entry; else as copies.
func passOver(route []core.Tier, tiers [][]*member, rateFull []core.RouteVendor) ([]core.Tier, [][]*member, []passedEntry) {
	isFull := func(rv core.RouteVendor) bool {
		return slices.ContainsFunc(rateFull, func(f core.RouteVendor) bool {
			return f.Vendor == rv.Vendor && f.VendorModel == rv.VendorModel && f.Credential == rv.Credential && f.LaneOf() == rv.LaneOf()
		})
	}
	if !slices.ContainsFunc(route, func(t core.Tier) bool { return t.Pool != nil && slices.ContainsFunc(t.Vendors, isFull) }) {
		return route, tiers, nil
	}
	outRoute, outTiers := slices.Clone(route), slices.Clone(tiers)
	var passed []passedEntry
	for i, tier := range route {
		if tier.Pool == nil || !slices.ContainsFunc(tier.Vendors, isFull) {
			continue
		}
		vendors, ms := make([]core.RouteVendor, 0, len(tier.Vendors)), make([]*member, 0, len(tier.Vendors))
		for j, rv := range tier.Vendors {
			if isFull(rv) {
				passed = append(passed, passedEntry{rv: rv, tier: i, m: tiers[i][j]})
				continue
			}
			vendors, ms = append(vendors, rv), append(ms, tiers[i][j])
		}
		outRoute[i] = core.Tier{Vendors: vendors, Pool: tier.Pool}
		outTiers[i] = ms
	}
	return outRoute, outTiers, passed
}

// beforeLast is the members of route's pool tiers before its last tier with a vendor (core.LastTier), the tiers
// a reserve_ms cuts, less any member of a pool that is the last tier: once the reserve's cut has passed, no run of
// the call can send to them. tiers holds each pool tier's members.
func beforeLast(route []core.Tier, tiers [][]*member) []*member {
	last := core.LastTier(route)
	var out []*member
	for i := range last {
		for _, m := range tiers[i] {
			if !slices.Contains(tiers[last], m) && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}

// memberLocked returns the member of credential and vendor model vm, made from the pool entry rv when it
// is new: it starts at the seed of its key, else the pool's initial, else 4. Its learner's bounds widen to
// take in every entry that uses it (the lowest min and the highest ceiling); limitOf holds each entry to
// its own. So a raised limits.concurrency or a lowered min takes effect on the next call. p.mu is held.
func (p *Pool) memberLocked(credential, vm string, spec core.PoolSpec, rv core.RouteVendor, project string, now time.Time) *member {
	key := credential + "\x00" + vm
	initial := float64(spec.Initial)
	if initial <= 0 {
		initial = defaultInitial
	}
	lo, hi := boundsOf(spec, rv)
	if m := p.members[key]; m != nil {
		m.initial, m.lastHi = initial, hi
		if lo < m.min || hi > m.ceiling {
			m.min, m.ceiling = min(m.min, lo), max(m.ceiling, hi)
			m.learner.Widen(m.min, m.ceiling)
		}
		return m
	}
	start := initial
	s, seeded := p.seed[key]
	if seeded {
		start = s
	}
	m := &member{key: key, credential: credential, vendorModel: vm, initial: initial, min: lo, ceiling: hi, lastHi: hi,
		lastUsed: now, project: project, vendor: rv.Vendor, seeded: seeded}
	m.learner = NewLearner(start, m.min, m.ceiling, p.o.Clock)
	p.members[key] = m
	return m
}

// boundsOf is the min and the ceiling of the pool entry rv: the pool's min, else 1, and rv's
// limits.concurrency, else 256, the min never above the ceiling (as NewLearner has them).
func boundsOf(spec core.PoolSpec, rv core.RouteVendor) (lo, hi float64) {
	hi = float64(rv.Limits.Concurrency)
	if hi <= 0 {
		hi = defaultCeiling
	}
	return min(max(float64(spec.Min), 1), hi), hi
}

// limitOf is m's learned limit L for the pool entry rv, held to rv's own bounds (boundsOf), and the whole
// number of tries it may have in flight: max(1, floor(L)), or 1 while the gate holds its circuit half open.
// p.mu is held.
func limitOf(m *member, spec core.PoolSpec, rv core.RouteVendor) (l float64, slots int) {
	lo, hi := boundsOf(spec, rv)
	l = min(max(m.learner.Limit(), lo), hi)
	if m.halfOpen {
		return l, 1
	}
	return l, max(1, int(math.Floor(l)))
}

// hasRoom reports whether m may take one more try of the pool entry rv now: its tries in flight are under
// its learned limit, and it is not cooling down after a vendor 429. p.mu is held.
func hasRoom(m *member, spec core.PoolSpec, rv core.RouteVendor, now time.Time) bool {
	_, slots := limitOf(m, spec, rv)
	return m.inFlight < slots && !now.Before(m.coolUntil)
}

// weightScale is what a pool tier's weights are multiplied by before their free share: 1000, or less when
// the tier's largest weight times 1000 would pass the route engine's cap, so the weights keep their ratio.
func weightScale(vendors []core.RouteVendor) float64 {
	scale := 1000.0
	for _, rv := range vendors {
		if w := float64(engineWeight(rv)); w*scale > route.MaxWeight {
			scale = route.MaxWeight / w
		}
	}
	return scale
}

// engineWeight is rv's weight as the route engine draws it: below 1 counts as 1, above MaxWeight as MaxWeight.
func engineWeight(rv core.RouteVendor) int { return min(max(rv.Weight, 1), route.MaxWeight) }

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
		scale := weightScale(tier.Vendors)
		vendors := make([]core.RouteVendor, 0, len(tier.Vendors))
		for j, rv := range tier.Vendors {
			m := tiers[i][j]
			if !hasRoom(m, *tier.Pool, rv, now) {
				continue // spill: the member is full
			}
			l, slots := limitOf(m, *tier.Pool, rv)
			free := (l - float64(m.inFlight)) / l
			cp := rv
			cp.Weight = max(1, int(math.Round(scale*float64(engineWeight(rv))*free)))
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

// queue is the calls waiting for a free slot of one set of members, first come, first served.
type queue struct {
	waiters []*waiter
	members []*member     // the members whose slots its calls wait for
	freed   chan struct{} // closed and replaced when a slot of its members may have freed
}

// wake wakes every call of q.
func (q *queue) wake() {
	close(q.freed)
	q.freed = make(chan struct{})
}

// queueKey names the queue of the calls whose first tier is the pool of the members ms: their keys, sorted,
// without repeats. Calls on the same members wait in one queue and share its reservations, whatever their
// model, project or tenant; calls on other members, a tenant's own key say, never wait behind them. ""
// when ms is empty: the first tier is no pool, and nobody waits.
func queueKey(ms []*member) string {
	keys := make([]string, 0, len(ms))
	for _, m := range ms {
		keys = append(keys, m.key)
	}
	slices.Sort(keys)
	return strings.Join(slices.Compact(keys), "\x01")
}

// take builds the route copy of one run of a call. When the first tier with a vendor, rt[first], is a pool (a tier
// the call's input left empty is passed over), its free slots go first
// come, first served: a call whose turn has not come (the slots free now, less those reserved, are no more
// than the calls queued before it) joins the queue of its members (key), at its back, or at its front for a
// run that tr marks front, and waits for a slot to free or a cool-down to end, until until and never past
// ctx. At most 4 times the members' total slots wait per queue, unless every member cools down: past that,
// and when its wait is over, a call goes on with what the tier has now, its members with room, or the tier
// as configured when none has. While every member cools down, a call whose wait (until) or deadline ends
// before the first cool-down does goes on at once: waiting would end at the same open circuit.
//
// A call that goes on with the pool's first tier reserves one of its slots, in tr, until the run's first
// attempt: calls planned at the same moment, or woken by the same free slot, then see each other, instead
// of all taking one slot the gate then refuses to all but one.
func (p *Pool) take(ctx context.Context, key string, until time.Time, rt []core.Tier, first int, tiers [][]*member, tr *tracker) (out []core.Tier, full []bool) {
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
			if rt[first].Pool != nil {
				q := p.queues[key]
				ahead := 0
				if q != nil {
					ahead = len(q.waiters)
					if i := slices.Index(q.waiters, me); i >= 0 {
						ahead = i
					}
				}
				room, slots, cool, allCool := roomLocked(rt[first], tiers[first], now)
				room -= p.reserved[key]
				if allCool && (cool >= wake || pastDeadline(ctx, cool)) {
					// The cool-down outlasts the call's wait or its deadline: waiting would only hold the call
					// until it meets the gate's open circuit anyway, so it goes on now.
					wake = 0
				}
				wake = min(wake, cool)
				// While every member cools down, the tier as configured meets the gate's open circuit: the
				// call waits for the cool-down to end, however many wait before it.
				if room <= ahead && wake > 0 && ctx.Err() == nil && (queued || allCool || ahead < 4*slots) {
					if !queued {
						if q == nil {
							q = &queue{members: tiers[first], freed: make(chan struct{})}
							p.queues[key] = q
						}
						if tr.front {
							q.waiters, queued = slices.Insert(q.waiters, 0, me), true
						} else {
							q.waiters, queued = append(q.waiters, me), true
						}
					}
					for _, m := range tiers[first] {
						m.lastUsed = now
					}
					freed = q.freed
					return
				}
			}
			if queued {
				p.dequeueLocked(key, me)
				queued = false
			}
			out, full = buildLocked(rt, tiers, now)
			if rt[first].Pool != nil && !full[first] && tr.key == "" {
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

// pastDeadline reports whether ctx's deadline comes before d from now, or at that moment.
func pastDeadline(ctx context.Context, d time.Duration) bool {
	dl, ok := ctx.Deadline()
	return ok && time.Until(dl) <= d
}

// roomLocked is the free slots of a pool tier's members now (a member cooling down has none), their total
// slots, how long until the first cool-down ends (a day when none does), and whether every member cools
// down. p.mu is held.
func roomLocked(tier core.Tier, ms []*member, now time.Time) (room, slots int, cool time.Duration, allCool bool) {
	cool, allCool = 24*time.Hour, len(ms) > 0
	for j, m := range ms {
		_, s := limitOf(m, *tier.Pool, tier.Vendors[j])
		slots += s
		if d := m.coolUntil.Sub(now); d > 0 {
			cool = min(cool, d)
			continue
		}
		allCool = false
		room += max(0, s-m.inFlight)
	}
	return room, slots, cool, allCool
}

// dequeueLocked takes me out of its queue (key), and wakes the calls behind it. p.mu is held.
func (p *Pool) dequeueLocked(key string, me *waiter) {
	q := p.queues[key]
	if q == nil {
		return
	}
	q.waiters = slices.DeleteFunc(q.waiters, func(w *waiter) bool { return w == me })
	if len(q.waiters) == 0 {
		delete(p.queues, key)
	}
	q.wake()
}

// tracker is what one run of a call did with its pool members: the slot it reserved, the members it sent
// to, whether it sent anything, whether a stream committed, and the last attempt's failure.
type tracker struct {
	key   string    // the queue whose slot the run holds until its first attempt; "" for none. Guarded by Pool.mu
	front bool      // the run waits at the front of its queue: the call's last run lost its slot to a vendor 429
	early []*member // the members of pool tiers before the route's last (beforeLast); plan sets it before the run
	left  []*member // the members the run's copy left out, full or cooling down; plan sets it before the run
	// passed is the members the run's copy passed over because the call's rate limit at entry was full for them at its
	// start (RouteHints.RateFull), also in left; plan sets it before the run. A run again would see their tries refused.
	passed []*member
	// unreported is a refused try (VendorError.EntryRate) for each entry of passed not reported yet: watch or observe
	// reports one just before the run's first try or attempt at the entry's tier or a later one (due).
	unreported []core.Attempt

	mu         sync.Mutex
	sent       map[*member]bool
	anySent    bool // a try of the run, a pool member's or not, went to a vendor
	committed  bool
	failed     bool
	lastKind   core.ErrorKind
	declined   bool // the last attempt declined a field the caller set (VendorError.Declined)
	lastRoute  core.RouteVendor
	lastCooled *member // the pool member the last attempt's failure cooled down, or nil: a fresh copy leaves it out
}

// sentAny reports whether a try of the run went to a vendor.
func (tr *tracker) sentAny() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.anySent
}

// unreserveLocked gives back the slot tr holds, and wakes the calls of its queue when it held one. p.mu
// is held.
func (p *Pool) unreserveLocked(tr *tracker) {
	if tr.key == "" {
		return
	}
	if p.reserved[tr.key]--; p.reserved[tr.key] <= 0 {
		delete(p.reserved, tr.key)
	}
	if q := p.queues[tr.key]; q != nil {
		q.wake()
	}
	tr.key = ""
}

// wakeMemberLocked wakes the calls of every queue that waits for a slot of m. p.mu is held.
func (p *Pool) wakeMemberLocked(m *member) {
	for _, q := range p.queues {
		if slices.Contains(q.members, m) {
			q.wake()
		}
	}
}

// due takes from unreported each refused try whose tier is tier or comes before it: the ones to report before a try or
// an attempt at tier.
func (tr *tracker) due(tier int) []core.Attempt {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var due []core.Attempt
	tr.unreported = slices.DeleteFunc(tr.unreported, func(pa core.Attempt) bool {
		if pa.Target.Tier <= tier {
			due = append(due, pa)
			return true
		}
		return false
	})
	return due
}

// observe passes each attempt on to onAttempt unchanged, after noting how it ended. The run's first
// attempt, sent or refused, ends its reservation. A pool member the gate refused with its circuit open
// cools down for the refusal's Retry-After, so the next copy waits for a member the gate takes instead of
// failing on this one. It moves no learned limit: bobr's own refusals never do. An attempt the route's
// reserve_ms skipped or cut counts every member before the last tier as tried, so rescue never runs the call
// again only to skip them and send the last tier twice. Before an attempt, it reports each entry the run's copy
// passed over that watch has not reported yet (tracker.due).
func (p *Pool) observe(byEntry map[entry]*member, tr *tracker, onAttempt func(core.Attempt)) func(core.Attempt) {
	return func(att core.Attempt) {
		for _, pa := range tr.due(att.Target.Tier) {
			onAttempt(pa)
		}
		// A vendor 429 (learn cools its member) or an open circuit (cooled here), with a Retry-After.
		var m *member
		if e := att.Err; e != nil && e.RetryAfter > 0 && (e.Kind == core.ErrCircuitOpen || e.Kind == core.ErrRateLimit) {
			m = byEntry[entry{att.Target.Vendor, att.Target.VendorModel, att.Target.Route.Credential}]
		}
		p.locked(func() {
			p.unreserveLocked(tr)
			if m != nil && att.Err.Kind == core.ErrCircuitOpen {
				p.coolLocked(m, att.Err.RetryAfter)
			}
		})
		tr.mu.Lock()
		if e := att.Err; e != nil && e.Reserve {
			// Skipped or cut for the route's reserve: its cut has passed, so a run again would skip every member
			// before the last tier, those this run left out as full too, and only send the last tier again.
			for _, sm := range tr.early {
				tr.sent[sm] = true
			}
		}
		tr.committed = tr.committed || att.Committed
		tr.failed, tr.lastRoute, tr.lastCooled = att.Err != nil, att.Target.Route, m
		tr.declined = att.Err != nil && att.Err.Declined != ""
		if att.Err != nil {
			tr.lastKind = att.Err.Kind
		}
		tr.mu.Unlock()
		onAttempt(att)
	}
}

// rescue reports whether a failed run of a call runs again, and whether on a fresh copy. It runs again
// when nothing was committed, the last failure is one the engine moves past (not a stop, and not bobr's
// own budget, privacy or expiry), and either a pool member got no try in the run (one it passed over for a full rate
// limit at entry aside: its try would refuse the call), or the last failure is a
// vendor 429 whose cool-down of its member ends within left, what the call may still wait. A declined
// field is never a stop: it came from the caller's request, so it moves past whatever the vendor's rule,
// as in the engine. It runs on a fresh copy only when that failure cooled its pool member down; after any
// other one the copy would be the same and fail the same way, so it runs as configured. After the 429 the
// fresh copy waits for the cool-down at the front of its queue (front). A panic answers false.
func (p *Pool) rescue(tr *tracker, members map[entry]*member, left time.Duration) (again, fresh, front bool) {
	defer func() {
		if recover() != nil {
			again, fresh, front = false, false, false
		}
	}()
	tr.mu.Lock()
	committed, failed, kind, rv, cooled, declined := tr.committed, tr.failed, tr.lastKind, tr.lastRoute, tr.lastCooled, tr.declined
	untried := false
	for _, m := range members {
		untried = untried || !tr.sent[m] && !slices.Contains(tr.passed, m)
	}
	tr.mu.Unlock()
	if committed || !failed || !declined && route.ActionFor(rv, kind) == core.ActionStop {
		return false, false, false
	}
	switch kind {
	case core.ErrBudget, core.ErrPrivacy, core.ErrExpired:
		return false, false, false
	}
	if untried {
		return true, cooled != nil, false
	}
	if kind != core.ErrRateLimit || cooled == nil {
		return false, false, false
	}
	var wait time.Duration
	p.locked(func() { wait = cooled.coolUntil.Sub(p.now()) })
	return wait < left, wait < left, wait < left
}

// watch wraps send to count the tries in flight of each pool member and feed its learner with each try
// it sends. A target that is no pool member's goes to send untouched. The learner is fed here, not from
// onAttempt: only here is the member's count at the try's start known, and a target the gate refused
// never reaches send, so bobr's own refusals never move a limit.
//
// A target is matched by its vendor, vendor model and tenant key id, not by Target.Tier: session pinning,
// inside this wrapper, hands send the tier of its reordered route.
//
// Before the try, it reports each entry the run's copy passed over whose tier the try's is or comes after
// (tracker.due), so the call has left them out before it sends: an attempt reported only when it ends, such as a
// realtime socket, comes after rows the call writes at the send.
func (p *Pool) watch(byEntry map[entry]*member, send core.Send, tr *tracker, onAttempt func(core.Attempt)) core.Send {
	return func(ctx context.Context, t core.Target) core.Attempt {
		for _, pa := range tr.due(t.Tier) {
			onAttempt(pa)
		}
		m := byEntry[entry{t.Vendor, t.VendorModel, t.Route.Credential}]
		tr.mu.Lock()
		tr.anySent = true
		if m != nil {
			tr.sent[m] = true
		}
		tr.mu.Unlock()
		if m == nil {
			return send(ctx, t)
		}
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

// release ends one try of m and wakes the calls waiting for a slot of m.
func (p *Pool) release(m *member) {
	p.locked(func() {
		m.inFlight--
		p.wakeMemberLocked(m)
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
