// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sim

import (
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// t0 is the base time of every test: fixed, never the clock.
var t0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

// openaiV is the openai defaults on one replica, priced input 1 and cache read 0.1.
func openaiV() Vendor {
	return Vendor{Adapter: "openai", Rules: *core.DefaultPromptCacheRules("openai"), Replicas: 1,
		Price: core.Price{Input: 1, CacheRead: 0.1}}
}

// anthropicV is the anthropic defaults on one replica.
func anthropicV() Vendor {
	return Vendor{Adapter: "anthropic", Rules: *core.DefaultPromptCacheRules("anthropic"), Replicas: 1,
		Price: core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2}}
}

// sigCall is call n of signature sig at t0+at: 8,000 shared bytes (2,000 tokens) and 400 of its own.
func sigCall(n int, sig uint64, at, latency time.Duration) Call {
	return Call{ID: "c" + strconv.Itoa(n), Vendor: "v", Start: t0.Add(at), Latency: latency, PromptBytes: 8400,
		Marks: SyntheticMarks(8000, 400, sig, uint64(n)+1), Signature: sig}
}

// serial is n calls of signature 1, one a second, 300 ms each.
func serial(n int) []Call {
	calls := make([]Call, n)
	for i := range calls {
		calls[i] = sigCall(i, 1, time.Duration(i)*time.Second, 300*time.Millisecond)
	}
	return calls
}

// run runs in with one vendor "v", failing the test on an error.
func run(t testing.TB, v Vendor, calls []Call, o Options) Result {
	t.Helper()
	r, err := Run(Input{Calls: calls, Vendors: map[string]Vendor{"v": v}, Options: o})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }

// wantRW checks one call's read and short write.
func wantRW(t *testing.T, r Result, i int, read, write float64) {
	t.Helper()
	if c := r.Calls[i]; !near(c.ReadTokens, read) || !near(c.WriteTokens, write) {
		t.Errorf("call %d: read %g write %g, want read %g write %g", i, c.ReadTokens, c.WriteTokens, read, write)
	}
}

func TestSerialStreamReadsAfterFirst(t *testing.T) {
	r := run(t, openaiV(), serial(10), Options{})
	wantRW(t, r, 0, 0, 2048) // 2,100 tokens rounded down to 128
	for i := 1; i < 10; i++ {
		wantRW(t, r, i, 1920, 128)
	}
	if want := 9 * 1920.0 / (10 * 2100); !near(r.ReadShare, want) {
		t.Errorf("read share %g, want %g", r.ReadShare, want)
	}
	if want := (2048 + 9*128.0) / (10 * 2100); !near(r.WriteShare, want) {
		t.Errorf("write share %g, want %g", r.WriteShare, want)
	}
	if r.Calls[0].Lifetime != 300*time.Second {
		t.Errorf("lifetime %s, want 5m0s", r.Calls[0].Lifetime)
	}
}

func TestFirstWaveInFlightMisses(t *testing.T) {
	var calls []Call
	for i := range 20 {
		at := time.Duration(0)
		if i >= 10 {
			at = 2 * time.Second
		}
		calls = append(calls, sigCall(i, 1, at, time.Second))
	}
	r := run(t, openaiV(), calls, Options{})
	for i := range 20 {
		want := 0.0
		if i >= 10 {
			want = 1920
		}
		if got := r.Calls[i].ReadTokens; got != want {
			t.Errorf("call %d read %g, want %g", i, got, want)
		}
	}
}

func TestScheduleExpiresPastTTL(t *testing.T) {
	calls := []Call{
		sigCall(0, 1, 0, time.Second), sigCall(1, 2, 0, time.Second), sigCall(2, 3, 0, time.Second),
		sigCall(3, 4, 0, time.Second), sigCall(4, 1, 0, time.Second),
	}
	for _, tc := range []struct {
		ttl  int
		want float64
	}{{2, 0}, {5, 1920}} {
		v := openaiV()
		v.Rules.TTLSeconds = tc.ttl
		r := run(t, v, calls, Options{Mode: ModeSchedule, Slots: 1})
		if got := r.Calls[4].ReadTokens; got != tc.want {
			t.Errorf("ttl %ds: the second A read %g, want %g", tc.ttl, got, tc.want)
		}
		if got := r.Calls[4].Start; !got.Equal(t0.Add(4 * time.Second)) {
			t.Errorf("ttl %ds: the second A started at %s, want t0+4s", tc.ttl, got.Sub(t0))
		}
	}
}

