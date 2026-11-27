// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package sim models each vendor's prompt cache (cache spec 4.3): it replays recorded calls, or
// schedules them as slots free up, against the vendor's rules, its replicas and their stickiness,
// and says what each call would have read and written and what the run's input would cost.
//
// It is pure: no database, no clock, no network, no goroutines. The same Input always gives the
// same Result. It imports internal/core for types only.
package sim

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// DefaultTokensPerByte is the tokens-per-byte ratio of a call that gives none.
const DefaultTokensPerByte = 0.25

// DefaultSeeds is how many runs Run averages when Options.Seeds is 0.
const DefaultSeeds = 10

// The largest input Run accepts, far above any real one: past them a run would take too long, run out of
// memory or overflow its token counts.
const (
	maxSeeds        = 100
	maxReplicas     = 1024
	maxPromptTokens = 1 << 40 // a call's prompt bytes times its tokens per byte
)

const (
	ModeReplay   = "replay"   // each call starts at its recorded Start (the default)
	ModeSchedule = "schedule" // calls start in input order as slots free up
)

// Vendor is one vendor's prompt cache as the simulator models it.
type Vendor struct {
	Adapter    string                // "anthropic" adds the automatic breakpoint of a keyed call with none
	Rules      core.PromptCacheRules // what the vendor really keeps
	Replicas   int                   // separate caches; 0 means 1, at most 1,024
	Stickiness float64               // 0 to 1: the share of keyed calls that reach their key's replica
	Price      core.Price            // USD per million tokens
}

// Call is one vendor call.
type Call struct {
	ID            string
	Vendor        string        // a key of Input.Vendors
	Start         time.Time     // when it was sent; replay mode starts it then, so it must be set there
	Latency       time.Duration // from send to the end of the answer
	FirstByte     time.Duration // from send to the first byte; 0 means Latency
	PromptBytes   int
	TokensPerByte float64           // 0 means DefaultTokensPerByte
	Marks         []core.Mark       // sorted by Offset, each at most PromptBytes
	Breakpoints   []core.Breakpoint // Mark indexes into Marks
	Signature     uint64
	Affinity      uint64 // 0: no affinity key
	ToolBlocks    int    // how many part-end marks after the first one end tool parts; 0 when unknown
}

// Options says how to run.
type Options struct {
	Mode      string        // ModeReplay ("" too) or ModeSchedule
	Slots     int           // schedule mode: calls in flight at once; 0 means 1, more than the calls means all of them
	WarmFirst bool          // hold calls behind the first in flight of their key
	Hold      time.Duration // warm first: the longest wait; 0 means until the first call ends
	Seeds     int           // runs averaged; 0 means DefaultSeeds, at most 100
	Seed      uint64        // the first run's seed; the runs use Seed, Seed+1, ...
}

// Input is one simulation.
type Input struct {
	Calls   []Call
	Vendors map[string]Vendor
	Options Options
}

// CallResult is what one call read and wrote: means over the seeds.
type CallResult struct {
	ID              string
	Start, End      time.Time     // after any hold; the same in every seed
	Held            time.Duration // how long warm first held it
	PromptTokens    float64
	ReadTokens      float64
	WriteTokens     float64       // written at the short (default) lifetime
	WriteLongTokens float64       // written at the long lifetime
	Lifetime        time.Duration // the longest lifetime it wrote in any seed; 0 when it wrote nothing
}

// Cost is a run's input cost in USD.
type Cost struct {
	Uncached, Read, Write, WriteLong, Total float64
}

// Result is a whole run.
type Result struct {
	Calls                                                  []CallResult // in input order
	PromptTokens, ReadTokens, WriteTokens, WriteLongTokens float64
	ReadShare                                              float64 // ReadTokens / PromptTokens; 0 when no tokens
	WriteShare                                             float64 // (WriteTokens + WriteLongTokens) / PromptTokens
	Cost                                                   Cost
}

