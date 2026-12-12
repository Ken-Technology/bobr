// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package hold skips a vendor key that ran out of money, a billing hold, until it is released or
// expires.
package hold

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/store"
)

const (
	holdFor      = 10 * time.Minute // how long a billing answer holds the key
	writeTimeout = 5 * time.Second  // each background store call
	keepLocal    = 30 * time.Second // a hold this process set stays this long though the store does not list it yet
	jobEvery     = 10 * time.Second
	jobName      = "budget.holds"
	reasonBill   = "billing"
	logEvery     = time.Minute // a panic of the same kind is logged at most this often
)

// probeAudit is the audit of the release a successful probe makes.
var probeAudit = core.Audit{Reason: "a probe call succeeded", Actor: "gateway", ActorKind: "system"}

// Options is what New builds a Hold from.
type Options struct {
	Store core.Store
	Clock core.Clock
	Log   *slog.Logger
	Node  string
	Fire  func(core.BudgetAlert) // sends a vendor_billing alert
	Gate  VendorCloser           // the gate whose vendor circuit a release seen in budget.holds ends; nil for none
}

// VendorCloser is a gate whose vendor circuit of one key can be ended (*gate.Gate). The gate skips a vendor
// that answered billing for minutes on its own; a release in another process would otherwise leave this
// process skipping it after the hold is gone.
type VendorCloser interface {
	CloseVendor(project, vendor, credential string)
}

// key is what a hold is kept by: one vendor key of one project. keyID is "" for the operator's key.
type key struct{ project, vendor, keyID string }

// entry is one held key in this process.
type entry struct {
	until       time.Time // held_until
	reason      string
	localAt     time.Time // when this process set it; zero when it came from the store
	probeBy     uint64    // the call that holds this key's probe; 0 for none
	afterChange bool      // a config change since the hold was seen: one probe may go through
}

// Hold is the billing-hold router of one process.
//
// A vendor key that answers that its account has no money (error kind billing, from the vendor) is
// held for its project: every model's tries to that vendor with that key are skipped for 10 minutes,
// a vendor_billing alert goes out once an hour, and after the hold one try goes through as a probe.
// The hold is saved in vendor_holds, and the budget.holds job reads every process's holds back.
//
// The mechanism answers LiteLLM's issue #37592 (a spent account is hit again and again because a billing
// error never cools down) and takes One API's auto-disable of a channel, with a way back: the probe and
// `bobr capacity release`. Ideas only; no code is ported from either.
//
// The call path reads and writes only the memory below; store calls run in the background.
type Hold struct {
	o   Options
	log *slog.Logger

	mu      sync.Mutex
	holds   map[key]*entry
	seen    map[string]int64 // the LastChangeID each project's calls last showed
	alerted map[key]time.Time
	closed  bool // no background store call starts after Close

	calls     atomic.Uint64 // call numbers for probeBy, from 1
	rereading atomic.Bool   // a background re-read of the holds is running
	writes    sync.WaitGroup

	logMu    sync.Mutex
	loggedAt map[string]time.Time // the last panic log of each kind, by the wall clock
}

// New returns a Hold. It starts nothing.
func New(o Options) *Hold {
	log := o.Log
	if log == nil {
		log = slog.Default()
	}
	return &Hold{o: o, log: log, holds: map[key]*entry{}, seen: map[string]int64{}, alerted: map[key]time.Time{},
		loggedAt: map[string]time.Time{}}
}

func (h *Hold) now() time.Time {
	if h.o.Clock == nil {
		return time.Now()
	}
	return h.o.Clock.Now()
}

// Wrap wraps inner with the billing holds.
func (h *Hold) Wrap(inner core.Router) core.Router { return &router{h: h, inner: inner} }

type router struct {
	h     *Hold
	inner core.Router
}

// plan is what the holds do to one call.
type plan struct {
	call    uint64
	route   []core.Tier   // the route for the inner router; nil means the caller's
	left    []int         // the tier of each entry route leaves out
	blocked *core.Attempt // every entry is held: the one refused attempt to report
	probes  map[key]bool  // the probes this call took, each with the afterChange it cleared
	reread  bool          // start a background re-read of the holds
}

