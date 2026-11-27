// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// testFlights is a waiter with limit on a fake clock.
func testFlights(limit time.Duration) (*flights, *fakeClock) {
	clock := &fakeClock{now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	return newFlights(limit, clock.Now), clock
}

// waited is what one wait func answered.
type waited struct {
	e        *Entry
	timedOut bool
}

// waitAsync runs wait under ctx in a goroutine and returns the channel its answer arrives on.
func waitAsync(ctx context.Context, wait func(context.Context) (*Entry, bool)) <-chan waited {
	ch := make(chan waited, 1)
	go func() {
		e, timedOut := wait(ctx)
		ch <- waited{e, timedOut}
	}()
	return ch
}

// within returns the answer on ch, or fails the test after d.
func within(t *testing.T, ch <-chan waited, d time.Duration) waited {
	t.Helper()
	select {
	case w := <-ch:
		return w
	case <-time.After(d):
		t.Fatalf("no answer within %v", d)
		return waited{}
	}
}

// blocked fails the test when ch answers within d.
func blocked(t *testing.T, ch <-chan waited, d time.Duration) {
	t.Helper()
	select {
	case w := <-ch:
		t.Fatalf("the wait answered %+v, want it still waiting", w)
	case <-time.After(d):
	}
}

// mustJoin joins key as callID and wants a wait func.
func mustJoin(t *testing.T, f *flights, key, callID string) func(context.Context) (*Entry, bool) {
	t.Helper()
	wait := f.Join(key, callID)
	if wait == nil {
		t.Fatalf("Join(%q, %q) leads, want a wait func", key, callID)
	}
	return wait
}

// leader is the call id leading key, "" for none.
func (f *flights) leader(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fl := f.m[key]; fl != nil {
		return fl.leader
	}
	return ""
}

func TestFlightFirstLeads(t *testing.T) {
	f, _ := testFlights(0)
	if f.limit != DefaultWaitLimit {
		t.Errorf("limit %v, want %v", f.limit, DefaultWaitLimit)
	}
	if f.Join("k", "c1") != nil {
		t.Fatal("the first call on k does not lead")
	}
	mustJoin(t, f, "k", "c2")
	if f.Join("j", "c3") != nil {
		t.Fatal("the first call on another key does not lead")
	}
	if f.leader("k") != "c1" || f.leader("j") != "c3" {
		t.Errorf("leaders %q and %q, want c1 and c3", f.leader("k"), f.leader("j"))
	}
}

func TestFlightDoneWakesWaiters(t *testing.T) {
	f, _ := testFlights(0)
	f.Join("k", "c1")
	var waits []<-chan waited
	for _, id := range []string{"c2", "c3", "c4"} {
		waits = append(waits, waitAsync(context.Background(), mustJoin(t, f, "k", id)))
	}
	e := &Entry{SourceCallID: "c1"}
	f.Done("k", "c1", e)
	for i, ch := range waits {
		if w := within(t, ch, 2*time.Second); w.e != e || w.timedOut {
			t.Errorf("waiter %d: %+v, want the leader's entry", i, w)
		}
	}
	if f.Join("k", "c5") != nil {
		t.Error("the flight is still there after its leader's Done")
	}
}

func TestFlightLeaderStoredNothing(t *testing.T) {
	f, _ := testFlights(0)
	f.Join("k", "c1")
	a := waitAsync(context.Background(), mustJoin(t, f, "k", "c2"))
	b := waitAsync(context.Background(), mustJoin(t, f, "k", "c3"))
	f.Done("k", "c1", nil)
	for _, ch := range []<-chan waited{a, b} {
		if w := within(t, ch, 2*time.Second); w.e != nil || w.timedOut {
			t.Errorf("waiter: %+v, want nil, false", w)
		}
	}
}

func TestFlightDoneByOtherCall(t *testing.T) {
	f, _ := testFlights(0)
	f.Join("k", "c1")
	wait := mustJoin(t, f, "k", "c2")
	f.Done("k", "c2", &Entry{SourceCallID: "c2"})
	f.Done("j", "c1", &Entry{}) // no flight on j
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if e, timedOut := wait(ctx); e != nil || !timedOut {
		t.Fatalf("wait after a waiter's Done: %v %v, want nil, true", e, timedOut)
	}
	if f.leader("k") != "c1" {
		t.Errorf("k is led by %q, want c1", f.leader("k"))
	}
	e := &Entry{SourceCallID: "c1"}
	ch := waitAsync(context.Background(), wait)
	f.Done("k", "c1", e)
	if w := within(t, ch, 2*time.Second); w.e != e || w.timedOut {
		t.Errorf("after the leader's Done: %+v", w)
	}
}

func TestFlightTimesOut(t *testing.T) {
	f, _ := testFlights(50 * time.Millisecond)
	f.Join("k", "c1")
	wait := mustJoin(t, f, "k", "c2")
	start := time.Now()
	w := within(t, waitAsync(context.Background(), wait), 2*time.Second)
	if w.e != nil || !w.timedOut {
		t.Fatalf("wait: %+v, want nil, true", w)
	}
	if d := time.Since(start); d < 40*time.Millisecond {
		t.Errorf("the wait gave up after %v, before the limit of 50ms", d)
	}
}

func TestFlightContextEnds(t *testing.T) {
	f, _ := testFlights(0)
	f.Join("k", "c1")
	wait := mustJoin(t, f, "k", "c2")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	defer cancel()
	if w := within(t, waitAsync(ctx, wait), 2*time.Second); w.e != nil || !w.timedOut {
		t.Fatalf("wait: %+v, want nil, true", w)
	}
}

func TestFlightAbandoned(t *testing.T) {
	f, clock := testFlights(time.Second)
	f.Join("k", "c1")
	old := mustJoin(t, f, "k", "c2")
	clock.Add(999 * time.Millisecond)
	mustJoin(t, f, "k", "c3") // still within the limit
	clock.Add(2 * time.Millisecond)

	// Past the limit, a waiter of the old flight gives up at once, and the next call leads a new flight.
	if w := within(t, waitAsync(context.Background(), old), 2*time.Second); w.e != nil || !w.timedOut {
		t.Errorf("a wait on the abandoned flight: %+v, want nil, true", w)
	}
	if f.Join("k", "c9") != nil {
		t.Fatal("a call after the limit does not lead")
	}
	waiter := waitAsync(context.Background(), mustJoin(t, f, "k", "c10"))

	// The old leader's late Done does nothing to the new flight.
	f.Done("k", "c1", &Entry{SourceCallID: "c1"})
	if f.leader("k") != "c9" {
		t.Fatalf("k is led by %q, want c9", f.leader("k"))
	}
	blocked(t, waiter, 20*time.Millisecond)
	e := &Entry{SourceCallID: "c9"}
	f.Done("k", "c9", e)
	if w := within(t, waiter, 2*time.Second); w.e != e || w.timedOut {
		t.Errorf("the new flight's waiter: %+v", w)
	}
}

// TestFlightClockSetBack: a clock that reads before the flight started does not stretch a wait past the limit.
func TestFlightClockSetBack(t *testing.T) {
	f, clock := testFlights(50 * time.Millisecond)
	f.Join("k", "c1")
	wait := mustJoin(t, f, "k", "c2")
	clock.Add(-time.Hour)
	if w := within(t, waitAsync(context.Background(), wait), 2*time.Second); w.e != nil || !w.timedOut {
		t.Fatalf("wait: %+v, want nil, true", w)
	}
}

// TestSingleFlightClock: the cache's flights age on a clock with a monotonic reading, not the cache's clock.
func TestSingleFlightClock(t *testing.T) {
	h := newHarness(t, nil, WithSingleFlight(0))
	if s := h.c.waiter.(*flights).now().String(); !strings.Contains(s, "m=") {
		t.Fatalf("the flights' clock reads %s, with no monotonic reading", s)
	}
}

// TestFlightSweep: once sweepFlights flights are open, the next leader drops those past the limit, keeps the
// others, and the sweep after that waits for twice the flights left.
func TestFlightSweep(t *testing.T) {
	f, clock := testFlights(time.Second)
	for i := range sweepFlights - 1 {
		f.Join("old"+strconv.Itoa(i), "c") // leaders that never reach Done
	}
	clock.Add(time.Second)
	f.Join("live", "c1")
	if len(f.m) != sweepFlights {
		t.Fatalf("%d flights before the sweep, want %d", len(f.m), sweepFlights)
	}
	f.Join("new", "c2")
	if len(f.m) != 2 || f.leader("live") != "c1" || f.leader("new") != "c2" {
		t.Fatalf("%d flights after the sweep, leaders %q and %q; want live and new only", len(f.m), f.leader("live"), f.leader("new"))
	}
	if f.sweepAt != sweepFlights {
		t.Errorf("next sweep at %d, want %d", f.sweepAt, sweepFlights)
	}

	// The sweep at sweepFlights flights within the limit drops none, so the next one waits for twice as many.
	for i := range sweepFlights {
		f.Join("busy"+strconv.Itoa(i), "c")
	}
	if len(f.m) != sweepFlights+2 || f.sweepAt != 2*sweepFlights {
		t.Errorf("%d flights, next sweep at %d; want %d and %d", len(f.m), f.sweepAt, sweepFlights+2, 2*sweepFlights)
	}
}

// lookupAsync runs a lookup of q in a goroutine and returns the channel its answer arrives on.
func (h *harness) lookupAsync(q core.CacheQuery) <-chan core.CacheLookup {
	ch := make(chan core.CacheLookup, 1)
	go func() { ch <- h.c.Lookup(context.Background(), q) }()
	return ch
}

// lookupWithin returns the answer on ch, or fails the test after d.
func lookupWithin(t *testing.T, ch <-chan core.CacheLookup, d time.Duration) core.CacheLookup {
	t.Helper()
	select {
	case l := <-ch:
		return l
	case <-time.After(d):
		t.Fatalf("no lookup answer within %v", d)
		return core.CacheLookup{}
	}
}

// lookupBlocked fails the test when ch answers within d.
func lookupBlocked(t *testing.T, ch <-chan core.CacheLookup, d time.Duration) {
	t.Helper()
	select {
	case l := <-ch:
		t.Fatalf("the lookup answered %+v, want it still waiting", l)
	case <-time.After(d):
	}
}

func TestLookupWaitsForLeader(t *testing.T) {
	h := newHarness(t, nil, WithSingleFlight(0))
	release := h.blockPuts() // the store does not have the leader's answer while the waiter wakes
	defer release()
	a := cacheQuery("Say hi to Ana")
	la := h.wantMiss(t, a, ReasonNotFound)
	b := again(a)
	ch := h.lookupAsync(b)
	lookupBlocked(t, ch, 50*time.Millisecond)

	gets := h.st.getCount()
	h.c.Fill(a, la, textAnswer("Hi Ana"), rowOf(a))
	l := lookupWithin(t, ch, 2*time.Second)
	if l.Status != core.CacheHit || l.Reason != "" || l.Response == nil || len(l.Response.Content) != 1 ||
		l.Response.Content[0].Text != "Hi Ana" {
		t.Fatalf("the waiter's lookup: %+v, want a hit with Hi Ana", l)
	}
	if l.SourceCallID != a.CallID || l.SavedUSD != 0.000022 || !l.StoredAt.Equal(h.clock.Now()) {
		t.Errorf("hit: source %s saved %v stored %v; want %s, 0.000022, %v", l.SourceCallID, l.SavedUSD, l.StoredAt, a.CallID, h.clock.Now())
	}
	if h.st.getCount() != gets {
		t.Error("the waiter read the store after its leader's Done")
	}
	// The hit is the waiter's own copy: changing it does not change what the next call is served.
	l.Response.Content[0].Text = "changed"
	h.wantHit(t, again(a), "Hi Ana")
}

func TestLookupLeaderFailed(t *testing.T) {
	h := newHarness(t, nil, WithSingleFlight(0))
	a := cacheQuery("Say hi to Ana")
	la := h.wantMiss(t, a, ReasonNotFound)
	ch := h.lookupAsync(again(a))
	lookupBlocked(t, ch, 50*time.Millisecond)
	h.c.Fill(a, la, nil, rowOf(a))
	if l := lookupWithin(t, ch, 2*time.Second); l.Status != core.CacheMiss || l.Reason != ReasonNotFound || l.Key != la.Key {
		t.Fatalf("the waiter's lookup: %+v, want a miss not_found under the leader's key", l)
	}
}

func TestLookupWaitTimeout(t *testing.T) {
	h := newHarness(t, nil, WithSingleFlight(50*time.Millisecond))
	a := cacheQuery("Say hi to Ana")
	la := h.wantMiss(t, a, ReasonNotFound)
	start := time.Now()
	l := lookupWithin(t, h.lookupAsync(again(a)), 2*time.Second)
	if l.Status != core.CacheMiss || l.Reason != ReasonWaitTimeout || l.Key != la.Key {
		t.Fatalf("the waiter's lookup: %+v, want a miss wait_timeout under the leader's key", l)
	}
	if d := time.Since(start); d < 40*time.Millisecond {
		t.Errorf("the waiter gave up after %v, before the limit of 50ms", d)
	}
}

func TestStreamNeverWaits(t *testing.T) {
	h := newHarness(t, nil, WithSingleFlight(0))
	a := cacheQuery("Say hi to Ana")
	la := h.wantMiss(t, a, ReasonNotFound)
	stream := again(a)
	stream.Request.Stream = true
	if l := lookupWithin(t, h.lookupAsync(stream), time.Second); l.Status != core.CacheMiss || l.Reason != ReasonNotFound {
		t.Fatalf("the streamed lookup: %+v, want a miss not_found at once", l)
	}
	h.c.Fill(a, la, textAnswer("Hi Ana"), rowOf(a))
}

func TestRefreshNeverWaits(t *testing.T) {
	h := newHarness(t, nil, WithSingleFlight(0))
	a := cacheQuery("Say hi to Ana")
	la := h.wantMiss(t, a, ReasonNotFound)
	b := h.lookupAsync(again(a))
	lookupBlocked(t, b, 50*time.Millisecond) // b waits for a

	refresh := again(a)
	refresh.Control.NoCache = true
	lr := lookupWithin(t, h.lookupAsync(refresh), time.Second)
	if lr.Status != core.CacheRefresh || lr.Key != la.Key {
		t.Fatalf("the refresh lookup: %+v, want a refresh at once under the leader's key", lr)
	}
	h.c.Fill(refresh, lr, textAnswer("Hello again"), rowOf(refresh))
	lookupBlocked(t, b, 50*time.Millisecond)
	if f := h.c.waiter.(*flights); f.leader(la.Key) != a.CallID {
		t.Fatalf("the key is led by %q, want the first call", f.leader(la.Key))
	}

	h.c.Fill(a, la, textAnswer("Hi Ana"), rowOf(a))
	if l := lookupWithin(t, b, 2*time.Second); l.Status != core.CacheHit || l.SourceCallID != a.CallID || l.Response.Content[0].Text != "Hi Ana" {
		t.Fatalf("the waiter's lookup: %+v, want a hit from the leader", l)
	}
}