// Run simulates in. It is deterministic: the same Input gives the same Result.
func Run(in Input) (Result, error) {
	if err := check(in); err != nil {
		return Result{}, err
	}
	if len(in.Calls) == 0 {
		return Result{}, nil
	}
	base := in.Calls[0].Start
	for _, c := range in.Calls[1:] {
		if c.Start.Before(base) {
			base = c.Start
		}
	}
	names, caches := vendorCaches(in.Vendors)
	spans := times(in, base)
	evs := events(spans)
	calls := prepare(in, names, caches, spans, evs)

	runs := in.Options.Seeds
	if runs == 0 {
		runs = DefaultSeeds
	}
	random := false
	for _, vc := range caches {
		random = random || len(vc.replicas) > 1
	}
	if !random {
		runs = 1 // nothing is random: every seed gives the same result
	}

	sums := make([]callSums, len(calls))
	replica := make([]int32, len(calls)) // this seed's replica of each call, chosen at its read
	got := make([]int64, len(calls))     // this seed's read of each call
	for k := range runs {
		rng := rand.New(rand.NewPCG(in.Options.Seed+uint64(k), 0))
		for _, vc := range caches {
			vc.reset()
		}
		for n, ev := range evs {
			i := ev.call
			c := &calls[i]
			vc := caches[c.vendor]
			if ev.kind == evRead {
				replica[i] = vc.pick(c, rng)
				got[i] = vc.read(c, replica[i], ev.t)
				sums[i].read += float64(got[i])
			}
			if ev.kind == evWrite || ev.both {
				sums[i].add(vc.write(c, replica[i], ev.t, got[i]))
			}
			if (n+1)%sweepEvery == 0 {
				for _, vc := range caches {
					vc.sweep(ev.t)
				}
			}
		}
	}
	return results(in, base, spans, calls, sums, float64(runs)), nil
}

// sweepEvery is how many events pass between two sweeps of expired entries.
const sweepEvery = 10000

// ---- Input checks ----

// check refuses an input Run cannot model. Every error starts with "sim: ".
func check(in Input) error {
	o := in.Options
	switch o.Mode {
	case "", ModeReplay, ModeSchedule:
	default:
		return fmt.Errorf("sim: mode must be replay or schedule, got %q", o.Mode)
	}
	switch {
	case o.Slots < 0:
		return fmt.Errorf("sim: slots must be >= 0, got %d", o.Slots)
	case o.Seeds < 0 || o.Seeds > maxSeeds:
		return fmt.Errorf("sim: seeds must be 0 to %d, got %d", maxSeeds, o.Seeds)
	case o.Hold < 0:
		return fmt.Errorf("sim: hold must be >= 0, got %s", o.Hold)
	}
	names := make([]string, 0, len(in.Vendors))
	for name := range in.Vendors {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		v := in.Vendors[name]
		if err := v.Rules.Validate(); err != nil {
			return fmt.Errorf("sim: vendor %s: %v", name, err)
		}
		if v.Replicas < 0 || v.Replicas > maxReplicas {
			return fmt.Errorf("sim: vendor %s: replicas must be 0 to %d, got %d", name, maxReplicas, v.Replicas)
		}
		if !(v.Stickiness >= 0 && v.Stickiness <= 1) {
			return fmt.Errorf("sim: vendor %s: stickiness must be 0 to 1, got %g", name, v.Stickiness)
		}
	}
	for i, c := range in.Calls {
		if err := checkCall(c, in.Vendors, o.Mode != ModeSchedule); err != nil {
			return fmt.Errorf("sim: call %d (%s): %v", i, c.ID, err)
		}
	}
	return nil
}