// Do plans the call's route with the holds, then either reports one refused attempt and returns its
// error (every entry is held), or runs inner on the planned route, watching each attempt. An entry it
// leaves out counts as open where the engine would have reached it (route.LeftOut): a vendor that declined
// a field the caller set does not make the call answer 400 while a held key might serve it.
func (rt *router) Do(ctx context.Context, snap *core.Snapshot, r *core.Resolved, hints core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	if snap == nil || r == nil {
		return rt.inner.Do(ctx, snap, r, hints, send, onAttempt)
	}
	p, ok := rt.h.safePlan(snap, r)
	if !ok {
		return rt.inner.Do(ctx, snap, r, hints, send, onAttempt)
	}
	if p.reread {
		rt.h.startReread()
	}
	if p.blocked != nil {
		onAttempt(*p.blocked)
		return p.blocked.Err
	}
	run := r
	if p.route != nil {
		cp := *r
		cp.Model.Route = p.route
		run = &cp
		// A held key may serve the call once it is paid: the call's error keeps no field a vendor declined.
		for _, t := range p.left {
			route.LeftOut(ctx, t)
		}
	}
	wrapped := func(att core.Attempt) {
		rt.h.safeObserve(att, p.call)
		onAttempt(att)
	}
	if len(p.probes) > 0 {
		// Deferred, so a vendor call that panics up through inner still frees the key's probe.
		defer rt.h.freeProbes(p.call, p.probes)
	}
	return rt.inner.Do(ctx, snap, run, hints, send, wrapped)
}

// safePlan is plan under recover: ok is false when it panicked, and the call then runs unchanged.
func (h *Hold) safePlan(snap *core.Snapshot, r *core.Resolved) (p plan, ok bool) {
	defer func() {
		if v := recover(); v != nil {
			h.warnPanic("plan", "hold: planning the route panicked; the call runs unchanged", v)
			if p.call != 0 {
				h.freeCall(p.call)
			}
			p, ok = plan{}, false
		}
	}()
	p.call = h.calls.Add(1)
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.planLocked(&p, snap, r, now)
	return p, true
}

// planLocked fills p under h.mu.
func (h *Hold) planLocked(p *plan, snap *core.Snapshot, r *core.Resolved, now time.Time) {
	project := snap.Project
	held := false
	for k := range h.holds {
		if k.project == project {
			held = true
			break
		}
	}
	// A config change since the last call lets one probe through on each held key of the project.
	switch last, ok := h.seen[project]; {
	case !ok:
		h.seen[project] = snap.LastChangeID
	case snap.LastChangeID > last:
		h.seen[project] = snap.LastChangeID
		if held {
			for k, e := range h.holds {
				if k.project == project {
					e.afterChange = true
				}
			}
			p.reread = h.o.Store != nil
		}
	}
	if !held {
		return
	}

	type dropped struct {
		tier  int
		rv    core.RouteVendor
		until time.Time
	}
	var first *dropped
	entries, kept := 0, 0
	route := make([]core.Tier, len(r.Model.Route))
	for i, tr := range r.Model.Route {
		route[i] = tr
		route[i].Vendors = make([]core.RouteVendor, 0, len(tr.Vendors))
		for _, rv := range tr.Vendors {
			entries++
			_, keyID := core.PayerOf(rv)
			k := key{project, rv.Vendor, keyID}
			e := h.holds[k]
			if e != nil && e.probeBy == 0 && (!now.Before(e.until) || e.afterChange) {
				// The call takes the key's probe.
				if p.probes == nil {
					p.probes = map[key]bool{}
				}
				p.probes[k] = e.afterChange
				e.probeBy, e.afterChange = p.call, false
				e = nil
			}
			if e != nil {
				// Held, probing in another call, or this call's probe of the key is an earlier entry.
				if first == nil {
					first = &dropped{tier: i, rv: rv, until: e.until}
				}
				p.left = append(p.left, i)
				continue
			}
			route[i].Vendors = append(route[i].Vendors, rv)
			kept++
		}
	}
	if first == nil {
		return // nothing held in this route
	}
	if entries > 0 && kept == 0 {
		t, err := simple.TargetFor(snap, r.ModelName, first.tier, first.rv)
		if err != nil {
			return // the inner router gets the caller's route, and answers the error
		}
		_, keyID := core.PayerOf(first.rv)
		p.blocked = &core.Attempt{Target: t, StartedAt: now, Err: heldError(first.rv.Vendor, keyID, first.until, now)}
		return
	}
	p.route = route
}

