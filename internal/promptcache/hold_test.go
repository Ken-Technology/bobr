// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bytes"
	"context"
	"log/slog"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// holdQuick is how soon a call that should not wait has to return. Every hold in these tests that it is
// told apart from is 5 s, so the margin only absorbs a slow test machine.
const holdQuick = 250 * time.Millisecond

// holdClock is a settable clock.
type holdClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *holdClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *holdClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

var holdT0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// holdNew is a hold step on a clock at holdT0, logging into buf.
func holdNew() (*Hold, *holdClock, *bytes.Buffer) {
	clock := &holdClock{now: holdT0}
	buf := &bytes.Buffer{}
	return NewHold(clock, slog.New(slog.NewTextHandler(&holdSyncWriter{w: buf}, nil))), clock, buf
}

// holdSyncWriter makes a buffer safe to log into from many goroutines.
type holdSyncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *holdSyncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// holdInput is a call of operation support.reply in project with that hold_ms (no cache policy when 0), on an
// effective route of one vendor, fake-a on the openai adapter, with rules (nil: the openai default, 300 s).
func holdInput(project string, holdMS int, rules *core.PromptCacheRules) core.PlanInput {
	rs := &core.Resolved{Operation: "support.reply", Variant: "a",
		Model: core.ModelSpec{Route: []core.Tier{{Vendors: []core.RouteVendor{
			{Vendor: "fake-a", VendorModel: "small-1", PromptCacheRules: rules}}}}},
		Vendors: map[string]core.VendorEndpoint{"fake-a": {Adapter: "openai"}}}
	if holdMS > 0 {
		rs.Settings.Cache = &core.CachePolicy{HoldMS: holdMS}
	}
	return core.PlanInput{CallID: "c1", Project: project, Resolved: rs}
}

// holdReq is a chat request with that prompt cache key ("" for none).
func holdReq(key string) *core.Request {
	return &core.Request{PromptCacheKey: key,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

// holdCall runs f in a goroutine. Its channel gets f's release (nil or not) when f returns.
func holdCall(f func() func()) <-chan func() {
	out := make(chan func(), 1)
	go func() { out <- f() }()
	return out
}

// holdNow wants f to return within holdQuick, and returns its release.
func holdNow(t *testing.T, what string, f func() func()) func() {
	t.Helper()
	select {
	case r := <-holdCall(f):
		return r
	case <-time.After(holdQuick):
		t.Fatalf("%s did not return at once", what)
		return nil
	}
}

// holdBlocked wants ch to stay empty for 50 ms.
func holdBlocked(t *testing.T, what string, ch <-chan func()) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("%s returned while the first call was in flight", what)
	case <-time.After(50 * time.Millisecond):
	}
}

// holdDone wants ch to get a nil release within holdQuick.
func holdDone(t *testing.T, what string, ch <-chan func()) {
	t.Helper()
	select {
	case r := <-ch:
		if r != nil {
			t.Fatalf("%s returned a release after waiting", what)
		}
	case <-time.After(holdQuick):
		t.Fatalf("%s did not return after the first call ended", what)
	}
}

