// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ratelimit

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// newLimiter is a limiter on a fake clock whose waits end at once and are recorded, not slept.
func newLimiter(t *testing.T, nodes []core.NodeInfo) (*Limiter, *fakeClock, *[]time.Duration) {
	t.Helper()
	clk := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var waits []time.Duration
	o := Options{Clock: clk, Node: "n1", After: func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		ch := make(chan time.Time, 1)
		ch <- clk.Now()
		return ch
	}}
	if nodes != nil {
		o.Nodes = fakeNodes(nodes)
	}
	return New(o), clk, &waits
}

type fakeNodes []core.NodeInfo

func (f fakeNodes) LiveNodes(context.Context) ([]core.NodeInfo, error) { return f, nil }

type failingNodes struct{}

func (failingNodes) LiveNodes(context.Context) ([]core.NodeInfo, error) {
	return nil, errors.New("database is down")
}

// snap is a snapshot holding the rate limits given as name to spec JSON.
func snap(t *testing.T, limits map[string]string) *core.Snapshot {
	t.Helper()
	s := &core.Snapshot{Project: "p1", RateLimits: map[string]core.RateLimitSpec{}}
	for name, spec := range limits {
		v, err := core.DecodeSpec(core.KindRateLimit, json.RawMessage(spec))
		if err != nil {
			t.Fatal(err)
		}
		s.RateLimits[name] = v.(*core.RateLimitSpec).Defaults()
	}
	return s
}

func take(l *Limiter, s *core.Snapshot, tenant string) core.RateLimitTake {
	return l.Take(context.Background(), core.RateLimitInput{Project: "p1", Snap: s,
		Call: core.RateLimitCall{Group: "g1", Operation: "o1", Model: "m1", Tenant: tenant}})
}

func refused(t *testing.T, tk core.RateLimitTake) *core.Refusal {
	t.Helper()
	var rf *core.Refusal
	if !errors.As(tk.Err, &rf) || rf.Status != 429 || rf.Code != core.CodeRateLimited || rf.Kind != core.ErrLimited {
		t.Fatalf("take %+v, want a 429 rate_limited refusal", tk)
	}
	if tk.Mark == nil || tk.Mark.Action != core.RateLimitRefused {
		t.Fatalf("take %+v, want a refused mark", tk)
	}
	return rf
}

// A bucket holds rpm requests and refills at rpm a minute; a full one with no wait refuses and says when to retry.
func TestTakeRefillsAtRPM(t *testing.T) {
	l, clk, _ := newLimiter(t, nil)
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":60}`})
	for i := range 60 {
		if tk := take(l, s, "acme"); tk.Err != nil || tk.Mark != nil {
			t.Fatalf("call %d: %+v", i, tk)
		}
	}
	rf := refused(t, take(l, s, "acme"))
	if rf.RetryAfter != time.Second || rf.Message != "rate limit per-tenant is full for tenant=acme (rpm 60)" {
		t.Fatalf("refusal %+v", rf)
	}
	if tk := take(l, s, "globex"); tk.Err != nil {
		t.Fatalf("another tenant: %+v", tk)
	}
	clk.Advance(time.Second)
	if tk := take(l, s, "acme"); tk.Err != nil {
		t.Fatalf("after a second: %+v", tk)
	}
}

// Calls wait in order for a full bucket, each holding its place, up to wait_ms; past it they are refused and take nothing.
func TestTakeWaitsFirstComeFirstServed(t *testing.T) {
	l, _, waits := newLimiter(t, nil)
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":60,"wait_ms":3000}`})
	for range 60 {
		take(l, s, "acme")
	}
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 3 * time.Second} {
		tk := take(l, s, "acme")
		if tk.Err != nil || tk.Waited != want || tk.Mark == nil || tk.Mark.Action != core.RateLimitWaited || tk.Mark.Bucket != "tenant=acme" {
			t.Fatalf("waiting call %d: %+v", i, tk)
		}
	}
	if rf := refused(t, take(l, s, "acme")); rf.RetryAfter != 4*time.Second {
		t.Fatalf("over wait_ms: %+v", rf)
	}
	if len(*waits) != 3 {
		t.Fatalf("waits %v", *waits)
	}
}

