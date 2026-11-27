// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package pool spreads a tier marked as a pool over its vendors by the concurrency limits it learns: it
// drops the members that are full (spill), weights the rest by their free share (spread), and waits a
// little for a free slot when all are full. It keeps one learned limit per vendor credential and vendor
// model in each process, saves it in its job and at close, and starts from what was saved.
package pool

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Options is what New builds a Pool from.
type Options struct {
	Store core.Store
	Box   core.SecretBox // the secrets box (api.Parts.Box), to tell vendor keys apart without keeping them
	Clock core.Clock
	Log   *slog.Logger
	Node  string
}

const (
	saveEvery = 30 * time.Second // the budget.capacity job's round
	idleAfter = time.Hour        // a member with no try and no wait this long is forgotten after its save
)

// Pool is the pool router of one process. The database is read and written only in its job and in
// Close, never on the call path.
type Pool struct {
	o    Options
	log  *slog.Logger
	keys keyCache

	buildHook func() // tests: runs at the start of each route copy

	mu       sync.Mutex
	members  map[string]*member // by credential + "\x00" + vendor model
	queues   map[string]*queue  // the calls waiting for a free slot, first come first, by queueKey of their members
	reserved map[string]int     // the calls given a slot that have not made their first attempt, likewise
	seed     map[string]float64 // where a new member starts, by member key: the last round's load
	loaded   bool               // the first round's load is done
	live     int                // the live processes, this one included; at least 1
	warnAt   time.Time          // the last Warn of a failed route copy
	closed   bool
}

// New returns a Pool. It starts nothing: its job does the rounds.
func New(o Options) *Pool {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Pool{o: o, log: log, keys: keyCache{box: o.Box}, members: map[string]*member{},
		queues: map[string]*queue{}, reserved: map[string]int{}, live: 1}
}

// Wrap returns a router that spreads each pool tier of a call's route over its members with room before
// inner runs it, and learns from each try it sends. A route with no pool goes to inner as it is.
func (p *Pool) Wrap(inner core.Router) core.Router { return &router{p: p, inner: inner} }

// Close saves this process's learned limits once. Later calls do nothing.
func (p *Pool) Close(ctx context.Context) {
	first := false
	p.locked(func() { first, p.closed = !p.closed, true })
	if !first {
		return
	}
	defer func() {
		if v := recover(); v != nil {
			p.log.Warn("pool: saving learned limits at close panicked", "error", fmt.Sprint(v))
		}
	}()
	if err := p.save(ctx); err != nil {
		p.logStore("pool: saving learned limits at close failed", err)
	}
}

// Jobs returns the pool's one job: budget.capacity, every 30 seconds in every process.
func (p *Pool) Jobs() []api.Job {
	return []api.Job{{Name: "budget.capacity", Every: saveEvery, PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error { return p.round(ctx) }}}
}

// round counts the live processes, loads the saved capacity (each round seeds new members from it, and
// rounds after the first forget the members that were reset), saves this process's members, and forgets
// the idle ones. A store method that is not built yet counts as nothing saved and no live process. It
// returns the other store errors; a panic is logged and dropped.
func (p *Pool) round(ctx context.Context) (err error) {
	defer func() {
		if v := recover(); v != nil {
			p.log.Warn("pool: capacity round panicked", "error", fmt.Sprint(v))
			err = nil
		}
	}()
	if p.o.Store == nil {
		return nil
	}
	var errs []error
	nodes, nerr := p.o.Store.LiveNodes(ctx)
	switch {
	case nerr == nil:
		n := len(nodes)
		if !slices.ContainsFunc(nodes, func(x core.NodeInfo) bool { return x.ID == p.o.Node }) {
			n++
		}
		p.locked(func() { p.live = n })
	case notBuilt(nerr):
		p.log.Debug("pool: live nodes are not built yet")
	default:
		errs = append(errs, nerr)
	}
	if nerr == nil || notBuilt(nerr) {
		rows, lerr := p.o.Store.LoadCapacity(ctx)
		switch {
		case lerr == nil:
			p.load(rows, nodes)
		case notBuilt(lerr):
			p.log.Debug("pool: saved capacity is not built yet")
			p.locked(func() { p.loaded = true })
		default:
			errs = append(errs, lerr)
		}
	}
	if serr := p.save(ctx); serr != nil {
		if notBuilt(serr) {
			p.log.Debug("pool: saving capacity is not built yet")
		} else {
			errs = append(errs, serr)
		}
	}
	p.sweep()
	return errors.Join(errs...)
}