// holdWaiting waits until h counts n waiting calls.
func holdWaiting(t *testing.T, h *Hold, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.mu.Lock()
		got := h.waiting
		h.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d calls waiting, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHoldOffWithoutHoldMS(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 0, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	if r := holdNow(t, "the first call", call); r != nil {
		t.Fatal("the first call got a release with hold_ms 0")
	}
	if r := holdNow(t, "the second call", call); r != nil {
		t.Fatal("the second call got a release with hold_ms 0")
	}
	// A policy that sets other fields but leaves hold_ms 0 is off too.
	in.Resolved.Settings.Cache = &core.CachePolicy{Response: true}
	if r := holdNow(t, "a call with hold_ms 0 in a policy", call); r != nil {
		t.Fatal("a call with hold_ms 0 in a policy got a release")
	}
}

func TestHoldSecondWaitsForFirst(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	release := holdNow(t, "the first call", call)
	if release == nil {
		t.Fatal("the first call got no release")
	}
	second := holdCall(call)
	holdBlocked(t, "the second call", second)
	release()
	holdDone(t, "the second call", second)
}

func TestHoldWaitsAtMostHoldMS(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 100, nil)
	if r := h.Hold(context.Background(), in, nil, holdReq("k1")); r == nil {
		t.Fatal("the first call got no release")
	}
	start := time.Now()
	if r := h.Hold(context.Background(), in, nil, holdReq("k1")); r != nil {
		t.Fatal("the second call got a release")
	}
	if took := time.Since(start); took < 100*time.Millisecond || took >= 300*time.Millisecond {
		t.Fatalf("the second call waited %v, want 100 ms to 300 ms", took)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.waiting != 0 {
		t.Fatalf("%d calls still counted as waiting", h.waiting)
	}
}

func TestHoldNeverPastDeadline(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	if r := h.Hold(context.Background(), in, nil, holdReq("k1")); r == nil {
		t.Fatal("the first call got no release")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if r := h.Hold(ctx, in, nil, holdReq("k1")); r != nil {
		t.Fatal("the second call got a release")
	}
	if took := time.Since(start); took >= 300*time.Millisecond {
		t.Fatalf("the second call waited %v past its 50 ms deadline", took)
	}
}

func TestHoldWarmKeyPasses(t *testing.T) {
	h, clock, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	release := call()
	if release == nil {
		t.Fatal("the first call got no release")
	}
	release()
	clock.set(holdT0.Add(100 * time.Second))
	if r := holdNow(t, "a call inside the TTL", call); r != nil {
		t.Fatal("a call on a warm key went first")
	}
	if r := holdNow(t, "a third call", call); r != nil {
		t.Fatal("a third call on a warm key went first")
	}
}

func TestHoldAfterTTLGoesFirstAgain(t *testing.T) {
	h, clock, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	call()()
	clock.set(holdT0.Add(301 * time.Second))
	release := holdNow(t, "a call after the TTL", call)
	if release == nil {
		t.Fatal("a call after the TTL did not go first")
	}
	next := holdCall(call)
	holdBlocked(t, "the next call", next)
	release()
	holdDone(t, "the next call", next)
}

func TestHoldCapPassesExtraCalls(t *testing.T) {
	h, clock, logs := holdNew()
	h.cap = 2
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	release := call()
	if release == nil {
		t.Fatal("the leader got no release")
	}
	waiters := []<-chan func(){holdCall(call), holdCall(call)}
	holdWaiting(t, h, 2)
	if r := holdNow(t, "the fourth call", call); r != nil {
		t.Fatal("the fourth call went first")
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "passed=1 cap=2") {
		t.Fatalf("want one warning with the counts, got %q", logs.String())
	}
	// A second pass within the minute is counted, not logged; the next warning after the minute carries both.
	holdNow(t, "the fifth call", call)
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("a second warning within the minute: %q", logs.String())
	}
	clock.set(holdT0.Add(time.Minute))
	holdNow(t, "the sixth call", call)
	if n := strings.Count(logs.String(), "level=WARN"); n != 2 || !strings.Contains(logs.String(), "passed=2 cap=2") {
		t.Fatalf("want a second warning with the count since the first, got %q", logs.String())
	}
	if strings.Contains(logs.String(), "k1") || strings.Contains(logs.String(), "hi") {
		t.Fatalf("the warning carries a key or text: %q", logs.String())
	}
	release()
	for i, w := range waiters {
		holdDone(t, "waiter "+string(rune('1'+i)), w)
	}
}

func TestHoldKeyIsAffinityElseSignature(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	fp := &core.Fingerprint{Signature: 0xabc}

	a := holdNow(t, "key a", func() func() { return h.Hold(context.Background(), in, fp, holdReq("a")) })
	b := holdNow(t, "key b", func() func() { return h.Hold(context.Background(), in, fp, holdReq("b")) })
	if a == nil || b == nil {
		t.Fatal("two calls with different keys and one signature did not both go first")
	}

	bySig := func() func() { return h.Hold(context.Background(), in, fp, holdReq("")) }
	first := holdNow(t, "the first call by signature", bySig)
	if first == nil {
		t.Fatal("the first call by signature got no release")
	}
	second := holdCall(bySig)
	holdBlocked(t, "the second call by signature", second)
	first()
	holdDone(t, "the second call by signature", second)

	for _, c := range []struct {
		name string
		fp   *core.Fingerprint
	}{{"no fingerprint", nil}, {"signature 0", &core.Fingerprint{}}} {
		for range 2 {
			if r := holdNow(t, c.name, func() func() { return h.Hold(context.Background(), in, c.fp, holdReq("")) }); r != nil {
				t.Fatalf("%s: a call with no key went first", c.name)
			}
		}
	}
}

func TestHoldPerProject(t *testing.T) {
	h, _, _ := holdNew()
	for _, project := range []string{"p1", "p2"} {
		in := holdInput(project, 5000, nil)
		if r := holdNow(t, project, func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }); r == nil {
			t.Fatalf("%s: the first call of the key in this project did not go first", project)
		}
	}
}

