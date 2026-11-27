// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sim

// Breakpoint mode: a vendor that caches only at the positions a call marks (Anthropic).
//
// The rules follow LiteLLM's litellm/llms/anthropic/prompt_cache_prediction.py
// (https://github.com/BerriAI/litellm, MIT License, Copyright (c) 2023 Berri AI; see NOTICE): a read
// looks at the breakpoint's own position and the ones before it within 20 blocks, where consecutive
// tool blocks count as one, and takes the longest live entry. Where LiteLLM refuses a request (more
// than 4 breakpoints, a one-hour breakpoint after a five-minute one), the simulator models what bobr's
// Anthropic adapter sends instead (finishCache in internal/adapter/anthropic/cache.go): a breakpoint
// on a prefix under the minimum is dropped, the first breakpoint and the last three are kept, a long
// lifetime after a short one is sent short, and a keyed call with no breakpoint gets one at its end.

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// defaultMaxBreakpoints and defaultLookbackBlocks stand in for MaxBreakpoints and LookbackBlocks 0.
const (
	defaultMaxBreakpoints = 4
	defaultLookbackBlocks = 20
)

// sent is the breakpoints the call sends as the adapter writes them, sorted by mark: its own, or for
// a keyed call with none to an anthropic vendor one short breakpoint on its last mark; less those on a
// prefix under min_tokens; the first and the last max_breakpoints-1 of the rest; and a long lifetime
// after a short one, or with no long_ttl_seconds, sent short.
func sent(c Call, v Vendor) []core.Breakpoint {
	bps := slices.Clone(c.Breakpoints)
	if len(bps) == 0 && c.Affinity != 0 && v.Adapter == "anthropic" && len(c.Marks) > 0 {
		bps = []core.Breakpoint{{Mark: len(c.Marks) - 1, TTL: core.CacheTTLShort}}
	}
	slices.SortStableFunc(bps, func(a, b core.Breakpoint) int { return a.Mark - b.Mark })
	bps = slices.CompactFunc(bps, func(a, b core.Breakpoint) bool { return a.Mark == b.Mark }) // one per block

	tpb := c.TokensPerByte
	if tpb == 0 {
		tpb = DefaultTokensPerByte
	}
	bps = slices.DeleteFunc(bps, func(b core.Breakpoint) bool {
		return int64(float64(c.Marks[b.Mark].Offset)*tpb) < int64(v.Rules.MinTokens)
	})

	slots := v.Rules.MaxBreakpoints
	if slots == 0 {
		slots = defaultMaxBreakpoints
	}
	if len(bps) > slots {
		bps = append(bps[:1:1], bps[len(bps)-(slots-1):]...)
	}

	afterShort := false
	for i := range bps {
		if bps[i].TTL == core.CacheTTLLong && (afterShort || v.Rules.LongTTLSeconds == 0) {
			bps[i].TTL = core.CacheTTLShort
		}
		afterShort = afterShort || bps[i].TTL == core.CacheTTLShort
	}
	return bps
}

// bpoint is a sent breakpoint ready for the cache step.
type bpoint struct {
	hash   uint64
	tokens int64
	ttl    int64 // nanoseconds
	long   bool
}

// points is the cache step's form of the sent breakpoints of p.
func points(p *call, bps []core.Breakpoint, vc *vendorCache) []bpoint {
	out := make([]bpoint, len(bps))
	for i, b := range bps {
		m := p.marks[b.Mark]
		out[i] = bpoint{hash: m.Hash, tokens: p.tokens(m.Offset), ttl: vc.ttl}
		if b.TTL == core.CacheTTLLong {
			out[i].ttl, out[i].long = vc.longTTL, true
		}
	}
	return out
}

// lookback is the marks a read looks at, the longest first: for each sent breakpoint, its own mark and
// the part-end marks before it within limit blocks (0 means 20), its own counting as the first. Each
// part-end mark ends one block, except that the tool parts (part ends 1 to ToolBlocks, right after the
// seed's) are one block together.
func lookback(c Call, bps []core.Breakpoint, limit int) []int32 {
	if limit == 0 {
		limit = defaultLookbackBlocks
	}
	var out []int32
	for _, b := range bps {
		out = append(out, int32(b.Mark))
		ord := 0 // part ends before the breakpoint's mark
		for _, m := range c.Marks[:b.Mark] {
			if m.PartEnd {
				ord++
			}
		}
		cur := -1 // the block of the last mark counted; -1: one that ends no part
		if c.Marks[b.Mark].PartEnd {
			cur = blockOf(ord, c.ToolBlocks)
		}
		blocks := 1
		for j := b.Mark - 1; j >= 0; j-- {
			if !c.Marks[j].PartEnd {
				continue
			}
			ord--
			if id := blockOf(ord, c.ToolBlocks); id != cur {
				blocks, cur = blocks+1, id
			}
			if blocks > limit {
				break
			}
			out = append(out, int32(j))
		}
	}
	slices.SortFunc(out, func(a, b int32) int { return int(b - a) })
	return slices.Compact(out)
}

// blockOf is the block of the part end with ordinal p: the seed's is 0, the tools' (1 to tools) are all 1,
// and each later part is one more.
func blockOf(p, tools int) int {
	return p - min(max(p-1, 0), max(tools-1, 0))
}

// readBreakpoints reads the longest live entry among the lookback marks, 0 below the minimum, and
// renews the entry it reads.
func (vc *vendorCache) readBreakpoints(c *call, rep *replica, t int64) int64 {
	for _, j := range c.lookback {
		m := c.marks[j]
		if rep.touch(m.Hash, t) {
			if n := c.tokens(m.Offset); n >= int64(vc.rules.MinTokens) {
				return n
			}
			return 0
		}
	}
	return 0
}

// writeBreakpoints writes each sent breakpoint's segment past what was read or written before it, at its
// lifetime, and inserts or renews every sent breakpoint's entry.
func (vc *vendorCache) writeBreakpoints(c *call, rep *replica, t, read int64) written {
	var w written
	prev := read
	for _, b := range c.sent {
		if b.tokens > prev {
			if b.long {
				w.long += b.tokens - prev
			} else {
				w.short += b.tokens - prev
			}
			w.lifetime = max(w.lifetime, b.ttl)
			prev = b.tokens
		}
		rep.put(b.hash, t, b.ttl)
	}
	return w
}