// checkCall is check for one call, in replay mode when replay is set; the caller names the call.
func checkCall(c Call, vendors map[string]Vendor, replay bool) error {
	if _, ok := vendors[c.Vendor]; !ok {
		return fmt.Errorf("vendor %q is not in the input", c.Vendor)
	}
	switch {
	case replay && c.Start.IsZero():
		return fmt.Errorf("start must be set in replay mode")
	case c.Latency < 0:
		return fmt.Errorf("latency must be >= 0, got %s", c.Latency)
	case c.FirstByte < 0:
		return fmt.Errorf("first byte must be >= 0, got %s", c.FirstByte)
	case c.PromptBytes < 0:
		return fmt.Errorf("prompt bytes must be >= 0, got %d", c.PromptBytes)
	case !(c.TokensPerByte >= 0) || math.IsInf(c.TokensPerByte, 1):
		return fmt.Errorf("tokens per byte must be a number >= 0, got %g", c.TokensPerByte)
	case float64(c.PromptBytes)*or(c.TokensPerByte, DefaultTokensPerByte) > maxPromptTokens:
		return fmt.Errorf("prompt tokens (prompt bytes times tokens per byte) must be at most %d, got %g",
			maxPromptTokens, float64(c.PromptBytes)*or(c.TokensPerByte, DefaultTokensPerByte))
	case c.ToolBlocks < 0:
		return fmt.Errorf("tool blocks must be >= 0, got %d", c.ToolBlocks)
	}
	for j, m := range c.Marks {
		if m.Offset < 0 || m.Offset > c.PromptBytes {
			return fmt.Errorf("mark %d: offset must be 0 to the prompt bytes (%d), got %d", j, c.PromptBytes, m.Offset)
		}
		if j > 0 && m.Offset < c.Marks[j-1].Offset {
			return fmt.Errorf("mark %d: marks must be sorted by offset, got %d after %d", j, m.Offset, c.Marks[j-1].Offset)
		}
	}
	for j, b := range c.Breakpoints {
		if b.Mark < 0 || b.Mark >= len(c.Marks) {
			return fmt.Errorf("breakpoint %d: mark must be 0 to %d, got %d", j, len(c.Marks)-1, b.Mark)
		}
		if b.TTL != core.CacheTTLShort && b.TTL != core.CacheTTLLong {
			return fmt.Errorf("breakpoint %d: ttl must be short or long, got %q", j, b.TTL)
		}
	}
	return nil
}

// ---- Timing ----

// span is when one call runs, in nanoseconds from the input's earliest Start.
type span struct {
	arrive int64 // when it wanted to start
	start  int64 // after any hold
	write  int64 // when its cache write becomes readable
	end    int64
}

// times computes every call's span. It does not depend on the seed.
func times(in Input, base time.Time) []span {
	o := in.Options
	spans := make([]span, len(in.Calls))
	keys := map[uint64]*warmKey{}
	place := func(i int, arrive int64) {
		c := in.Calls[i]
		lat := int64(c.Latency)
		start := arrive
		if o.WarmFirst {
			start = warmFirst(keys, c, in.Vendors[c.Vendor], arrive, int64(o.Hold))
		}
		sp := span{arrive: arrive, start: start, end: addSat(start, lat)}
		sp.write = sp.end
		if in.Vendors[c.Vendor].Rules.ReadableAt == core.ReadableAtFirstByte && c.FirstByte > 0 {
			sp.write = min(addSat(start, int64(c.FirstByte)), sp.end)
		}
		spans[i] = sp
	}
	if o.Mode == ModeSchedule {
		slots := make([]int64, min(max(o.Slots, 1), len(in.Calls))) // a min-heap of free times, all at the earliest Start
		for i := range in.Calls {
			place(i, slots[0])
			slots[0] = spans[i].end // a held call keeps its slot while it waits
			siftDown(slots)
		}
		return spans
	}
	order := make([]int, len(in.Calls))
	for i := range order {
		order[i] = i
	}
	starts := make([]int64, len(in.Calls))
	for i, c := range in.Calls {
		starts[i] = int64(c.Start.Sub(base))
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(starts[a], starts[b]) })
	for _, i := range order {
		place(i, starts[i])
	}
	return spans
}

// warmKey is what warm first knows of one key.
type warmKey struct {
	leaderEnd int64 // the end of the call that went first; it runs while leaderEnd > now
	lastEnd   int64 // the latest end of any started call of the key
}

