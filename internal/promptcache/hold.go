// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Warm first (cache spec 4.8). The first call of a key goes alone; the calls with that key that arrive
// while it runs wait until it ends or hold_ms passes, so they read what it wrote into the vendor's prompt
// cache instead of all paying to write it. The state is in memory, per process.
const (
	holdCap       = 1000             // the most calls a process holds at once; beyond it calls pass
	holdLeaderMax = 10 * time.Minute // the longest a call can run: an older leader is no longer in flight
	holdMaxKeys   = 10000            // above this many keys the map drops the cold ones
	holdColdAfter = time.Hour        // longer than any vendor's default TTL
	holdWarnEvery = time.Minute      // at most one warning this often
)

// Hold is the warm-first step of the cache planner.
type Hold struct {
	clock core.Clock
	log   *slog.Logger
	cap   int // holdCap; a test lowers it

	mu sync.Mutex
	// keys is by holdKey's digest, so a caller's key of any length costs 32 bytes.
	keys     map[[32]byte]*holdEntry
	sweepAt  int // the key count that triggers the next sweep
	waiting  int // calls waiting now, across keys
	passed   int // calls that passed at the cap since the last warning
	warnedAt time.Time
}

// holdEntry is one key's state: its leader in flight, if any, and when the key was last warmed: the end of
// its last leader, or the start of the last call that passed on it warm (a read renews the vendor's cache).
type holdEntry struct {
	leader   chan struct{} // closed when the leader ends; nil when none is in flight
	leaderAt time.Time
	warmAt   time.Time
}

var _ Holder = (*Hold)(nil)

// NewHold returns the hold step. clock tells when a key was last warmed; log takes the warning a minute.
func NewHold(clock core.Clock, log *slog.Logger) *Hold {
	return &Hold{clock: clock, log: log, cap: holdCap, keys: map[[32]byte]*holdEntry{}, sweepAt: holdMaxKeys}
}

// Hold lets the call go first when its key has no call in flight and was not warmed within the vendor's
// TTL, and returns the release to call when it ends. A call whose key has a leader in flight waits for
// the leader to end, hold_ms, or ctx's end, whichever comes first, and returns nil. Every other call
// returns nil at once: warm first is off (hold_ms 0), the call has no key, the vendor has no prompt
// cache, the key is warm, or the process already holds its cap of calls.
func (h *Hold) Hold(ctx context.Context, in core.PlanInput, fp *core.Fingerprint, req *core.Request) (release func()) {
	if req == nil || in.Resolved == nil {
		return nil
	}
	wait := in.Resolved.Settings.Cache.Hold()
	if wait <= 0 {
		return nil
	}
	key, ok := holdKey(in.Project, fp, req)
	if !ok {
		return nil
	}
	ttl := holdTTL(in.Resolved)
	if ttl <= 0 {
		return nil
	}
	leader, release, warn := h.holdEnter(key, ttl)
	if warn > 0 {
		h.log.Warn("warm first: calls passed without waiting because the hold is full", "passed", warn, "cap", h.cap)
	}
	if leader == nil {
		return release
	}
	timer := time.NewTimer(wait)
	select {
	case <-leader:
	case <-timer.C:
	case <-ctx.Done():
	}
	timer.Stop()
	h.mu.Lock()
	h.waiting--
	h.mu.Unlock()
	return nil
}

// holdKey is the key a call is held by, within its project: the affinity key when set, else the
// signature of the static prefix, as a SHA-256 digest so the map never keeps a caller's text; false when
// the call has neither.
func holdKey(project string, fp *core.Fingerprint, req *core.Request) ([32]byte, bool) {
	switch {
	case req.PromptCacheKey != "":
		return sha256.Sum256([]byte(project + "\x00k\x00" + req.PromptCacheKey)), true
	case fp != nil && fp.Signature != 0:
		return sha256.Sum256([]byte(project + "\x00s\x00" + strconv.FormatUint(fp.Signature, 16))), true
	}
	return [32]byte{}, false
}

// holdTTL is how long the first vendor of the effective route keeps a prompt in its cache: the first entry of its
// first tier with one (core.FirstTier), so a tier the call's input left empty changes nothing. 0 when the route has
// no vendor or that vendor has no prompt cache.
func holdTTL(rs *core.Resolved) time.Duration {
	first := core.FirstTier(rs.Model.Route)
	if len(rs.Model.Route) == 0 || len(rs.Model.Route[first].Vendors) == 0 {
		return 0
	}
	rv := rs.Model.Route[first].Vendors[0]
	rules := rv.CacheRules(rs.Vendors[rv.Vendor].Adapter)
	if rules.Mode == core.PromptCacheNone {
		return 0
	}
	if int64(rules.TTLSeconds) > math.MaxInt64/int64(time.Second) {
		return math.MaxInt64 // validation bounds ttl_seconds only below; past this it would wrap
	}
	return time.Duration(rules.TTLSeconds) * time.Second
}

// holdEnter decides, under the lock, what the call does. It returns the leader's channel when the call
// waits (counted in h.waiting), the release when the call goes first, neither when it passes, and the
// count for a warning when one is due.
func (h *Hold) holdEnter(key [32]byte, ttl time.Duration) (leader <-chan struct{}, release func(), warn int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.clock.Now()
	e := h.keys[key]
	switch {
	case e != nil && e.leader != nil && now.Sub(e.leaderAt) < holdLeaderMax:
		if h.waiting >= h.cap {
			h.passed++
			if now.Sub(h.warnedAt) >= holdWarnEvery {
				warn, h.passed, h.warnedAt = h.passed, 0, now
			}
			return nil, nil, warn
		}
		h.waiting++
		return e.leader, nil, 0
	case e != nil && now.Sub(e.warmAt) < ttl:
		e.warmAt = now // this call reads the vendor's cache, which renews it
		return nil, nil, 0
	}
	if e == nil {
		h.holdSweep(now)
		e = &holdEntry{}
		h.keys[key] = e
	}
	ch := make(chan struct{})
	e.leader, e.leaderAt = ch, now
	var once sync.Once
	return nil, func() { once.Do(func() { h.holdRelease(key, ch) }) }, 0
}

// holdRelease ends the leader ch of key: its waiters go on, and the key is warm from now.
func (h *Hold) holdRelease(key [32]byte, ch chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(ch)
	e := h.keys[key]
	if e == nil { // swept while it ran
		e = &holdEntry{}
		h.keys[key] = e
	}
	if e.leader == ch {
		e.leader = nil
	}
	e.warmAt = h.clock.Now()
}

// holdSweep keeps the map bounded: above sweepAt keys it drops the keys with no leader in flight that were
// last warmed more than holdColdAfter ago. The next sweep waits until the map doubles, so a map of keys
// that are all recent is not scanned on every new key. The caller holds mu.
func (h *Hold) holdSweep(now time.Time) {
	if len(h.keys) < h.sweepAt {
		return
	}
	for key, e := range h.keys {
		inFlight := e.leader != nil && now.Sub(e.leaderAt) < holdLeaderMax
		if !inFlight && now.Sub(e.warmAt) > holdColdAfter {
			delete(h.keys, key)
		}
	}
	h.sweepAt = max(holdMaxKeys, 2*len(h.keys))
}