// heldError is the refusal of a call whose every entry is held: 502 billing, no Retry-After.
func heldError(vendor, keyID string, until, now time.Time) *core.VendorError {
	release := "bobr capacity release --vendor " + vendor
	if keyID != "" {
		release += " --key-id " + keyID
	}
	return &core.VendorError{Kind: core.ErrBilling, RetryAfter: max(until.Sub(now), 0),
		Message: fmt.Sprintf("bobr: vendor %s is held until %s after it answered that the account has no money; run %s once it is paid",
			vendor, until.UTC().Format(time.RFC3339), release)}
}

// safeObserve is observe under recover: a panic is logged, and the attempt still reaches the caller.
func (h *Hold) safeObserve(att core.Attempt, call uint64) {
	defer func() {
		if v := recover(); v != nil {
			h.warnPanic("observe", "hold: reading an attempt panicked", v)
		}
	}()
	h.observe(att, call)
}

// observe holds the attempt's key when the vendor answered billing, and ends this call's probe of it.
func (h *Hold) observe(att core.Attempt, call uint64) {
	_, keyID := core.PayerOf(att.Target.Route)
	k := key{att.Target.Project, att.Target.Vendor, keyID}
	if e := att.Err; e != nil && e.Kind == core.ErrBilling && (e.HTTPStatus > 0 || att.HTTPStatus > 0) {
		h.hold(k, h.now())
		return
	}
	var until time.Time
	ended := false // this call's probe of the key succeeded: the hold is gone
	h.locked(func() {
		e := h.holds[k]
		if e == nil || e.probeBy != call {
			return
		}
		e.probeBy = 0
		if att.Err != nil {
			return // another error leaves the hold as it is
		}
		until, ended = e.until, true
		delete(h.holds, k)
	})
	if !ended {
		return
	}
	if now := h.now(); now.Before(until) {
		// The hold had not ended: the probe went through after a config change, so the account was
		// paid. A release an admin made first answers not found.
		h.background(func(ctx context.Context) error {
			_, err := h.o.Store.ReleaseHold(ctx, k.project, core.HoldRelease{Vendor: k.vendor, KeyID: k.keyID}, probeAudit, false)
			if errors.Is(err, core.ErrNotFound) {
				return nil
			}
			return err
		}, "release the hold after a probe", k)
	}
}

// hold sets the key's hold from a billing answer at now, saves it, and fires the hour's alert.
func (h *Hold) hold(k key, now time.Time) {
	until := now.Add(holdFor)
	hour := now.UTC().Truncate(time.Hour)
	fire := false
	h.locked(func() {
		e := h.holds[k]
		if e == nil {
			e = &entry{}
			h.holds[k] = e
		}
		*e = entry{until: until, reason: reasonBill, localAt: now}
		fire = !h.alerted[k].Equal(hour)
		if fire {
			h.alerted[k] = hour
		}
	})

	hold := core.VendorHold{Project: k.project, Vendor: k.vendor, KeyID: k.keyID, Reason: reasonBill, HeldUntil: until, SetAt: now}
	h.background(func(ctx context.Context) error { return h.o.Store.SetHold(ctx, hold) }, "save a billing hold", k)
	if fire && h.o.Fire != nil {
		h.o.Fire(core.BudgetAlert{Project: k.project, Bucket: "vendor=" + k.vendor + ",key_id=" + k.keyID, WindowStart: hour,
			Kind: core.BudgetAlertVendorBilling, Vendor: k.vendor, KeyID: k.keyID, FiredAt: now})
	}
}

// freeProbes frees the probes this call took and did not try. A probe taken on a config change gets
// its afterChange back, so the change still lets one probe through.
func (h *Hold) freeProbes(call uint64, probes map[key]bool) {
	defer func() {
		if v := recover(); v != nil {
			h.warnPanic("free", "hold: freeing a call's probes panicked", v)
		}
	}()
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, afterChange := range probes {
		if e := h.holds[k]; e != nil && e.probeBy == call {
			e.probeBy = 0
			e.afterChange = e.afterChange || afterChange
		}
	}
}

// freeCall frees every probe call holds, after its plan panicked.
func (h *Hold) freeCall(call uint64) {
	defer func() { _ = recover() }()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.holds {
		if e.probeBy == call {
			e.probeBy = 0
		}
	}
}