// warmFirst is the start of a call that arrives at a: behind the leader of its key while one runs
// (at most hold, when hold is above 0), at a when a call of the key runs or ended within the vendor's
// TTL, else at a as the key's new leader. Calls arrive in time order.
func warmFirst(keys map[uint64]*warmKey, c Call, v Vendor, a, hold int64) int64 {
	key := c.Affinity
	if key == 0 {
		key = c.Signature
	}
	if key == 0 {
		return a
	}
	k := keys[key]
	start := a
	switch {
	case k != nil && k.leaderEnd > a:
		start = k.leaderEnd
		if hold > 0 {
			start = min(start, addSat(a, hold))
		}
	case k != nil && k.lastEnd >= a-seconds(v.Rules.TTLSeconds):
		// warm, or warming: go now
	default:
		if k == nil {
			k = &warmKey{}
			keys[key] = k
		}
		k.leaderEnd = addSat(a, int64(c.Latency))
	}
	k.lastEnd = max(k.lastEnd, addSat(start, int64(c.Latency)))
	return start
}

// siftDown restores the min-heap h after its top changed.
func siftDown(h []int64) {
	i := 0
	for {
		l := 2*i + 1
		if l >= len(h) {
			return
		}
		m := l
		if r := l + 1; r < len(h) && h[r] < h[l] {
			m = r
		}
		if h[i] <= h[m] {
			return
		}
		h[i], h[m] = h[m], h[i]
		i = m
	}
}

// ---- Events ----

const (
	evWrite = 0 // at equal times writes come first: a waiter that starts as its leader ends reads its write
	evRead  = 1
)

// event is a call's read at its start or its write.
type event struct {
	t    int64
	call int32
	kind uint8
	both bool // a read whose write is at the same time: the call writes right after it reads
}

// events lists every read and write, sorted by time, writes before reads, then by input index.
func events(spans []span) []event {
	evs := make([]event, 0, 2*len(spans))
	for i, sp := range spans {
		if sp.write == sp.start {
			evs = append(evs, event{t: sp.start, call: int32(i), kind: evRead, both: true})
			continue
		}
		evs = append(evs, event{t: sp.start, call: int32(i), kind: evRead}, event{t: sp.write, call: int32(i), kind: evWrite})
	}
	slices.SortFunc(evs, func(a, b event) int {
		if a.t != b.t {
			return cmp.Compare(a.t, b.t)
		}
		if a.kind != b.kind {
			return int(a.kind) - int(b.kind)
		}
		return int(a.call - b.call)
	})
	return evs
}

// ---- Prepared calls ----

// call is what the cache step needs of one Call, computed once for every seed.
type call struct {
	vendor   int
	marks    []core.Mark
	tpb      float64
	prompt   int64 // prompt tokens
	affinity uint64
	busy     bool     // the vendor spreads this call's key: OverflowRPM or more of its calls in the last minute
	sent     []bpoint // breakpoint mode: the breakpoints as sent, by mark
	lookback []int32  // breakpoint mode: the marks a read looks at, longest first
}

// tokens is the tokens of the first offset bytes of the call's prompt.
func (c *call) tokens(offset int) int64 { return int64(float64(offset) * c.tpb) }

// prepare builds each call's seed-independent state.
func prepare(in Input, names map[string]int, caches []*vendorCache, spans []span, evs []event) []call {
	calls := make([]call, len(in.Calls))
	for i, c := range in.Calls {
		v := in.Vendors[c.Vendor]
		p := call{vendor: names[c.Vendor], marks: c.Marks, tpb: c.TokensPerByte, affinity: c.Affinity}
		if p.tpb == 0 {
			p.tpb = DefaultTokensPerByte
		}
		p.prompt = p.tokens(c.PromptBytes)
		if v.Rules.Mode == core.PromptCacheBreakpoints {
			bps := sent(c, v)
			p.sent = points(&p, bps, caches[p.vendor])
			p.lookback = lookback(c, bps, v.Rules.LookbackBlocks)
		}
		calls[i] = p
	}
	markBusy(in, calls, spans, evs)
	return calls
}