// A call may not wait past its own deadline: it is refused at once instead.
func TestTakeKeepsTheDeadline(t *testing.T) {
	l, _, waits := newLimiter(t, nil)
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":1,"wait_ms":120000}`})
	take(l, s, "acme")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tk := l.Take(ctx, core.RateLimitInput{Project: "p1", Snap: s, Call: core.RateLimitCall{Tenant: "acme"}})
	if rf := refused(t, tk); rf.RetryAfter != time.Minute {
		t.Fatalf("refusal %+v", rf)
	}
	if len(*waits) != 0 {
		t.Fatalf("waits %v", *waits)
	}
}

// Every enforce limit must have room; the full one is named and the other keeps its token.
func TestTakeNeedsRoomInEveryLimit(t *testing.T) {
	l, _, _ := newLimiter(t, nil)
	s := snap(t, map[string]string{
		"group-wide": `{"match":{"group":["g1"]},"rpm":1}`,
		"per-tenant": `{"split_by":["tenant"],"rpm":100}`,
	})
	take(l, s, "acme")
	if rf := refused(t, take(l, s, "acme")); rf.Message != "rate limit group-wide is full for all calls (rpm 1)" {
		t.Fatalf("refusal %+v", rf)
	}
	s.RateLimits = map[string]core.RateLimitSpec{"per-tenant": s.RateLimits["per-tenant"]}
	for i := range 99 { // the refused call took nothing from per-tenant: 99 are left
		if tk := take(l, s, "acme"); tk.Err != nil {
			t.Fatalf("call %d: %+v", i, tk)
		}
	}
	refused(t, take(l, s, "acme"))
}

// A call waits for the slowest full limit, as long as the smallest wait_ms of the full ones allows; a limit with
// room does not cut the wait with its own wait_ms.
func TestTakeWaitsForTheSlowestLimit(t *testing.T) {
	l, _, _ := newLimiter(t, nil)
	s := snap(t, map[string]string{
		"per-tenant": `{"split_by":["tenant"],"rpm":60}`,
		"shared":     `{"rpm":2,"wait_ms":40000}`,
		"short":      `{"split_by":["tenant"],"rpm":4,"wait_ms":20000}`,
	})
	take(l, s, "acme")
	take(l, s, "acme")
	tk := take(l, s, "acme") // shared is full for 30 s; per-tenant and short have room
	if tk.Err != nil || tk.Waited != 30*time.Second || tk.Mark == nil || tk.Mark.Name != "shared" || tk.Mark.Action != core.RateLimitWaited {
		t.Fatalf("third call: %+v", tk)
	}
	tk = take(l, s, "acme") // shared would wait 60 s, past its 40 s
	if rf := refused(t, tk); rf.RetryAfter != time.Minute || tk.Mark.Name != "shared" {
		t.Fatalf("fourth call: %+v %+v", rf, tk.Mark)
	}
	s.RateLimits["shared"] = core.RateLimitSpec{RPM: 2, WaitMS: 120000}.Defaults()
	if tk = take(l, s, "acme"); tk.Err != nil || tk.Waited != time.Minute { // short is full after it
		t.Fatalf("fifth call: %+v", tk)
	}
	tk = take(l, s, "acme") // shared would wait 90 s, short 15 s: short's 20 s is the smallest wait_ms of the full ones
	if rf := refused(t, tk); rf.RetryAfter != 90*time.Second || tk.Mark.Name != "shared" {
		t.Fatalf("sixth call: %+v %+v", rf, tk.Mark)
	}
}

// bucket_limits set a tenant's own rate, and 0 does not limit it.
func TestTakeBucketLimits(t *testing.T) {
	l, _, _ := newLimiter(t, nil)
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":1,"bucket_limits":{"big":3,"staff":0}}`})
	for range 3 {
		if tk := take(l, s, "big"); tk.Err != nil {
			t.Fatalf("big: %+v", tk)
		}
	}
	refused(t, take(l, s, "big"))
	for range 50 {
		if tk := take(l, s, "staff"); tk.Err != nil || tk.Mark != nil {
			t.Fatalf("staff: %+v", tk)
		}
	}
}