func TestWarmFirstRemovesFirstWave(t *testing.T) {
	calls := make([]Call, 10)
	for i := range calls {
		calls[i] = sigCall(i, 1, 0, time.Second)
	}
	r := run(t, openaiV(), calls, Options{WarmFirst: true})
	if c := r.Calls[0]; c.ReadTokens != 0 || c.Held != 0 {
		t.Errorf("leader read %g held %s, want 0 and 0", c.ReadTokens, c.Held)
	}
	for i := 1; i < 10; i++ {
		if c := r.Calls[i]; c.ReadTokens != 1920 || c.Held != time.Second || !c.Start.Equal(t0.Add(time.Second)) {
			t.Errorf("call %d read %g held %s, want 1920 held 1s", i, c.ReadTokens, c.Held)
		}
	}

	r = run(t, openaiV(), calls, Options{WarmFirst: true, Hold: 500 * time.Millisecond})
	for i := 1; i < 10; i++ {
		if c := r.Calls[i]; c.ReadTokens != 0 || c.Held != 500*time.Millisecond || !c.Start.Equal(t0.Add(500*time.Millisecond)) {
			t.Errorf("hold 500ms: call %d read %g held %s, want 0 held 500ms", i, c.ReadTokens, c.Held)
		}
	}

	r = run(t, openaiV(), calls, Options{})
	if r.ReadTokens != 0 {
		t.Errorf("without warm first: reads %g, want 0", r.ReadTokens)
	}
}

func TestWarmFirstGoesAtOnceWhenWarm(t *testing.T) {
	// A call whose key ended within the TTL is not held, and neither is one while a non-leader runs.
	calls := []Call{sigCall(0, 1, 0, time.Second), sigCall(1, 1, 10*time.Second, time.Second), sigCall(2, 1, 10500*time.Millisecond, time.Second)}
	r := run(t, openaiV(), calls, Options{WarmFirst: true})
	for i, c := range r.Calls {
		if c.Held != 0 {
			t.Errorf("call %d held %s, want 0", i, c.Held)
		}
	}
	// Past the TTL the key needs a new leader: the next call waits behind it.
	calls[1].Start, calls[2].Start = t0.Add(400*time.Second), t0.Add(400500*time.Millisecond)
	r = run(t, openaiV(), calls, Options{WarmFirst: true})
	if r.Calls[1].Held != 0 || r.Calls[2].Held != 500*time.Millisecond || r.Calls[2].ReadTokens != 1920 {
		t.Errorf("past the TTL: held %s and %s, read %g; want 0, 500ms and 1920", r.Calls[1].Held, r.Calls[2].Held, r.Calls[2].ReadTokens)
	}
}

func TestReadsStopAtFirstDifferingBlock(t *testing.T) {
	calls := []Call{
		{ID: "a", Vendor: "v", Start: t0, Latency: time.Second, PromptBytes: 8400, Marks: SyntheticMarks(6000, 2400, 1, 1)},
		{ID: "b", Vendor: "v", Start: t0.Add(10 * time.Second), Latency: time.Second, PromptBytes: 8400, Marks: SyntheticMarks(6000, 2400, 1, 2)},
	}
	r := run(t, openaiV(), calls, Options{})
	if got := r.Calls[1].ReadTokens; got != 1408 { // 1,500 tokens rounded down to 128
		t.Errorf("read %g, want 1408", got)
	}
}