// markBusy sets busy on each keyed call of a vendor with an overflow_rpm, from the calls of its key on
// that vendor that started in the 60 seconds before it, in the order the reads run.
func markBusy(in Input, calls []call, spans []span, evs []event) {
	type group struct {
		vendor int
		key    uint64
	}
	windows := map[group][]int64{}
	for _, ev := range evs {
		if ev.kind != evRead {
			continue
		}
		c := &calls[ev.call]
		rpm := in.Vendors[in.Calls[ev.call].Vendor].Rules.OverflowRPM
		if rpm <= 0 || c.affinity == 0 {
			continue
		}
		g := group{c.vendor, c.affinity}
		w := windows[g]
		s := spans[ev.call].start
		n := 0
		for n < len(w) && w[n] <= s-int64(time.Minute) {
			n++
		}
		w = append(w[n:], s)
		windows[g] = w
		c.busy = len(w)-1 >= rpm
	}
}

// ---- Results ----

// callSums adds up one call's reads and writes over the seeds.
type callSums struct {
	read, write, writeLong float64
	lifetime               int64
}

// add adds one write.
func (s *callSums) add(w written) {
	s.write += float64(w.short)
	s.writeLong += float64(w.long)
	s.lifetime = max(s.lifetime, w.lifetime)
}

// written is what one call's write added in one seed.
type written struct {
	short, long int64 // tokens written at each lifetime
	lifetime    int64 // the longest lifetime written; 0 when nothing was
}

// results turns the sums of runs seeds into the Result.
func results(in Input, base time.Time, spans []span, calls []call, sums []callSums, runs float64) Result {
	var r Result
	r.Calls = make([]CallResult, len(in.Calls))
	for i, c := range in.Calls {
		s, sp := sums[i], spans[i]
		cr := CallResult{
			ID:              c.ID,
			Start:           base.Add(time.Duration(sp.start)),
			End:             base.Add(time.Duration(sp.end)),
			Held:            time.Duration(sp.start - sp.arrive),
			PromptTokens:    float64(calls[i].prompt),
			ReadTokens:      s.read / runs,
			WriteTokens:     s.write / runs,
			WriteLongTokens: s.writeLong / runs,
			Lifetime:        time.Duration(s.lifetime),
		}
		r.Calls[i] = cr
		r.PromptTokens += cr.PromptTokens
		r.ReadTokens += cr.ReadTokens
		r.WriteTokens += cr.WriteTokens
		r.WriteLongTokens += cr.WriteLongTokens
		p := in.Vendors[c.Vendor].Price
		r.Cost.Uncached += max(0, cr.PromptTokens-cr.ReadTokens-cr.WriteTokens-cr.WriteLongTokens) * p.Input / 1e6
		r.Cost.Read += cr.ReadTokens * or(p.CacheRead, p.Input) / 1e6
		r.Cost.Write += cr.WriteTokens * or(p.CacheWrite, p.Input) / 1e6
		r.Cost.WriteLong += cr.WriteLongTokens * or(p.CacheWriteLong, or(p.CacheWrite, p.Input)) / 1e6
	}
	if r.PromptTokens > 0 {
		r.ReadShare = r.ReadTokens / r.PromptTokens
		r.WriteShare = (r.WriteTokens + r.WriteLongTokens) / r.PromptTokens
	}
	r.Cost.Total = r.Cost.Uncached + r.Cost.Read + r.Cost.Write + r.Cost.WriteLong
	return r
}

// or is rate, else fallback when rate is 0: the pricer's fallback for a cache rate.
func or(rate, fallback float64) float64 {
	if rate != 0 {
		return rate
	}
	return fallback
}

// ---- Small helpers ----

// seconds is n seconds in nanoseconds, the largest int64 when that does not fit.
func seconds(n int) int64 {
	if int64(n) > math.MaxInt64/int64(time.Second) {
		return math.MaxInt64
	}
	return int64(n) * int64(time.Second)
}

// addSat is a+b for b >= 0, the largest int64 when that does not fit.
func addSat(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}
