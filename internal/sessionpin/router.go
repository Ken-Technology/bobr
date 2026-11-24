// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package sessionpin keeps the calls that share a prompt cache on the vendor that holds it, and gives
// each session a prompt-cache key.
package sessionpin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	ShortTTL   = 5 * time.Minute // a pin lives this long after its last use, as Anthropic's default cache entry
	LongTTL    = time.Hour       // when the call asked for a cache entry of more than 5 minutes
	DefaultMax = 100_000         // pins kept at most
)

// sweepEvery is how often a full map is searched for expired pins. In between, a new pin on a full map
// deletes one pin and walks no further.
const sweepEvery = time.Second

// pin is where the calls of one session, or of one cached prompt prefix, go first. It holds no session
// id and no request text: the map key is a hash.
type pin struct {
	vendor  string
	tier    int // 0-based tier of the original route the vendor served from
	expires time.Time
}

// Router wraps another router. See Do.
type Router struct {
	Inner core.Router
	Clock core.Clock
	Max   int // 0 means DefaultMax

	mu        sync.Mutex
	pins      map[string]pin // by CacheKey(project, model, id)
	nextSweep time.Time      // makeRoom looks for expired pins again from this time on
}

var _ core.Router = (*Router)(nil)

// New returns a router that pins the calls of inner.
func New(inner core.Router, clock core.Clock) *Router {
	return &Router{Inner: inner, Clock: clock}
}

// Do runs the call through Inner, first on the pinned vendor when the call has one.
//
// A call is pinned by its session, else by its prompt-cache key. The first call to succeed pins the vendor
// that served it; a later call tries that vendor first, then the rest of the route in its own order. A pin
// ends when its vendor fails or is refused in a call, or has left the route, and expires ShortTTL after its
// last use (LongTTL when the call asked for a cache entry of more than 5 minutes). A sensitive call (the
// operation's flag, or a zdr requirement) is pinned as any other, but gets no session prompt-cache key.
func (r *Router) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	id := h.SessionID
	if id == "" && h.CacheKey != "" {
		id = "prefix:" + h.CacheKey
	}
	if id == "" {
		return r.Inner.Do(ctx, snap, res, h, send, onAttempt)
	}
	pinKey := CacheKey(snap.Project, res.ModelName, id)
	state := &callState{modelCache: res.Model.Capabilities.PromptCache}
	if h.SessionID != "" && !res.Sensitive { // tenancy: bobr adds no prompt-cache key of its own to a sensitive call
		state.key = CacheKey(snap.Project, res.ModelName, h.SessionID)
	}
	ctx = context.WithValue(ctx, stateKey{}, state)

	run := res
	var orig []int // the original tier of each tier of the route the inner router gets; nil means the same
	had, pinned := r.lookup(pinKey)
	if pinned {
		i, j := findVendor(res.Model.Route, had)
		if i < 0 {
			r.drop(pinKey, had) // the vendor left the route
			pinned = false
		} else {
			cp := *res
			cp.Model.Route, orig = pinRoute(res.Model.Route, i, j)
			run = &cp
		}
	}

	wrapped := func(att core.Attempt) {
		if t := att.Target.Tier; orig != nil && t >= 0 && t < len(orig) {
			att.Target.Tier = orig[t]
		}
		switch {
		case att.Err != nil:
			// A canceled attempt says the caller gave up, not that the vendor failed.
			if pinned && att.Err.Kind != core.ErrCanceled && att.Target.Vendor == had.vendor {
				r.drop(pinKey, had)
			}
		default:
			ttl := ShortTTL
			if state.long.Load() {
				ttl = LongTTL
			}
			r.served(pinKey, att.Target.Vendor, att.Target.Tier, ttl)
		}
		onAttempt(att)
	}
	return r.Inner.Do(ctx, snap, run, h, send, wrapped)
}

// Pinned returns the vendor and the 0-based tier of the original route that id is pinned to. id is the
// session, or "prefix:" + RouteHints.CacheKey for a call with no session.
func (r *Router) Pinned(project, model, id string) (vendor string, tier int, ok bool) {
	p, ok := r.lookup(CacheKey(project, model, id))
	if !ok {
		return "", 0, false
	}
	return p.vendor, p.tier, true
}