func TestBelowMinimumNotCached(t *testing.T) {
	calls := []Call{
		{ID: "a", Vendor: "v", Start: t0, Latency: time.Second, PromptBytes: 3000, Marks: SyntheticMarks(3000, 0, 1, 0)},
		{ID: "b", Vendor: "v", Start: t0.Add(10 * time.Second), Latency: time.Second, PromptBytes: 3000, Marks: SyntheticMarks(3000, 0, 1, 0)},
	}
	r := run(t, openaiV(), calls, Options{})
	wantRW(t, r, 0, 0, 0)
	wantRW(t, r, 1, 0, 0)
}

// replicated is openaiV on n replicas with stickiness s and no overflow spreading.
func replicated(n int, s float64) Vendor {
	v := openaiV()
	v.Replicas, v.Stickiness, v.Rules.OverflowRPM = n, s, 0
	return v
}

// keyed is calls with affinity key k on each.
func keyed(calls []Call, k uint64) []Call {
	for i := range calls {
		calls[i].Affinity = k
	}
	return calls
}

func TestReplicasDoNotShare(t *testing.T) {
	if got := run(t, replicated(1, 0), serial(20), Options{}).ReadTokens; got != 19*1920 {
		t.Errorf("1 replica: reads %g, want %d", got, 19*1920)
	}
	if got := run(t, replicated(4, 0), serial(20), Options{}).ReadTokens; got < 14*1920 || got > 17*1920 {
		t.Errorf("4 replicas, stickiness 0: reads %g, want %d to %d", got, 14*1920, 17*1920)
	}
	if got := run(t, replicated(4, 1), keyed(serial(20), 42), Options{}).ReadTokens; got != 19*1920 {
		t.Errorf("4 replicas, keyed, stickiness 1: reads %g, want %d", got, 19*1920)
	}
}

func TestStickinessBetween(t *testing.T) {
	// 16 replicas, so the three totals stand well apart whatever the seeds draw.
	total := func(s float64) float64 { return run(t, replicated(16, s), keyed(serial(20), 42), Options{}).ReadTokens }
	lo, mid, hi := total(0), total(0.5), total(1)
	if !(lo < mid && mid < hi) {
		t.Errorf("reads at stickiness 0, 0.5, 1: %g, %g, %g; want strictly increasing", lo, mid, hi)
	}
}

func TestOverflowSpreadsBusyKey(t *testing.T) {
	calls := make([]Call, 60) // one minute
	for i := range calls {
		calls[i] = sigCall(i, 1, time.Duration(i)*time.Second, 300*time.Millisecond)
	}
	keyed(calls, 42)
	v := replicated(4, 1)
	calm := run(t, v, calls, Options{}).ReadTokens
	v.Rules.OverflowRPM = 15
	busy := run(t, v, calls, Options{}).ReadTokens
	if calm != 59*1920 || busy >= calm {
		t.Errorf("reads %g with overflow_rpm 0 and %g with 15; want %d and less", calm, busy, 59*1920)
	}
}

func TestReadableAtFirstByte(t *testing.T) {
	first := sigCall(0, 1, 0, 2*time.Second)
	first.FirstByte = 500 * time.Millisecond
	calls := []Call{first, sigCall(1, 1, time.Second, time.Second)}
	for _, tc := range []struct {
		at   string
		want float64
	}{{core.ReadableAtFirstByte, 1920}, {core.ReadableAtEnd, 0}} {
		v := openaiV()
		v.Rules.ReadableAt = tc.at
		if got := run(t, v, calls, Options{}).Calls[1].ReadTokens; got != tc.want {
			t.Errorf("readable_at %s: read %g, want %g", tc.at, got, tc.want)
		}
	}
}