func TestHoldNoPromptCache(t *testing.T) {
	h, _, _ := holdNew()
	none := holdInput("p1", 5000, &core.PromptCacheRules{Mode: core.PromptCacheNone, TTLSeconds: 300})
	empty := holdInput("p1", 5000, nil)
	empty.Resolved.Model.Route = nil
	gemini := holdInput("p1", 5000, nil)
	gemini.Resolved.Vendors["fake-a"] = core.VendorEndpoint{Adapter: "gemini"}
	for name, in := range map[string]core.PlanInput{"mode none": none, "empty route": empty, "an adapter with no prompt cache": gemini} {
		for range 2 {
			if r := holdNow(t, name, func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }); r != nil {
				t.Fatalf("%s: a call went first", name)
			}
		}
	}
	// The route vendor's own rules win over the adapter's: a 2-second TTL is warm 1 s after and cold 3 s after.
	h, clock, _ := holdNew()
	own := holdInput("p1", 5000, &core.PromptCacheRules{Mode: core.PromptCacheAuto, TTLSeconds: 2})
	call := func() func() { return h.Hold(context.Background(), own, nil, holdReq("k1")) }
	call()()
	clock.set(holdT0.Add(time.Second))
	if r := holdNow(t, "a call 1 s after", call); r != nil {
		t.Fatal("a call inside the route vendor's TTL went first")
	}
	clock.set(holdT0.Add(3 * time.Second))
	if r := holdNow(t, "a call 3 s after", call); r == nil {
		t.Fatal("a call after the route vendor's TTL did not go first")
	}
}

// TestHoldPassesOverAnEmptyFirstTier: a tier the call's input left with no entry (max_input_tokens) stays in the
// route, empty. The hold reads the first tier with a vendor, so the second call still waits for the first.
func TestHoldPassesOverAnEmptyFirstTier(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	in.Resolved.Model.Route = append([]core.Tier{{}}, in.Resolved.Model.Route...)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	release := holdNow(t, "the first call", call)
	if release == nil {
		t.Fatal("the first call got no release: the empty first tier turned warm first off")
	}
	second := holdCall(call)
	holdBlocked(t, "the second call", second)
	release()
	holdDone(t, "the second call", second)
}

func TestHoldReleaseTwiceIsSafe(t *testing.T) {
	h, clock, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	stale := call()
	stale()
	stale()
	if r := holdNow(t, "a call after the second release", call); r != nil {
		t.Fatal("a call after the second release went first inside the TTL")
	}
	// A new leader after the TTL is not cleared by the old leader's release.
	clock.set(holdT0.Add(301 * time.Second))
	release := call()
	if release == nil {
		t.Fatal("a call after the TTL did not go first")
	}
	stale()
	next := holdCall(call)
	holdBlocked(t, "a call behind the new leader", next)
	release()
	release()
	holdDone(t, "a call behind the new leader", next)
}

// holdFixedFingerprint returns one fingerprint for every call.
type holdFixedFingerprint struct{ fp *core.Fingerprint }

func (f holdFixedFingerprint) Fingerprint(context.Context, core.PlanInput, *core.Request) *core.Fingerprint {
	return f.fp
}

// holdCountRecord counts the calls it records.
type holdCountRecord struct{ n *atomic.Int32 }

func (r holdCountRecord) Record(core.PlanInput, *core.Fingerprint, *core.Request, int64, core.Attempt) {
	r.n.Add(1)
}

func TestChainRunsHold(t *testing.T) {
	clock := &holdClock{now: holdT0}
	recorded := &atomic.Int32{}
	c := Chain{Fingerprint: holdFixedFingerprint{&core.Fingerprint{Signature: 0x51}}, Source: NoSource{}, Apply: NoApply{},
		Hold: NewHold(clock, slog.New(slog.DiscardHandler)), Record: holdCountRecord{recorded}}
	in := holdInput("p1", 5000, nil)
	plan := func() func(core.Attempt) {
		_, done := c.Plan(context.Background(), in, holdReq(""), &core.RouteHints{})
		return done
	}
	first := plan()
	second := make(chan func(core.Attempt), 1)
	go func() { second <- plan() }()
	select {
	case <-second:
		t.Fatal("the second Plan returned while the first call was in flight")
	case <-time.After(50 * time.Millisecond):
	}
	first(core.Attempt{})
	select {
	case done := <-second:
		done(core.Attempt{})
	case <-time.After(holdQuick):
		t.Fatal("the second Plan did not return after the first call's done")
	}
	if n := recorded.Load(); n != 2 {
		t.Fatalf("recorded %d calls, want 2", n)
	}
}