// CacheKey is the prompt-cache key of a session: "bobr-" and the first 32 hex digits of
// SHA-256(project + "\x00" + model + "\x00" + session). It never contains the session itself.
func CacheKey(project, model, session string) string {
	sum := sha256.Sum256([]byte(project + "\x00" + model + "\x00" + session))
	return "bobr-" + hex.EncodeToString(sum[:16])
}

func (r *Router) now() time.Time {
	if r.Clock == nil {
		return time.Now()
	}
	return r.Clock.Now()
}

// lookup returns the live pin under key. An expired pin is deleted and counts as none.
func (r *Router) lookup(key string) (pin, bool) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pins[key]
	if ok && !now.Before(p.expires) {
		delete(r.pins, key)
		return pin{}, false
	}
	return p, ok
}

// drop deletes the pin under key when it is still on the vendor and tier of had: a call that started on an
// older pin never ends a newer one.
func (r *Router) drop(key string, had pin) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.pins[key]; ok && p.vendor == had.vendor && p.tier == had.tier {
		delete(r.pins, key)
	}
}

// served records that vendor served a call at tier. With no pin it pins the vendor, with a pin on the
// same vendor it moves the expiry, and a pin on another vendor stays: the first call to succeed wins.
func (r *Router) served(key, vendor string, tier int, ttl time.Duration) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pins[key]
	if ok && now.Before(p.expires) && p.vendor != vendor {
		return
	}
	if !ok {
		r.makeRoom(now)
	}
	if r.pins == nil {
		r.pins = map[string]pin{}
	}
	r.pins[key] = pin{vendor: vendor, tier: tier, expires: now.Add(ttl)}
}

// makeRoom deletes pins until a new one fits under Max: the expired ones first, then any one. The walk for
// expired pins runs at most once every sweepEvery, so a map full of live pins costs a new pin one delete,
// not a walk of every pin under the lock. r.mu is held.
func (r *Router) makeRoom(now time.Time) {
	limit := r.Max
	if limit <= 0 {
		limit = DefaultMax
	}
	if len(r.pins) < limit {
		return
	}
	if !now.Before(r.nextSweep) {
		for k, p := range r.pins {
			if !now.Before(p.expires) {
				delete(r.pins, k)
			}
		}
		r.nextSweep = now.Add(sweepEvery)
	}
	for k := range r.pins {
		if len(r.pins) < limit {
			break
		}
		delete(r.pins, k)
	}
}

// findVendor returns where the pinned vendor is in route: in the pin's own tier, else the first tier that
// names it. i is -1 when the vendor is no longer in the route.
func findVendor(route []core.Tier, p pin) (i, j int) {
	if p.tier >= 0 && p.tier < len(route) {
		for j, rv := range route[p.tier].Vendors {
			if rv.Vendor == p.vendor {
				return p.tier, j
			}
		}
	}
	for i, tier := range route {
		for j, rv := range tier.Vendors {
			if rv.Vendor == p.vendor {
				return i, j
			}
		}
	}
	return -1, -1
}

// pinRoute returns a new route whose first tier is route[i].Vendors[j] alone, followed by each tier of route
// without it (a tier left empty is left out), and the original tier of each new tier. It writes nothing
// into route: its slices are shared with the registry snapshot.
func pinRoute(route []core.Tier, i, j int) ([]core.Tier, []int) {
	out := make([]core.Tier, 0, len(route)+1)
	orig := make([]int, 0, len(route)+1)
	out = append(out, core.Tier{Vendors: []core.RouteVendor{route[i].Vendors[j]}})
	orig = append(orig, i)
	for k, tier := range route {
		vendors := slices.Clone(tier.Vendors)
		if k == i {
			vendors = slices.Delete(vendors, j, j+1)
		}
		if len(vendors) == 0 {
			continue
		}
		out = append(out, core.Tier{Vendors: vendors})
		orig = append(orig, k)
	}
	return out, orig
}