func TestCostAndFallback(t *testing.T) {
	// Call a writes 2,000 long and 100 short; call b reads 2,000 and leaves 100 uncached.
	marks := func(n uint64) []core.Mark { return SyntheticMarks(8000, 400, 1, n) }
	shared, last := partEnds(marks(1))[0], len(marks(1))-1
	calls := []Call{
		{ID: "a", Vendor: "v", Start: t0, Latency: time.Second, PromptBytes: 8400, Marks: marks(1),
			Breakpoints: []core.Breakpoint{{Mark: shared, TTL: core.CacheTTLLong}, {Mark: last, TTL: core.CacheTTLShort}}},
		{ID: "b", Vendor: "v", Start: t0.Add(10 * time.Second), Latency: time.Second, PromptBytes: 8400, Marks: marks(2),
			Breakpoints: []core.Breakpoint{{Mark: shared, TTL: core.CacheTTLLong}}},
	}
	v := anthropicV()
	v.Price = core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2}
	r := run(t, v, calls, Options{})
	if r.PromptTokens != 4200 || r.ReadTokens != 2000 || r.WriteTokens != 100 || r.WriteLongTokens != 2000 {
		t.Fatalf("tokens: prompt %g read %g write %g long %g, want 4200, 2000, 100, 2000",
			r.PromptTokens, r.ReadTokens, r.WriteTokens, r.WriteLongTokens)
	}
	want := Cost{Uncached: 100e-6, Read: 2000 * 0.1e-6, Write: 100 * 1.25e-6, WriteLong: 2000 * 2e-6}
	want.Total = want.Uncached + want.Read + want.Write + want.WriteLong
	checkCost(t, "priced", r.Cost, want)

	v.Price = core.Price{Input: 1, CacheWrite: 1.25} // no cache read rate: reads cost the input rate; long falls back to write
	r = run(t, v, calls, Options{})
	want = Cost{Uncached: 100e-6, Read: 2000e-6, Write: 100 * 1.25e-6, WriteLong: 2000 * 1.25e-6}
	want.Total = want.Uncached + want.Read + want.Write + want.WriteLong
	checkCost(t, "fallback", r.Cost, want)
}

func checkCost(t *testing.T, name string, got, want Cost) {
	t.Helper()
	if !near(got.Uncached, want.Uncached) || !near(got.Read, want.Read) || !near(got.Write, want.Write) ||
		!near(got.WriteLong, want.WriteLong) || !near(got.Total, want.Total) {
		t.Errorf("%s: cost %+v, want %+v", name, got, want)
	}
}

// partEnds is the indexes of the part-end marks.
func partEnds(marks []core.Mark) []int {
	var out []int
	for i, m := range marks {
		if m.PartEnd {
			out = append(out, i)
		}
	}
	return out
}

// mixedCalls is a varied input: two signatures, keyed and not, overlapping.
func mixedCalls() []Call {
	var calls []Call
	for i := range 40 {
		c := sigCall(i, uint64(1+i%2), time.Duration(i)*700*time.Millisecond, time.Duration(500+i*37%900)*time.Millisecond)
		if i%3 != 0 {
			c.Affinity = uint64(100 + i%4)
		}
		calls = append(calls, c)
	}
	return calls
}

func TestDeterministic(t *testing.T) {
	v := replicated(4, 0.5)
	v.Rules.OverflowRPM = 15
	a := run(t, v, mixedCalls(), Options{WarmFirst: true, Seed: 7})
	b := run(t, v, mixedCalls(), Options{WarmFirst: true, Seed: 7})
	if !reflect.DeepEqual(a, b) {
		t.Error("two runs of one input differ")
	}
	one := run(t, openaiV(), mixedCalls(), Options{Seeds: 1})
	ten := run(t, openaiV(), mixedCalls(), Options{Seeds: 10})
	if !reflect.DeepEqual(one, ten) {
		t.Error("one replica: 1 seed and 10 seeds differ")
	}
}

func TestEmptyInput(t *testing.T) {
	r, err := Run(Input{})
	if err != nil || !reflect.DeepEqual(r, Result{}) {
		t.Errorf("empty input: %+v, %v; want a zero result", r, err)
	}
}