// background runs fn with its own context in a goroutine Close waits for. An error is logged at Warn,
// except store.ErrNotBuilt; it never reaches a call. Nothing starts after Close, or with no store.
func (h *Hold) background(fn func(ctx context.Context) error, what string, k key) {
	if h.o.Store == nil || !h.startWrite() {
		return
	}
	go func() {
		defer h.writes.Done()
		defer func() {
			if v := recover(); v != nil {
				h.log.Warn("hold: "+what+" panicked", "project", k.project, "vendor", k.vendor, "key_id", k.keyID, "panic", fmt.Sprint(v))
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		if err := fn(ctx); err != nil && !errors.Is(err, store.ErrNotBuilt) {
			h.log.Warn("hold: "+what, "project", k.project, "vendor", k.vendor, "key_id", k.keyID, "err", err)
		}
	}()
}

// startReread starts one background read of the holds, unless one is running.
func (h *Hold) startReread() {
	if !h.rereading.CompareAndSwap(false, true) {
		return
	}
	if h.o.Store == nil || !h.startWrite() {
		h.rereading.Store(false)
		return
	}
	go func() {
		defer h.writes.Done()
		defer h.rereading.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		if err := h.reread(ctx); err != nil {
			h.log.Warn("hold: read the billing holds after a config change", "err", err)
		}
	}()
}

// startWrite counts one more background store call for Close to wait for, unless Close ran. It reports
// whether it did.
func (h *Hold) startWrite() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.writes.Add(1)
	return true
}

// reread replaces the holds in memory by the store's. A hold this process set in the last 30 seconds
// stays as it is, and a key's probe and afterChange carry over. A key whose hold had not ended and is
// gone from the store was released (by an admin, or by a probe in another process): the gate's vendor
// circuit of that key ends too, as the release ends it in the process that served it.
// store.ErrNotBuilt changes nothing.
func (h *Hold) reread(ctx context.Context) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("%s: panicked: %v", jobName, v)
		}
	}()
	rows, err := h.o.Store.Holds(ctx)
	if errors.Is(err, store.ErrNotBuilt) {
		return nil
	}
	if err != nil {
		return err
	}
	now := h.now()
	var released []key
	h.locked(func() {
		next := make(map[key]*entry, len(rows))
		for _, row := range rows {
			k := key{row.Project, row.Vendor, row.KeyID}
			e := &entry{until: row.HeldUntil, reason: row.Reason}
			if old := h.holds[k]; old != nil {
				e.probeBy, e.afterChange = old.probeBy, old.afterChange
			}
			next[k] = e
		}
		for k, old := range h.holds {
			switch {
			case !old.localAt.IsZero() && now.Sub(old.localAt) < keepLocal:
				next[k] = old
			case next[k] == nil && now.Before(old.until):
				released = append(released, k)
			}
		}
		h.holds = next
		for k, hour := range h.alerted {
			if !now.Before(hour.Add(time.Hour)) {
				delete(h.alerted, k)
			}
		}
	})
	if h.o.Gate != nil {
		for _, k := range released {
			h.o.Gate.CloseVendor(k.project, k.vendor, k.keyID)
		}
	}
	return nil
}

// Close stops new background store calls and waits for the running ones, or for ctx to end.
func (h *Hold) Close(ctx context.Context) {
	h.locked(func() { h.closed = true })
	done := make(chan struct{})
	go func() {
		h.writes.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Jobs returns budget.holds, which reads every process's holds back every 10 seconds in every process:
// none with no store.
func (h *Hold) Jobs() []api.Job {
	if h.o.Store == nil {
		return nil
	}
	return []api.Job{{Name: jobName, Every: jobEvery, PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error { return h.reread(ctx) }}}
}

// locked runs f with h.mu held, and releases it even when f panics: a panic recovered higher up must not
// leave every later call waiting on the lock.
func (h *Hold) locked(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}

// warnPanic logs a recovered panic at Warn, at most once a minute per kind, by the wall clock: the
// configured clock may be what panicked.
func (h *Hold) warnPanic(kind, msg string, v any) {
	now := time.Now()
	h.logMu.Lock()
	last, ok := h.loggedAt[kind]
	if ok && now.Sub(last) < logEvery {
		h.logMu.Unlock()
		return
	}
	h.loggedAt[kind] = now
	h.logMu.Unlock()
	h.log.Warn(msg, "panic", fmt.Sprint(v))
}
