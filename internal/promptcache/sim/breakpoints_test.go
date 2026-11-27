// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sim

// The cases of TestLiteLLMCases are ported from the tests of LiteLLM's
// litellm/llms/anthropic/prompt_cache_prediction.py (https://github.com/BerriAI/litellm, MIT License,
// Copyright (c) 2023 Berri AI; see NOTICE), as far as they fit bobr's fingerprints and its adapter.

import (
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// part is one part of a made-up prompt: n bytes with identity id.
type part struct {
	n  int
	id uint64
}

// parts is n parts of size bytes, ids from id up.
func parts(n, size int, id uint64) []part {
	out := make([]part, n)
	for i := range out {
		out[i] = part{size, id + uint64(i)}
	}
	return out
}

// prompt builds the marks of a prompt made of ps: a mark every 256 bytes and one at each part's end. Two
// prompts share hashes exactly as far as they share their first parts.
func prompt(ps ...part) ([]core.Mark, int) {
	var marks []core.Mark
	h, off := uint64(0x5eed), 0
	for _, p := range ps {
		h = splitmix64(h ^ p.id)
		end := off + p.n
		for o := (off/256 + 1) * 256; o < end; o += 256 {
			marks = append(marks, core.Mark{Offset: o, Hash: mix(h, o)})
		}
		marks = append(marks, core.Mark{Offset: end, Hash: mix(h, end), PartEnd: true})
		off = end
	}
	return marks, off
}

// bpCall is a call of a prompt made of ps at t0+at, 300 ms long, with breakpoints on the part ends
// listed (by part number) at the lifetimes listed.
func bpCall(id string, at time.Duration, ps []part, bps map[int]string) Call {
	marks, n := prompt(ps...)
	c := Call{ID: id, Vendor: "v", Start: t0.Add(at), Latency: 300 * time.Millisecond, PromptBytes: n, Marks: marks}
	ends := partEnds(marks)
	for p := range len(ends) {
		if ttl, ok := bps[p]; ok {
			c.Breakpoints = append(c.Breakpoints, core.Breakpoint{Mark: ends[p], TTL: ttl})
		}
	}
	return c
}

const (
	short = core.CacheTTLShort
	long  = core.CacheTTLLong
)

var seed5000 = part{5000, 1} // a seed part of 1,250 tokens, above the minimum

func TestBreakpointReadsMarkedPrefix(t *testing.T) {
	marks := func(n uint64) []core.Mark { return SyntheticMarks(8000, 400, 1, n) }
	bp := []core.Breakpoint{{Mark: partEnds(marks(1))[0], TTL: short}}
	calls := []Call{
		{ID: "a", Vendor: "v", Start: t0, Latency: time.Second, PromptBytes: 8400, Marks: marks(1), Breakpoints: bp},
		{ID: "b", Vendor: "v", Start: t0.Add(10 * time.Second), Latency: time.Second, PromptBytes: 8400, Marks: marks(2), Breakpoints: bp},
	}
	r := run(t, anthropicV(), calls, Options{})
	wantRW(t, r, 0, 0, 2000)
	wantRW(t, r, 1, 2000, 0)
	if r.Calls[0].WriteLongTokens != 0 || r.Calls[0].Lifetime != 300*time.Second {
		t.Errorf("call a: long %g lifetime %s, want 0 and 5m0s", r.Calls[0].WriteLongTokens, r.Calls[0].Lifetime)
	}
}

func TestNoBreakpointNoCache(t *testing.T) {
	r := run(t, anthropicV(), serial(3), Options{})
	if r.ReadTokens != 0 || r.WriteTokens != 0 || r.WriteLongTokens != 0 || r.Calls[0].Lifetime != 0 {
		t.Errorf("read %g write %g long %g lifetime %s, want nothing", r.ReadTokens, r.WriteTokens, r.WriteLongTokens, r.Calls[0].Lifetime)
	}
}

func TestAutomaticBreakpointForKeyedCall(t *testing.T) {
	first := []part{{8000, 1}, {400, 2}}
	calls := []Call{
		bpCall("a", 0, first, nil),
		bpCall("b", 10*time.Second, append(first[:2:2], part{400, 3}, part{400, 4}), nil),
	}
	keyed(calls, 9)
	r := run(t, anthropicV(), calls, Options{})
	wantRW(t, r, 0, 0, 2100)
	wantRW(t, r, 1, 2100, 200) // call a's whole prompt, then its own two parts

	v := anthropicV()
	v.Adapter = "openai" // breakpoint rules, but no adapter that turns on automatic caching
	if r := run(t, v, calls, Options{}); r.ReadTokens != 0 || r.WriteTokens != 0 {
		t.Errorf("openai adapter: read %g write %g, want 0 and 0", r.ReadTokens, r.WriteTokens)
	}
}

func TestAtMostFourBreakpoints(t *testing.T) {
	six := parts(6, 5000, 10) // part ends at 1,250, 2,500, ... 7,500 tokens
	all := map[int]string{0: short, 1: short, 2: short, 3: short, 4: short, 5: short}
	first := bpCall("a", 0, six, all)
	ends := partEnds(first.Marks)
	if got, want := sent(first, anthropicV()), []core.Breakpoint{
		{Mark: ends[0], TTL: short}, {Mark: ends[3], TTL: short}, {Mark: ends[4], TTL: short}, {Mark: ends[5], TTL: short},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %+v, want the first and the last three %+v", got, want)
	}
	for _, tc := range []struct {
		name   string
		shares int // parts shared with call a
		want   float64
	}{
		{"through the second", 2, 1250}, // the second breakpoint was not sent: the first is the longest entry
		{"through the third", 3, 1250},
		{"through the fourth", 4, 5000},
	} {
		later := bpCall("b", 10*time.Second, append(six[:tc.shares:tc.shares], part{5000, 99}), map[int]string{tc.shares - 1: short})
		r := run(t, anthropicV(), []Call{first, later}, Options{})
		if r.Calls[0].WriteTokens != 7500 {
			t.Errorf("%s: call a wrote %g, want 7500", tc.name, r.Calls[0].WriteTokens)
		}
		if got := r.Calls[1].ReadTokens; got != tc.want {
			t.Errorf("%s: read %g, want %g", tc.name, got, tc.want)
		}
	}
}

func TestMaxBreakpointsFromRules(t *testing.T) {
	v := anthropicV()
	v.Rules.MaxBreakpoints = 2
	six := parts(6, 5000, 10)
	first := bpCall("a", 0, six, map[int]string{0: short, 1: short, 2: short, 3: short, 4: short, 5: short})
	ends := partEnds(first.Marks)
	if got, want := sent(first, v), []core.Breakpoint{{Mark: ends[0], TTL: short}, {Mark: ends[5], TTL: short}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %+v, want the first and the last %+v", got, want)
	}
	// The fourth part's breakpoint was not sent, so a call that shares four parts reads only the first.
	later := bpCall("b", 10*time.Second, append(six[:4:4], part{5000, 99}), map[int]string{3: short})
	if got := run(t, v, []Call{first, later}, Options{}).Calls[1].ReadTokens; got != 1250 {
		t.Errorf("read %g, want 1250", got)
	}
}

func TestLifetimesInOrder(t *testing.T) {
	two := parts(2, 5000, 10) // part ends at 1,250 and 2,500 tokens
	for _, tc := range []struct {
		name            string
		bps             map[int]string
		longTTL         int
		short, long     float64
		lifetime        time.Duration
		wantSentLengths []string
	}{
		{"short then long", map[int]string{0: short, 1: long}, 3600, 2500, 0, 300 * time.Second, []string{short, short}},
		{"long then short", map[int]string{0: long, 1: short}, 3600, 1250, 1250, time.Hour, []string{long, short}},
		{"no long lifetime", map[int]string{0: long, 1: long}, 0, 2500, 0, 300 * time.Second, []string{short, short}},
	} {
		v := anthropicV()
		v.Rules.LongTTLSeconds = tc.longTTL
		c := bpCall("a", 0, two, tc.bps)
		var got []string
		for _, b := range sent(c, v) {
			got = append(got, b.TTL)
		}
		if !reflect.DeepEqual(got, tc.wantSentLengths) {
			t.Errorf("%s: sent %v, want %v", tc.name, got, tc.wantSentLengths)
		}
		r := run(t, v, []Call{c}, Options{})
		if cr := r.Calls[0]; cr.WriteTokens != tc.short || cr.WriteLongTokens != tc.long || cr.Lifetime != tc.lifetime {
			t.Errorf("%s: short %g long %g lifetime %s, want %g, %g, %s", tc.name, cr.WriteTokens, cr.WriteLongTokens, cr.Lifetime, tc.short, tc.long, tc.lifetime)
		}
	}
}

// lookbackRead is what a call that shares seed5000 with an earlier call breakpointed there reads, when
// it adds tools tool parts and then others more parts, with a breakpoint on its last part.
func lookbackRead(t *testing.T, tools, others, toolBlocks int) float64 {
	t.Helper()
	return lookbackReadOn(t, anthropicV(), tools, others, toolBlocks)
}

// lookbackReadOn is lookbackRead on v.
func lookbackReadOn(t *testing.T, v Vendor, tools, others, toolBlocks int) float64 {
	t.Helper()
	first := bpCall("a", 0, []part{seed5000, {400, 2}}, map[int]string{0: short})
	ps := append([]part{seed5000}, parts(tools, 100, 100)...)
	ps = append(ps, parts(others, 100, 200)...)
	later := bpCall("b", 10*time.Second, ps, map[int]string{tools + others: short})
	later.ToolBlocks = toolBlocks
	return run(t, v, []Call{first, later}, Options{}).Calls[1].ReadTokens
}

func TestLookbackTwentyBlocks(t *testing.T) {
	if got := lookbackRead(t, 0, 19, 0); got != 1250 {
		t.Errorf("19 parts added: read %g, want 1250", got)
	}
	if got := lookbackRead(t, 0, 20, 0); got != 0 {
		t.Errorf("20 parts added: read %g, want 0", got)
	}
}

func TestLookbackFromRules(t *testing.T) {
	v := anthropicV()
	v.Rules.LookbackBlocks = 5
	if got := lookbackReadOn(t, v, 0, 4, 0); got != 1250 {
		t.Errorf("lookback 5, 4 parts added: read %g, want 1250", got)
	}
	if got := lookbackReadOn(t, v, 0, 5, 0); got != 0 {
		t.Errorf("lookback 5, 5 parts added: read %g, want 0", got)
	}
}

func TestToolBlocksCountAsOne(t *testing.T) {
	if got := lookbackRead(t, 5, 17, 5); got != 1250 {
		t.Errorf("22 parts, the first 5 tools: read %g, want 1250", got)
	}
	if got := lookbackRead(t, 5, 17, 0); got != 0 {
		t.Errorf("22 parts, tools unknown: read %g, want 0", got)
	}
}

func TestBreakpointBelowMinimumDropped(t *testing.T) {
	ps := []part{{3000, 1}, {400, 2}} // the breakpoint at 3,000 bytes: 750 tokens
	calls := []Call{bpCall("a", 0, ps, map[int]string{0: short}), bpCall("b", 10*time.Second, ps, map[int]string{0: short})}
	if got := sent(calls[0], anthropicV()); len(got) != 0 {
		t.Errorf("sent %+v, want none", got)
	}
	r := run(t, anthropicV(), calls, Options{})
	wantRW(t, r, 0, 0, 0)
	wantRW(t, r, 1, 0, 0)
}

func TestLongLifetimeOutlivesGap(t *testing.T) {
	v := anthropicV()
	v.Rules.TTLSeconds, v.Rules.LongTTLSeconds = 1, 10
	for _, tc := range []struct {
		ttl  string
		want float64
	}{{long, 1250}, {short, 0}} {
		var calls []Call
		for i := range 4 {
			calls = append(calls, bpCall("c", time.Duration(i)*2*time.Second, []part{seed5000, {400, uint64(10 + i)}}, map[int]string{0: tc.ttl}))
		}
		r := run(t, v, calls, Options{})
		for i := 1; i < 4; i++ {
			if got := r.Calls[i].ReadTokens; got != tc.want {
				t.Errorf("%s: call %d read %g, want %g", tc.ttl, i, got, tc.want)
			}
		}
	}
}

func TestReadRenewsEntry(t *testing.T) {
	// a writes the seed at 0.3 s, live until 1.3 s. b reads it at 1 s and writes only its own last part, so
	// only b's read keeps the seed live past 1.3 s, for c at 1.8 s.
	v := anthropicV()
	v.Rules.TTLSeconds = 1
	calls := []Call{
		bpCall("a", 0, []part{seed5000, {400, 2}}, map[int]string{0: short}),
		bpCall("b", time.Second, []part{seed5000, {400, 3}}, map[int]string{1: short}),
		bpCall("c", 1800*time.Millisecond, []part{seed5000, {400, 4}}, map[int]string{1: short}),
	}
	r := run(t, v, calls, Options{})
	for i, want := range []float64{0, 1250, 1250} {
		if got := r.Calls[i].ReadTokens; got != want {
			t.Errorf("call %s read %g, want %g", calls[i].ID, got, want)
		}
	}
}

func TestWriteRaisesLifetime(t *testing.T) {
	// The seed is written at 1 s by a, at 10 s by b and at 1 s again by c, so a read now renews it by 10 s:
	// d's read at 10.5 s keeps it live for e at 15 s. Had b not raised it, or c lowered it back, a read would
	// renew it by 1 s, and it would be gone by then.
	v := anthropicV()
	v.Rules.TTLSeconds, v.Rules.LongTTLSeconds = 1, 10
	calls := []Call{
		bpCall("a", 0, []part{seed5000, {400, 2}}, map[int]string{0: short}),
		bpCall("b", 500*time.Millisecond, []part{seed5000, {400, 3}}, map[int]string{0: long}),
		bpCall("c", time.Second, []part{seed5000, {400, 4}}, map[int]string{0: short}),
		bpCall("d", 10500*time.Millisecond, []part{seed5000, {400, 5}}, map[int]string{1: short}),
		bpCall("e", 15*time.Second, []part{seed5000, {400, 6}}, map[int]string{1: short}),
	}
	if got := run(t, v, calls, Options{}).Calls[4].ReadTokens; got != 1250 {
		t.Errorf("e read %g, want 1250", got)
	}
}

func TestBlockOf(t *testing.T) {
	for _, tc := range []struct{ p, tools, want int }{
		{0, 0, 0}, {1, 0, 1}, {7, 0, 7}, {0, 5, 0}, {1, 5, 1}, {5, 5, 1}, {6, 5, 2}, {9, 5, 5}, {3, 1, 3},
	} {
		if got := blockOf(tc.p, tc.tools); got != tc.want {
			t.Errorf("blockOf(%d, %d) = %d, want %d", tc.p, tc.tools, got, tc.want)
		}
	}
}

// TestLiteLLMCases holds the breakpoint cases of LiteLLM's tests that fit bobr's model. Where LiteLLM
// refuses a request, bobr's Anthropic adapter sends a fixed one, and the case expects what it sends.
func TestLiteLLMCases(t *testing.T) {
	// test_cache_plan_lookback_counts_native_positions: a breakpoint 19 blocks after a cached one still
	// finds it, 20 blocks after does not, and 30 consecutive tool blocks count as one. LiteLLM groups the
	// tool_use and tool_result blocks of a message; a fingerprint knows only the tool parts.
	for _, tc := range []struct {
		name                      string
		tools, others, toolBlocks int
		want                      float64
	}{
		{"text 19", 0, 19, 0, 1250},
		{"text 20", 0, 20, 0, 0},
		{"tools 30", 30, 0, 30, 1250},
	} {
		if got := lookbackRead(t, tc.tools, tc.others, tc.toolBlocks); got != tc.want {
			t.Errorf("lookback %s: read %g, want %g", tc.name, got, tc.want)
		}
	}

	// test_cache_plan_preserves_hierarchical_prefixes_and_public_policy: tools 1h, system 1h, first
	// message 5m are three breakpoints at 1h, 1h and 5m.
	three := bpCall("a", 0, parts(3, 5000, 10), map[int]string{0: long, 1: long, 2: short})
	r := run(t, anthropicV(), []Call{three}, Options{})
	if c := r.Calls[0]; c.WriteLongTokens != 2500 || c.WriteTokens != 1250 || c.Lifetime != time.Hour {
		t.Errorf("hierarchical: long %g short %g lifetime %s, want 2500, 1250, 1h0m0s", c.WriteLongTokens, c.WriteTokens, c.Lifetime)
	}

	// test_cache_plan_unsupported_is_explicit, invalid_cache_ttl_order: 5m then 1h. LiteLLM refuses the
	// request; the adapter sends both at 5m.
	order := bpCall("a", 0, parts(2, 5000, 10), map[int]string{0: short, 1: long})
	if got := sent(order, anthropicV()); got[1].TTL != short {
		t.Errorf("5m then 1h: sent %+v, want the second short", got)
	}

	// too_many_cache_breakpoints: LiteLLM refuses five; the adapter keeps the first and the last three.
	five := bpCall("a", 0, parts(5, 5000, 10), map[int]string{0: short, 1: short, 2: short, 3: short, 4: short})
	ends := partEnds(five.Marks)
	if got := sent(five, anthropicV()); len(got) != 4 || got[0].Mark != ends[0] || got[1].Mark != ends[2] {
		t.Errorf("five breakpoints: sent %+v, want parts 0, 2, 3 and 4", got)
	}

	// test_cache_plan_automatic_cache_and_thinking_use_last_cacheable_block: automatic caching puts one
	// breakpoint on the last block. bobr's adapter turns it on for a keyed call, at the default lifetime.
	auto := bpCall("a", 0, parts(2, 5000, 10), nil)
	auto.Affinity = 3
	if got := sent(auto, anthropicV()); !reflect.DeepEqual(got, []core.Breakpoint{{Mark: len(auto.Marks) - 1, TTL: short}}) {
		t.Errorf("automatic: sent %+v, want one short breakpoint on the last mark", got)
	}
}