func TestFromPrefixCall(t *testing.T) {
	pc := core.PrefixCall{
		Fingerprint: core.Fingerprint{CallID: "call-1", Project: "demo", Operation: "summarize", StartedAt: t0,
			PromptBytes: 9000, Signature: 11, Affinity: 22,
			Breakpoints: []core.Breakpoint{{Mark: 1, TTL: core.CacheTTLLong}},
			Marks:       []core.Mark{{Offset: 256, Hash: 1}, {Offset: 9000, Hash: 2, PartEnd: true}}},
		AttemptAt: t0.Add(3 * time.Second), Vendor: "vendor-a", VendorModel: "model-a", Status: "ok",
		LatencyMS: 1500, TTFTMS: 400,
	}
	want := Call{ID: "call-1", Vendor: "vendor-a", Start: t0.Add(3 * time.Second), Latency: 1500 * time.Millisecond,
		FirstByte: 400 * time.Millisecond, PromptBytes: 9000, TokensPerByte: 0.3, Marks: pc.Marks,
		Breakpoints: pc.Breakpoints, Signature: 11, Affinity: 22}
	if got := FromPrefixCall(pc, 0.3); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestSyntheticMarks(t *testing.T) {
	a, b := SyntheticMarks(8000, 400, 1, 1), SyntheticMarks(8000, 400, 1, 2)
	if len(a) != 34 || a[31].Offset != 8000 || !a[31].PartEnd || a[33].Offset != 8400 || !a[33].PartEnd || a[30].PartEnd {
		t.Fatalf("marks %+v", a)
	}
	for i := range a {
		if same := a[i].Hash == b[i].Hash; same != (i <= 31) {
			t.Errorf("mark %d at %d: shared %v, want %v", i, a[i].Offset, same, i <= 31)
		}
	}
	if m := SyntheticMarks(0, 300, 1, 1); len(m) != 2 || m[0].Offset != 256 || m[1].Offset != 300 || !m[1].PartEnd {
		t.Errorf("no shared bytes: %+v", m)
	}
	if m := SyntheticMarks(512, 0, 1, 1); len(m) != 2 || m[1].Offset != 512 || !m[1].PartEnd {
		t.Errorf("no unique bytes: %+v", m)
	}
}

func TestRejectsBadInput(t *testing.T) {
	good := func() Input {
		return Input{Calls: serial(2), Vendors: map[string]Vendor{"v": openaiV()}}
	}
	for _, tc := range []struct {
		name string
		edit func(*Input)
		want string
	}{
		{"unknown vendor", func(in *Input) { in.Calls[1].Vendor = "w" }, `sim: call 1 (c1): vendor "w" is not in the input`},
		{"bad rules", func(in *Input) { v := in.Vendors["v"]; v.Rules.Mode = "sometimes"; in.Vendors["v"] = v }, "sim: vendor v: "},
		{"mark past the prompt", func(in *Input) { in.Calls[0].PromptBytes = 8000 }, "sim: call 0 (c0): mark 32"},
		{"breakpoint past the marks", func(in *Input) {
			in.Calls[0].Breakpoints = []core.Breakpoint{{Mark: 34, TTL: core.CacheTTLShort}}
		}, "sim: call 0 (c0): breakpoint 0"},
		{"bad mode", func(in *Input) { in.Options.Mode = "fast" }, `sim: mode must be replay or schedule, got "fast"`},
		{"bad ttl", func(in *Input) { in.Calls[0].Breakpoints = []core.Breakpoint{{Mark: 0, TTL: "1h"}} }, "sim: call 0 (c0): breakpoint 0: ttl"},
		{"unsorted marks", func(in *Input) { m := in.Calls[0].Marks; m[0], m[1] = m[1], m[0] }, "sim: call 0 (c0): mark 1"},
		{"negative latency", func(in *Input) { in.Calls[0].Latency = -1 }, "sim: call 0 (c0): latency"},
		{"negative first byte", func(in *Input) { in.Calls[0].FirstByte = -1 }, "sim: call 0 (c0): first byte"},
		{"negative tokens per byte", func(in *Input) { in.Calls[0].TokensPerByte = -1 }, "sim: call 0 (c0): tokens per byte"},
		{"negative tool blocks", func(in *Input) { in.Calls[0].ToolBlocks = -1 }, "sim: call 0 (c0): tool blocks"},
		{"negative replicas", func(in *Input) { v := in.Vendors["v"]; v.Replicas = -1; in.Vendors["v"] = v }, "sim: vendor v: replicas"},
		{"too many replicas", func(in *Input) { v := in.Vendors["v"]; v.Replicas = maxReplicas + 1; in.Vendors["v"] = v }, "sim: vendor v: replicas"},
		{"stickiness above 1", func(in *Input) { v := in.Vendors["v"]; v.Stickiness = 1.5; in.Vendors["v"] = v }, "sim: vendor v: stickiness"},
		{"negative slots", func(in *Input) { in.Options.Slots = -1 }, "sim: slots"},
		{"negative seeds", func(in *Input) { in.Options.Seeds = -1 }, "sim: seeds"},
		{"too many seeds", func(in *Input) { in.Options.Seeds = maxSeeds + 1 }, "sim: seeds"},
		{"too many prompt tokens", func(in *Input) { in.Calls[0].TokensPerByte = 1e300 }, "sim: call 0 (c0): prompt tokens"},
		{"zero start in replay", func(in *Input) { in.Calls[1].Start = time.Time{} }, "sim: call 1 (c1): start"},
		{"negative hold", func(in *Input) { in.Options.Hold = -1 }, "sim: hold"},
	} {
		in := good()
		tc.edit(&in)
		if _, err := Run(in); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one starting %q", tc.name, err, tc.want)
		}
	}
}

