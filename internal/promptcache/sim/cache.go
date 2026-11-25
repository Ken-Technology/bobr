// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sim

import (
	"math/rand/v2"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// vendorCache is one vendor's prompt cache: Replicas separate caches.
type vendorCache struct {
	rules      core.PromptCacheRules
	ttl        int64 // TTLSeconds in nanoseconds
	longTTL    int64 // LongTTLSeconds in nanoseconds
	stickiness float64
	replicas   []replica
}

// vendorCaches builds one cache per vendor, numbered by name.
func vendorCaches(vendors map[string]Vendor) (map[string]int, []*vendorCache) {
	names := make([]string, 0, len(vendors))
	for name := range vendors {
		names = append(names, name)
	}
	slices.Sort(names)
	index := make(map[string]int, len(names))
	caches := make([]*vendorCache, len(names))
	for i, name := range names {
		v := vendors[name]
		vc := &vendorCache{rules: v.Rules, ttl: seconds(v.Rules.TTLSeconds), longTTL: seconds(v.Rules.LongTTLSeconds),
			stickiness: v.Stickiness, replicas: make([]replica, max(v.Replicas, 1))}
		for r := range vc.replicas {
			vc.replicas[r].idx = map[uint64]int32{}
		}
		index[name], caches[i] = i, vc
	}
	return index, caches
}

// reset empties every replica for the next seed, keeping the memory.
func (vc *vendorCache) reset() {
	for r := range vc.replicas {
		rep := &vc.replicas[r]
		clear(rep.idx)
		rep.ents, rep.free = rep.ents[:0], rep.free[:0]
	}
}

// sweep deletes the entries expired at t, so memory stays bounded.
func (vc *vendorCache) sweep(t int64) {
	for r := range vc.replicas {
		vc.replicas[r].sweep(t)
	}
}

// pick is the replica a call reaches. One replica draws nothing. A keyed call reaches its key's replica
// with probability stickiness, unless the vendor spreads its busy key; any other call reaches a random one.
func (vc *vendorCache) pick(c *call, rng *rand.Rand) int32 {
	n := len(vc.replicas)
	if n == 1 {
		return 0
	}
	if c.affinity != 0 && !c.busy && rng.Float64() < vc.stickiness {
		return int32(c.affinity % uint64(n))
	}
	return int32(rng.IntN(n))
}

// read is the tokens call c reads at t from replica r, renewing what it reads.
func (vc *vendorCache) read(c *call, r int32, t int64) int64 {
	rep := &vc.replicas[r]
	switch vc.rules.Mode {
	case core.PromptCacheAuto:
		return vc.readAuto(c, rep, t)
	case core.PromptCacheBreakpoints:
		return vc.readBreakpoints(c, rep, t)
	}
	return 0
}

// write is what call c, which read read tokens, writes at t to replica r.
func (vc *vendorCache) write(c *call, r int32, t, read int64) written {
	rep := &vc.replicas[r]
	switch vc.rules.Mode {
	case core.PromptCacheAuto:
		return vc.writeAuto(c, rep, t, read)
	case core.PromptCacheBreakpoints:
		return vc.writeBreakpoints(c, rep, t, read)
	}
	return written{}
}

// readAuto reads the longest unbroken chain of live marks from the start, rounded down to whole blocks,
// capped at the prompt, and 0 below the minimum. It renews every mark of the chain.
func (vc *vendorCache) readAuto(c *call, rep *replica, t int64) int64 {
	last := -1
	for i := range c.marks {
		if !rep.touch(c.marks[i].Hash, t) {
			break
		}
		last = i
	}
	if last < 0 {
		return 0
	}
	n := min(vc.whole(c.tokens(c.marks[last].Offset)), c.prompt)
	if n < int64(vc.rules.MinTokens) {
		return 0
	}
	return n
}

// writeAuto caches every mark within the prompt's whole blocks, when the prompt reaches the minimum.
// What it writes is those blocks less what the call read.
func (vc *vendorCache) writeAuto(c *call, rep *replica, t, read int64) written {
	if c.prompt < int64(vc.rules.MinTokens) {
		return written{}
	}
	whole := vc.whole(c.prompt)
	for i := range c.marks {
		if c.tokens(c.marks[i].Offset) > whole {
			break
		}
		rep.put(c.marks[i].Hash, t, vc.ttl)
	}
	if n := whole - read; n > 0 {
		return written{short: n, lifetime: vc.ttl}
	}
	return written{}
}

// whole is n rounded down to a multiple of BlockTokens, when that is above 0.
func (vc *vendorCache) whole(n int64) int64 {
	if b := int64(vc.rules.BlockTokens); b > 0 {
		return n - n%b
	}
	return n
}

// replica is one separate cache: mark hash -> entry. The entries live in ents so a lookup that renews
// one hashes once; free holds the slots of swept entries.
type replica struct {
	idx  map[uint64]int32
	ents []entry
	free []int32
}

// entry is one cached prefix: live while t < expiry.
type entry struct {
	expiry int64
	ttl    int64
}

// touch reports whether h is live at t, and renews it: expiry = max(expiry, t + ttl).
func (r *replica) touch(h uint64, t int64) bool {
	i, ok := r.idx[h]
	if !ok {
		return false
	}
	e := &r.ents[i]
	if t >= e.expiry {
		return false
	}
	e.expiry = max(e.expiry, addSat(t, e.ttl))
	return true
}

// put inserts h at t with ttl, or renews it: expiry = max(expiry, t + ttl), ttl = max(ttl, new ttl).
// An expired entry not yet swept is replaced.
func (r *replica) put(h uint64, t, ttl int64) {
	fresh := entry{expiry: addSat(t, ttl), ttl: ttl}
	if i, ok := r.idx[h]; ok {
		e := &r.ents[i]
		if t >= e.expiry {
			*e = fresh
		} else {
			e.expiry, e.ttl = max(e.expiry, fresh.expiry), max(e.ttl, ttl)
		}
		return
	}
	var i int32
	if n := len(r.free); n > 0 {
		i, r.free = r.free[n-1], r.free[:n-1]
		r.ents[i] = fresh
	} else {
		i = int32(len(r.ents))
		r.ents = append(r.ents, fresh)
	}
	r.idx[h] = i
}

// sweep deletes the entries expired at t. Events run in time order, so none of them could be read again.
func (r *replica) sweep(t int64) {
	for h, i := range r.idx {
		if t >= r.ents[i].expiry {
			delete(r.idx, h)
			r.free = append(r.free, i)
		}
	}
}