// load takes the saved rows. Each time, it builds the seed afresh: for each (credential, vendor model), the
// sum of the live processes' limits (this one left out) divided by their number plus one; with no live
// process, the newest row's limit. So a member made later starts from what is saved now, never from an
// older load that a reset has since cleared and another process's save has since replaced. After the first
// time, a (credential, vendor model) was reset when it has no row left: the store keeps the newest row of
// each until a reset deletes them all. It has no seed, so a member made later starts at its initial; and a
// member this process saved that has no row of this process any more, or one that started from a seed whose
// rows are gone, starts again at its initial.
func (p *Pool) load(rows []core.VendorCapacity, nodes []core.NodeInfo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seed = seedFrom(rows, nodes, p.o.Node)
	if !p.loaded {
		p.loaded = true
		return
	}
	mine, kept := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		key := r.Credential + "\x00" + r.VendorModel
		kept[key] = true
		if r.Node == p.o.Node {
			mine[key] = true
		}
	}
	for key, m := range p.members {
		if (m.saved && !mine[key]) || (m.seeded && !kept[key]) {
			m.learner = NewLearner(m.initial, m.min, m.ceiling, p.o.Clock)
			m.saved, m.seeded = false, false
			p.log.Info("pool: learned limit reset", "credential", m.credential, "vendor_model", m.vendorModel)
		}
	}
}

// seedFrom is where each saved (credential, vendor model) starts in a new process. See load.
func seedFrom(rows []core.VendorCapacity, nodes []core.NodeInfo, self string) map[string]float64 {
	live := map[string]bool{}
	for _, n := range nodes {
		if n.ID != self {
			live[n.ID] = true
		}
	}
	type acc struct {
		sum     float64
		n       int
		newest  time.Time
		newestL float64
	}
	accs := map[string]*acc{}
	for _, r := range rows {
		key := r.Credential + "\x00" + r.VendorModel
		a := accs[key]
		if a == nil {
			a = &acc{newest: r.UpdatedAt, newestL: r.Concurrency}
			accs[key] = a
		} else if r.UpdatedAt.After(a.newest) {
			a.newest, a.newestL = r.UpdatedAt, r.Concurrency
		}
		if live[r.Node] {
			a.sum += r.Concurrency
			a.n++
		}
	}
	seed := make(map[string]float64, len(accs))
	for key, a := range accs {
		if a.n > 0 {
			seed[key] = a.sum / float64(a.n+1)
		} else {
			seed[key] = a.newestL
		}
	}
	return seed
}

// save writes one row per member of this process, its learned limit held to the ceiling of the entry last
// planned with it (what that entry's calls are held to), so a lowered limits.concurrency shows at once. A
// member is marked saved only when the write went through, so a failed write never reads as a reset later.
func (p *Pool) save(ctx context.Context) error {
	if p.o.Store == nil {
		return nil
	}
	var rows []core.VendorCapacity
	var ms []*member
	p.locked(func() {
		for _, m := range p.members {
			st := m.learner.State()
			rows = append(rows, core.VendorCapacity{Credential: m.credential, VendorModel: m.vendorModel, Node: p.o.Node,
				Project: m.project, Vendor: m.vendor, Concurrency: min(st.Concurrency, m.lastHi), RPM: st.RPM, TPM: st.TPM,
				InFlight: m.inFlight, LimitsSource: st.Source, LastRateLimitAt: st.LastRateLimitAt})
			ms = append(ms, m)
		}
	})
	if len(rows) == 0 {
		return nil
	}
	if err := p.o.Store.SaveCapacity(ctx, p.o.Node, rows); err != nil {
		return err
	}
	p.locked(func() {
		for _, m := range ms {
			m.saved = true
		}
	})
	return nil
}

// sweep forgets the members with no try and no wait for an hour and nothing in flight.
func (p *Pool) sweep() {
	now := p.now()
	p.locked(func() {
		for key, m := range p.members {
			if m.inFlight == 0 && now.Sub(m.lastUsed) >= idleAfter {
				delete(p.members, key)
			}
		}
	})
}

// notBuilt reports whether err says a store method is not built yet.
func notBuilt(err error) bool { return errors.Is(err, store.ErrNotBuilt) }

// logStore logs a store error at Warn, or at Debug when the method is not built yet.
func (p *Pool) logStore(msg string, err error) {
	if notBuilt(err) {
		p.log.Debug(msg, "error", err.Error())
		return
	}
	p.log.Warn(msg, "error", err.Error())
}

// locked runs f with p.mu held, and releases it even when f panics.
func (p *Pool) locked(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

func (p *Pool) now() time.Time {
	if p.o.Clock == nil {
		return time.Now()
	}
	return p.o.Clock.Now()
}