func TestHoldLeaderOlderThanACallGoesFirstAgain(t *testing.T) {
	h, clock, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	if call() == nil {
		t.Fatal("the first call got no release")
	}
	clock.set(holdT0.Add(holdLeaderMax))
	if r := holdNow(t, "a call 10 minutes after a leader that never ended", call); r == nil {
		t.Fatal("a leader older than any call still held its key")
	}
}

func TestHoldSweepsColdKeys(t *testing.T) {
	h, clock, _ := holdNew()
	h.sweepAt = 3
	in := holdInput("p1", 5000, nil)
	for _, key := range []string{"cold-1", "cold-2"} {
		h.Hold(context.Background(), in, nil, holdReq(key))()
	}
	clock.set(holdT0.Add(holdColdAfter + time.Minute))
	inFlight := h.Hold(context.Background(), in, nil, holdReq("in-flight"))
	if h.Hold(context.Background(), in, nil, holdReq("new")) == nil {
		t.Fatal("a new key did not go first")
	}
	h.mu.Lock()
	inFlightKey, _ := holdKey("p1", nil, holdReq("in-flight"))
	_, kept := h.keys[inFlightKey]
	n, next := len(h.keys), h.sweepAt
	h.mu.Unlock()
	if n != 2 || !kept {
		t.Fatalf("%d keys after the sweep (in flight kept: %v), want the leader in flight and the new key", n, kept)
	}
	if next != holdMaxKeys {
		t.Fatalf("next sweep at %d keys, want %d", next, holdMaxKeys)
	}
	inFlight()
}

func TestHoldKeepsNoRawKey(t *testing.T) {
	h, _, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	const calls, size = 64, 1 << 20
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range calls {
		key := strconv.Itoa(i) + strings.Repeat("x", size)
		h.Hold(context.Background(), in, nil, holdReq(key))()
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	h.mu.Lock()
	n := len(h.keys)
	h.mu.Unlock()
	if n != calls {
		t.Fatalf("%d keys kept, want %d", n, calls)
	}
	// The map keeps a 32-byte digest per key, so 64 keys of 1 MiB leave about nothing behind.
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 8<<20 {
		t.Fatalf("the hold kept %d MiB for %d keys of 1 MiB", grew>>20, calls)
	}
}

func TestHoldWarmKeyStaysWarmWhileUsed(t *testing.T) {
	h, clock, _ := holdNew()
	in := holdInput("p1", 5000, nil)
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	call()()
	clock.set(holdT0.Add(200 * time.Second))
	if r := holdNow(t, "a call 200 s after", call); r != nil {
		t.Fatal("a call inside the TTL went first")
	}
	// 400 s after the leader but 200 s after the last call: the vendor's cache was read and renewed.
	clock.set(holdT0.Add(400 * time.Second))
	if r := holdNow(t, "a call 400 s after", call); r != nil {
		t.Fatal("a call within the TTL of the last call on the key went first")
	}
	clock.set(holdT0.Add(701 * time.Second))
	if r := holdNow(t, "a call 301 s after the last", call); r == nil {
		t.Fatal("a call past the TTL of the last call on the key did not go first")
	}
}

func TestHoldHugeTTL(t *testing.T) {
	h, clock, _ := holdNew()
	// ttl_seconds past what a time.Duration holds in nanoseconds counts as the longest TTL, not a wrapped one.
	in := holdInput("p1", 5000, &core.PromptCacheRules{Mode: core.PromptCacheAuto, TTLSeconds: math.MaxInt64/int(time.Second) + 1})
	call := func() func() { return h.Hold(context.Background(), in, nil, holdReq("k1")) }
	release := holdNow(t, "the first call", call)
	if release == nil {
		t.Fatal("the first call with a huge TTL did not go first")
	}
	second := holdCall(call)
	holdBlocked(t, "the second call", second)
	release()
	holdDone(t, "the second call", second)
	clock.set(holdT0.Add(365 * 24 * time.Hour))
	if r := holdNow(t, "a call a year later", call); r != nil {
		t.Fatal("a call inside a huge TTL went first")
	}
}