// An observe limit never waits or refuses; it marks the call it would have held.
func TestTakeObserve(t *testing.T) {
	l, _, waits := newLimiter(t, nil)
	s := snap(t, map[string]string{"trial": `{"split_by":["tenant"],"rpm":1,"wait_ms":5000,"mode":"observe"}`})
	if tk := take(l, s, "acme"); tk.Err != nil || tk.Mark != nil {
		t.Fatalf("first: %+v", tk)
	}
	tk := take(l, s, "acme")
	if tk.Err != nil || tk.Waited != 0 || tk.Mark == nil || tk.Mark.Action != core.RateLimitObserved || tk.Mark.Name != "trial" {
		t.Fatalf("second: %+v", tk)
	}
	if got := core.FormatRateLimitHeader(tk.Mark); got != `name="trial", bucket="tenant=acme", rpm=1, action=observed` {
		t.Fatalf("header %q", got)
	}
	if len(*waits) != 0 {
		t.Fatalf("waits %v", *waits)
	}
}

// Each live process takes its share of a limit; a failed read keeps the last count.
func TestTakeSharesAcrossProcesses(t *testing.T) {
	l, _, _ := newLimiter(t, []core.NodeInfo{{ID: "n1"}, {ID: "n2"}})
	if err := l.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.o.Nodes = failingNodes{}
	if err := l.Refresh(context.Background()); err == nil {
		t.Fatal("a failed read returned no error")
	}
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":60}`})
	for i := range 30 {
		if tk := take(l, s, "acme"); tk.Err != nil {
			t.Fatalf("call %d: %+v", i, tk)
		}
	}
	if rf := refused(t, take(l, s, "acme")); rf.RetryAfter != 2*time.Second {
		t.Fatalf("refusal %+v", rf)
	}
}

// The one job reads the live processes every 10 seconds in every process.
func TestJobs(t *testing.T) {
	l, _, _ := newLimiter(t, []core.NodeInfo{{ID: "n1"}, {ID: "n2"}})
	jobs := l.Jobs()
	if len(jobs) != 1 || jobs[0].Name != "ratelimit.live" || jobs[0].Every != 10*time.Second || !jobs[0].PerProcess {
		t.Fatalf("Jobs() = %+v", jobs)
	}
	if err := jobs[0].Run(context.Background(), nil); err != nil || l.live != 2 {
		t.Fatalf("a round: %v, live %d", err, l.live)
	}
}

// A process the heartbeat does not list yet counts itself.
func TestRefreshCountsItself(t *testing.T) {
	l, _, _ := newLimiter(t, []core.NodeInfo{{ID: "n2"}, {ID: "n3"}})
	if err := l.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l.live != 3 {
		t.Fatalf("live %d, want 3", l.live)
	}
}

// Refresh drops the buckets that have refilled, and keeps one that calls still wait on.
func TestRefreshDropsFullBuckets(t *testing.T) {
	l, clk, _ := newLimiter(t, nil)
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":60,"wait_ms":5000}`})
	take(l, s, "acme")
	for range 62 {
		take(l, s, "globex")
	}
	clk.Advance(time.Second)
	if err := l.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(l.buckets) != 1 {
		t.Fatalf("buckets %v, want only globex's", l.buckets)
	}
}