func TestScheduleNeedsNoStart(t *testing.T) {
	// Schedule mode starts calls as slots free up, so calls without a Start (the batch predictor's) run.
	calls := serial(2)
	for i := range calls {
		calls[i].Start = time.Time{}
	}
	r := run(t, openaiV(), calls, Options{Mode: ModeSchedule})
	if got := r.Calls[1].ReadTokens; got != 1920 {
		t.Errorf("read %g, want 1920", got)
	}
}

func TestAutoReadBelowMinimum(t *testing.T) {
	// b shares a's first 2,000 bytes: a live chain of 384 tokens in whole blocks, under the minimum of 1,024.
	calls := []Call{
		{ID: "a", Vendor: "v", Start: t0, Latency: time.Second, PromptBytes: 8400, Marks: SyntheticMarks(8000, 400, 1, 1)},
		{ID: "b", Vendor: "v", Start: t0.Add(10 * time.Second), Latency: time.Second, PromptBytes: 8400, Marks: SyntheticMarks(2000, 6400, 1, 2)},
	}
	wantRW(t, run(t, openaiV(), calls, Options{}), 1, 0, 2048)
}

// scheduleStarts is when each of four 1-second calls starts in schedule mode with slots slots.
func scheduleStarts(t *testing.T, slots int) []time.Duration {
	t.Helper()
	calls := make([]Call, 4)
	for i := range calls {
		calls[i] = sigCall(i, uint64(i+1), 0, time.Second)
	}
	var out []time.Duration
	for _, c := range run(t, openaiV(), calls, Options{Mode: ModeSchedule, Slots: slots}).Calls {
		out = append(out, c.Start.Sub(t0))
	}
	return out
}

func TestScheduleSlots(t *testing.T) {
	if got, want := scheduleStarts(t, 2), []time.Duration{0, 0, time.Second, time.Second}; !reflect.DeepEqual(got, want) {
		t.Errorf("2 slots: starts %v, want %v", got, want)
	}
}

func TestScheduleSlotsAboveCalls(t *testing.T) {
	// More slots than calls: every call starts at once, and no slot is made for nothing.
	if got, want := scheduleStarts(t, math.MaxInt), []time.Duration{0, 0, 0, 0}; !reflect.DeepEqual(got, want) {
		t.Errorf("starts %v, want %v", got, want)
	}
}

