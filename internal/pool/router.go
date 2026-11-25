// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// defaultInitial is where a member starts when its pool sets no initial and nothing was saved.
const defaultInitial = 4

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

// Do hands the call to the inner router: unchanged when its route has no pool tier, else with a copy of
// the route where each pool tier holds its members with room, weighted by their free share, with the
// learned limits. A panic or error while building the copy hands the call on unchanged.
func (r *router) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	if !hasPool(res.Model.Route) {
		return r.inner.Do(ctx, snap, res, h, send, onAttempt)
	}
	run, members, err := r.p.plan(ctx, snap, res)
	if err != nil {
		r.p.warn(res.ModelName, err)
		return r.inner.Do(ctx, snap, res, h, send, onAttempt)
	}
	return r.inner.Do(ctx, snap, run, h, r.p.watch(members, send), onAttempt)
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

// plan builds the route copy one call runs with, and the members its targets map to. Each pool tier keeps
// its members with room (spill); a tier whose members are all full is put back as configured. When the
// first tier is a full pool with a queue_ms, plan waits for a free slot first. It writes nothing into
// res: the route's slices are shared with the registry snapshot.
func (p *Pool) plan(ctx context.Context, snap *core.Snapshot, res *core.Resolved) (run *core.Resolved, byEntry map[entry]*member, err error) {
	defer func() {
		if v := recover(); v != nil {
			run, byEntry, err = nil, nil, fmt.Errorf("pool: panic while building the route: %v", v)
		}
	}()
	if p.buildHook != nil {
		p.buildHook()
	}
	route := res.Model.Route

	// The credentials first, outside p.mu: the key cache opens keys under its own lock.
	creds := make([][]string, len(route))
	for i, tier := range route {
		if tier.Pool == nil {
			continue
		}
		creds[i] = make([]string, len(tier.Vendors))
		for j, rv := range tier.Vendors {
			creds[i][j] = p.keys.credential(snap, rv)
		}
	}

	tiers := make([][]*member, len(route)) // each pool tier's members, by entry; nil for a tier that is not a pool
	byEntry = map[entry]*member{}
	var out []core.Tier
	var full []bool
	p.locked(func() {
		now := p.now()
		for i, tier := range route {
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
		out, full = buildLocked(route, tiers)
	})

	if len(route) > 0 && full[0] && route[0].Pool.QueueMS > 0 {
		wait := time.Duration(route[0].Pool.QueueMS) * time.Millisecond
		if p.wait(ctx, snap.Project+"\x00"+res.ModelName, wait, route[0].Vendors, tiers[0]) {
			p.locked(func() { out, full = buildLocked(route, tiers) })
		}
	}
	for i := range out {
		if full[i] {
			out[i] = route[i] // as configured: the call goes on as it would without the pool
		}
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
// number of tries it may have in flight: max(1, floor(L)). p.mu is held.
func limitOf(m *member, rv core.RouteVendor) (l float64, slots int) {
	l = m.learner.Limit()
	if c := rv.Limits.Concurrency; c > 0 {
		l = min(l, float64(c))
	}
	return l, max(1, int(math.Floor(l)))
}

// buildLocked is route with each pool tier's members that have room, each weighted by its free share and
// given its learned limits, and which pool tiers have none left. tiers holds each pool tier's members.
// p.mu is held.
func buildLocked(route []core.Tier, tiers [][]*member) (out []core.Tier, full []bool) {
	out = make([]core.Tier, len(route))
	full = make([]bool, len(route))
	for i, tier := range route {
		if tier.Pool == nil {
			out[i] = tier
			continue
		}
		vendors := make([]core.RouteVendor, 0, len(tier.Vendors))
		for j, rv := range tier.Vendors {
			m := tiers[i][j]
			l, slots := limitOf(m, rv)
			if m.inFlight >= slots {
				continue // spill: the member is full
			}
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

// wait waits up to d, and never past ctx, for a member of a full pool tier to have room. At most 4 times
// the members' total slots wait at once per pool (key); past that it does not wait. It reports whether it
// waited, so the caller builds the copy once more.
func (p *Pool) wait(ctx context.Context, key string, d time.Duration, vendors []core.RouteVendor, ms []*member) bool {
	waiting := false
	p.locked(func() {
		total := 0
		for j, m := range ms {
			_, slots := limitOf(m, vendors[j])
			total += slots
		}
		if p.waiters[key] >= 4*total {
			return
		}
		p.waiters[key]++
		waiting = true
		now := p.now()
		for _, m := range ms {
			m.lastUsed = now
		}
	})
	if !waiting {
		return false
	}
	defer p.locked(func() {
		if p.waiters[key]--; p.waiters[key] <= 0 {
			delete(p.waiters, key)
		}
	})

	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		var room bool
		var freed chan struct{}
		p.locked(func() {
			for j, m := range ms {
				if _, slots := limitOf(m, vendors[j]); m.inFlight < slots {
					room = true
				}
			}
			freed = p.freed
		})
		if room {
			return true
		}
		select {
		case <-freed:
		case <-timer.C:
			return true
		case <-ctx.Done():
			return true
		}
	}
}

// watch wraps send to count the tries in flight of each pool member and feed its learner with each try
// it sends. A target that is no pool member's goes to send untouched. The learner is fed here, not from
// onAttempt: only here is the member's count at the try's start known, and a target the gate refused
// never reaches send, so bobr's own refusals never move a limit.
//
// A target is matched by its vendor, vendor model and tenant key id, not by Target.Tier: session pinning,
// inside this wrapper, hands send the tier of its reordered route.
func (p *Pool) watch(byEntry map[entry]*member, send core.Send) core.Send {
	return func(ctx context.Context, t core.Target) core.Attempt {
		m := byEntry[entry{t.Vendor, t.VendorModel, t.Route.Credential}]
		if m == nil {
			return send(ctx, t)
		}
		var before, live int
		var l *Learner
		p.locked(func() {
			before = m.inFlight
			m.inFlight++
			m.lastUsed = p.now()
			m.project, m.vendor = t.Project, t.Vendor
			l, live = m.learner, p.live
		})
		defer p.release(m) // also when send panics

		wctx, read := core.WatchRateLimit(ctx)
		att := send(wctx, t)
		p.learn(l, att, before, read, live)
		return att
	}
}

// release ends one try of m and wakes the callers waiting for a free slot.
func (p *Pool) release(m *member) {
	p.locked(func() {
		m.inFlight--
		close(p.freed)
		p.freed = make(chan struct{})
	})
}

// learn feeds one sent attempt and its rate-limit headers to l. A panic is logged and dropped: learning
// never fails a call.
func (p *Pool) learn(l *Learner, att core.Attempt, before int, read func() (core.VendorRateLimit, bool), live int) {
	defer func() {
		if v := recover(); v != nil {
			p.warn(att.Target.Model, fmt.Errorf("pool: panic while learning: %v", v))
		}
	}()
	l.Observe(att, before)
	if rl, ok := read(); ok {
		l.RateLimit(rl, live)
	}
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