// A call whose context ends while it waits gives its place back.
func TestTakeCanceledGivesBack(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	never := make(chan time.Time)
	l := New(Options{Clock: clk, After: func(time.Duration) <-chan time.Time { return never }})
	s := snap(t, map[string]string{"per-tenant": `{"split_by":["tenant"],"rpm":60,"wait_ms":5000}`})
	for range 60 {
		take(l, s, "acme")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tk := l.Take(ctx, core.RateLimitInput{Project: "p1", Snap: s, Call: core.RateLimitCall{Tenant: "acme"}})
	var ve *core.VendorError
	if !errors.As(tk.Err, &ve) || ve.Kind != core.ErrCanceled {
		t.Fatalf("canceled: %+v", tk)
	}
	l.o.After = func(d time.Duration) <-chan time.Time { ch := make(chan time.Time, 1); ch <- clk.Now(); return ch }
	if tk := take(l, s, "acme"); tk.Waited != time.Second {
		t.Fatalf("after the cancel the next call waits %s, want 1s", tk.Waited)
	}
}

// A snapshot with no rate limits takes nothing.
func TestTakeNoLimits(t *testing.T) {
	l, _, _ := newLimiter(t, nil)
	if tk := l.Take(context.Background(), core.RateLimitInput{Project: "p1"}); tk.Err != nil || tk.Mark != nil || tk.Waited != 0 {
		t.Fatalf("nil snapshot: %+v", tk)
	}
	if tk := take(l, &core.Snapshot{}, "acme"); tk.Err != nil || tk.Mark != nil || tk.Waited != 0 {
		t.Fatalf("no limits: %+v", tk)
	}
}

// entry is the bucket of tenant acme of rate limit at entry "e" at rpm.
func entry(rpm int) core.EntryBucket {
	return core.EntryBucket{Project: "p1", Limit: "e", Bucket: "tenant=acme", RPM: rpm}
}

// A rate limit at entry: Room takes nothing, TakeTry takes a whole request or none and never waits, give puts one
// back once, and the bucket refills at its rate.
func TestEntryBucket(t *testing.T) {
	l, clk, waits := newLimiter(t, nil)
	b := entry(2)
	for range 3 {
		if w := l.Room(b); w != 0 {
			t.Fatalf("Room %v on a full bucket", w)
		}
	}
	give1, w1 := l.TakeTry(b)
	_, w2 := l.TakeTry(b)
	give3, w3 := l.TakeTry(b)
	if give1 == nil || w1 != 0 || w2 != 0 || give3 != nil || w3 != 30*time.Second {
		t.Fatalf("takes: %v %v, then %v after %v; want two, then none for 30s", give1 != nil, w1, give3 != nil, w3)
	}
	if w := l.Room(b); w != 30*time.Second {
		t.Fatalf("Room %v on an empty bucket, want 30s", w)
	}
	give1()
	give1() // once only
	if give, _ := l.TakeTry(b); give == nil {
		t.Fatal("the request given back was not there")
	}
	if give, w := l.TakeTry(b); give != nil || w != 30*time.Second {
		t.Fatalf("a request given back twice: %v %v", give != nil, w)
	}
	clk.Advance(30 * time.Second)
	if give, _ := l.TakeTry(b); give == nil {
		t.Fatal("no request after 30 s at 2 a minute")
	}
	if other := (core.EntryBucket{Project: "p1", Limit: "e", Bucket: "tenant=globex", RPM: 2}); l.Room(other) != 0 {
		t.Fatal("another tenant's bucket is full")
	}
	if len(*waits) != 0 {
		t.Fatalf("a try waited: %v", *waits)
	}
}

// Many tries at once at one bucket: exactly its size go through.
func TestEntryBucketConcurrent(t *testing.T) {
	l, _, _ := newLimiter(t, nil)
	var mu sync.Mutex
	var wg sync.WaitGroup
	got := 0
	for range 50 {
		wg.Go(func() {
			if give, _ := l.TakeTry(entry(7)); give != nil {
				mu.Lock()
				got++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if got != 7 {
		t.Fatalf("%d tries went through, want 7", got)
	}
}

// Each process takes its share of a rate limit at entry, as of a limit at call: with two live processes, two limiters
// on the same clock let through rpm in all, half each.
func TestEntryBucketShare(t *testing.T) {
	nodes := []core.NodeInfo{{ID: "n1"}, {ID: "n2"}}
	l1, _, _ := newLimiter(t, nodes)
	l2, _, _ := newLimiter(t, nodes)
	for _, l := range []*Limiter{l1, l2} {
		if err := l.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	got := 0
	for range 10 {
		for _, l := range []*Limiter{l1, l2} {
			if give, _ := l.TakeTry(entry(6)); give != nil {
				got++
			}
		}
	}
	if got != 6 {
		t.Fatalf("%d tries went through two processes, want 6", got)
	}
	if w := l1.Room(entry(6)); w != 20*time.Second {
		t.Fatalf("Room %v, want 20s: one request of 3 a minute in this process", w)
	}
}

// Take, the call-level step, never counts a rate limit at entry, and TakeTry's buckets are apart from a limit at
// call's of the same bucket.
func TestTakeSkipsEntryLimits(t *testing.T) {
	l, _, _ := newLimiter(t, nil)
	s := snap(t, map[string]string{"e": `{"split_by":["tenant"],"rpm":1,"at":"entry"}`})
	for range 3 {
		if tk := take(l, s, "acme"); tk.Err != nil || tk.Mark != nil {
			t.Fatalf("take %+v, want nothing counted", tk)
		}
	}
	if give, _ := l.TakeTry(entry(1)); give == nil {
		t.Fatal("Take spent the entry bucket")
	}
}