func TestOneCachePerVendor(t *testing.T) {
	calls := serial(3)
	calls[1].Vendor = "w"
	r, err := Run(Input{Calls: calls, Vendors: map[string]Vendor{"v": openaiV(), "w": openaiV()}})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{0, 0, 1920} { // w has not seen the prompt; v has
		if got := r.Calls[i].ReadTokens; got != want {
			t.Errorf("call %d read %g, want %g", i, got, want)
		}
	}
}

func TestFirstByteCappedAtEnd(t *testing.T) {
	// A first byte recorded after the end: the write is readable at the end, not later.
	first := sigCall(0, 1, 0, time.Second)
	first.FirstByte = 5 * time.Second
	v := openaiV()
	v.Rules.ReadableAt = core.ReadableAtFirstByte
	r := run(t, v, []Call{first, sigCall(1, 1, 2*time.Second, time.Second)}, Options{})
	if got := r.Calls[1].ReadTokens; got != 1920 {
		t.Errorf("read %g, want 1920", got)
	}
	if got := r.Calls[0].End; !got.Equal(t0.Add(time.Second)) {
		t.Errorf("end t0+%s, want t0+1s", got.Sub(t0))
	}
}

func TestLifetimeLongestOverSeeds(t *testing.T) {
	// b shares a's first part, which a wrote at 1 hour, and adds its own at 5 minutes, on one of two
	// replicas: on a's it writes only its own part (5 minutes), on the other both (1 hour). Over two seeds
	// its lifetime is the longer of the two seeds' own, in either order.
	v := anthropicV()
	v.Replicas = 2
	calls := []Call{
		bpCall("a", 0, []part{seed5000, {400, 2}}, map[int]string{0: long}),
		bpCall("b", 10*time.Second, []part{seed5000, {400, 3}}, map[int]string{0: long, 1: short}),
	}
	lifetime := func(seed uint64, seeds int) time.Duration {
		return run(t, v, calls, Options{Seeds: seeds, Seed: seed}).Calls[1].Lifetime
	}
	one := make([]time.Duration, 65)
	for seed := range one {
		one[seed] = lifetime(uint64(seed), 1)
	}
	done := map[[2]time.Duration]bool{}
	for seed := range len(one) - 1 {
		pair := [2]time.Duration{one[seed], one[seed+1]}
		if done[pair] {
			continue
		}
		done[pair] = true
		if got, want := lifetime(uint64(seed), 2), max(pair[0], pair[1]); got != want {
			t.Errorf("seeds %d and %d, one by one %v: lifetime %s, want %s", seed, seed+1, pair, got, want)
		}
	}
	if len(done) != 4 {
		t.Fatalf("seed pairs found %v, want the four orders of 5m0s and 1h0m0s", done)
	}
}

// BenchmarkRun50k is the prediction job's limit: 50,000 calls of 40 marks each, 4 replicas, 10 seeds.
func BenchmarkRun50k(b *testing.B) {
	calls := make([]Call, 50000)
	for i := range calls {
		sig := uint64(1 + i%50)
		calls[i] = Call{ID: "c" + strconv.Itoa(i), Vendor: "v", Start: t0.Add(time.Duration(i) * 100 * time.Millisecond),
			Latency: time.Duration(800+i%1500) * time.Millisecond, PromptBytes: 10240,
			Marks: SyntheticMarks(7680, 2560, sig, uint64(i)+1), Signature: sig}
		if i%2 == 0 {
			calls[i].Affinity = sig
		}
	}
	if n := len(calls[0].Marks); n != 40 {
		b.Fatalf("%d marks a call, want 40", n)
	}
	v := openaiV()
	v.Replicas, v.Stickiness = 4, 0.8
	in := Input{Calls: calls, Vendors: map[string]Vendor{"v": v}, Options: Options{Seeds: 10}}
	b.ResetTimer()
	for range b.N {
		r, err := Run(in)
		if err != nil || r.ReadTokens == 0 {
			b.Fatal(err, r.ReadTokens)
		}
	}
}
