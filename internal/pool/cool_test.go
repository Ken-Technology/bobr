// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/route"
)

// limitVendor is a vendor in front of the pool, as the fake vendor's -max-inflight runs it: a try that
// would make more than max in flight answers a 429 asking to wait retry, the rest answer 200 after delay.
// The first `first` tries answer the 429 whatever is in flight.
type limitVendor struct {
	max          int
	first        int
	delay, retry time.Duration

	mu                      sync.Mutex
	inFlight, seen, limited int
}

func (v *limitVendor) send(ctx context.Context, t core.Target) core.Attempt {
	v.mu.Lock()
	v.seen++
	if v.seen <= v.first || (v.max > 0 && v.inFlight >= v.max) {
		v.limited++
		v.mu.Unlock()
		return tooMany(t, v.retry)
	}
	v.inFlight++
	v.mu.Unlock()
	select {
	case <-time.After(v.delay):
	case <-ctx.Done():
	}
	v.mu.Lock()
	v.inFlight--
	v.mu.Unlock()
	return core.Attempt{Target: t, HTTPStatus: 200}
}

func (v *limitVendor) counts() (seen, limited int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.seen, v.limited
}

// gatedPool is a pool on the wall clock around the real route engine and gate, as bobr serve wires them,
// and model m-pooled with one tier: a pool of alpha alone, so nothing past the pool can serve a call.
func gatedPool(spec core.PoolSpec) (core.Router, *Pool, *core.Resolved) {
	p := New(Options{Box: &countingBox{}, Node: "n-self"})
	eng := route.New(gate.New(wallClock{}, nil, gate.Options{}))
	res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{
		{Pool: &spec, Vendors: []core.RouteVendor{alpha()}},
	}}}
	return p.Wrap(eng), p, res
}

// calls runs n calls of res on r at once, and answers each one's error.
func calls(r core.Router, res *core.Resolved, n int, send core.Send) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			errs[i] = r.Do(context.Background(), testSnap(), res, core.RouteHints{}, send, noAttempt)
		})
	}
	wg.Wait()
	return errs
}

// A pool of one member whose vendor answered one 429 holds the calls that come while it cools down, and
// serves them all once it is over, inside queue_ms: none goes on to the gate's open circuit.
func TestCallsQueueThroughACoolDown(t *testing.T) {
	r, _, res := gatedPool(core.PoolSpec{Initial: 4, Min: 1, QueueMS: 2000})
	v := &limitVendor{first: 1, delay: 20 * time.Millisecond, retry: 300 * time.Millisecond}

	start := time.Now()
	first := make(chan error, 1)
	go func() { first <- r.Do(context.Background(), testSnap(), res, core.RouteHints{}, v.send, noAttempt) }()
	waitFor(t, "the vendor's 429", func() bool { _, limited := v.counts(); return limited == 1 })
	errs := append(calls(r, res, 20, v.send), <-first)
	took := time.Since(start)
	failed := 0
	for _, err := range errs {
		if err != nil {
			if failed++; failed == 1 {
				t.Errorf("a call failed: %v", err)
			}
		}
	}
	if failed > 0 {
		t.Errorf("%d of 21 calls failed, want none", failed)
	}
	if took > 2*time.Second {
		t.Errorf("the calls took %v, want them inside queue_ms (2 s)", took)
	}
	if seen, _ := v.counts(); seen != 22 {
		t.Errorf("the vendor saw %d tries, want 22: the 429, then one per call", seen)
	}
}

// A call whose only pool member answers a 429 runs again when the cool-down ends inside its queue_ms and
// its deadline, and answers the 429 at once when it does not.
func TestAVendor429IsAbsorbed(t *testing.T) {
	do := func(spec core.PoolSpec, v *limitVendor, timeout time.Duration) (error, time.Duration) {
		t.Helper()
		r, _, res := gatedPool(spec)
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		start := time.Now()
		err := r.Do(ctx, testSnap(), res, core.RouteHints{}, v.send, noAttempt)
		return err, time.Since(start)
	}
	isRateLimit := func(err error) bool {
		e, ok := err.(*core.VendorError)
		return ok && e.Kind == core.ErrRateLimit
	}

	// The cool-down of 100 ms ends inside queue_ms: the call waits for it and succeeds.
	v := &limitVendor{first: 1, retry: 100 * time.Millisecond}
	if err, took := do(core.PoolSpec{Initial: 4, QueueMS: 2000}, v, time.Minute); err != nil || took < 90*time.Millisecond {
		t.Errorf("Do = %v after %v, want a success after the 100 ms cool-down", err, took)
	}
	if seen, _ := v.counts(); seen != 2 {
		t.Errorf("the vendor saw %d tries, want the 429 and the success", seen)
	}

	// A cool-down of 5 s passes queue_ms, or the call's deadline: the call answers the 429 at once.
	for _, c := range []struct {
		name    string
		queueMS int
		timeout time.Duration
	}{{"queue_ms", 500, time.Minute}, {"deadline", 30000, time.Second}} {
		v := &limitVendor{first: 1, retry: 5 * time.Second}
		if err, took := do(core.PoolSpec{Initial: 4, QueueMS: c.queueMS}, v, c.timeout); !isRateLimit(err) || took > 400*time.Millisecond {
			t.Errorf("%s: Do = %v after %v, want the vendor's 429 at once", c.name, err, took)
		}
		if seen, _ := v.counts(); seen != 1 {
			t.Errorf("%s: the vendor saw %d tries, want the 429 alone", c.name, seen)
		}
	}
}

// A call that comes while every member cools down, and whose deadline or queue_ms ends before the cool-down
// does, goes on at once to the gate's open circuit instead of waiting for nothing.
func TestACoolDownPastTheCallsWaitIsNotWaitedFor(t *testing.T) {
	for _, c := range []struct {
		name    string
		queueMS int
		timeout time.Duration
	}{{"deadline", 600000, time.Second}, {"queue_ms", 500, time.Minute}} {
		r, _, res := gatedPool(core.PoolSpec{Initial: 4, QueueMS: c.queueMS})
		v := &limitVendor{first: 1, retry: 5 * time.Second}
		// The vendor's 429 cools the member, and opens the gate's circuit, for 5 s: past the first call's deadline.
		first, cancelFirst := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := r.Do(first, testSnap(), res, core.RouteHints{}, v.send, noAttempt)
		cancelFirst()
		if e, ok := err.(*core.VendorError); !ok || e.Kind != core.ErrRateLimit {
			t.Fatalf("%s: the first call answered %v, want the vendor's 429", c.name, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
		start := time.Now()
		err = r.Do(ctx, testSnap(), res, core.RouteHints{}, v.send, noAttempt)
		took := time.Since(start)
		cancel()
		if e, ok := err.(*core.VendorError); !ok || e.Kind != core.ErrCircuitOpen || took > 300*time.Millisecond {
			t.Errorf("%s: Do = %v after %v, want the open circuit at once", c.name, err, took)
		}
		if seen, _ := v.counts(); seen != 1 {
			t.Errorf("%s: the vendor saw %d tries, want the 429 alone", c.name, seen)
		}
	}
}

type callName struct{}

// A call whose vendor answered a 429 waits for the cool-down at the front of the queue: it held a slot
// before the call queued behind it, so it goes first.
func TestARunAfterA429KeepsItsTurn(t *testing.T) {
	p, clk, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 5000}, alpha())
	ma := memberOf(p, snap, res, 0)
	key := queueKey([]*member{ma})

	// a's first try waits for the test, then answers a 429 asking to wait a second; every other try succeeds.
	answer := make(chan struct{})
	var mu sync.Mutex
	var order []string
	send := func(ctx context.Context, tg core.Target) core.Attempt {
		name := ctx.Value(callName{}).(string)
		mu.Lock()
		order = append(order, name)
		n := len(order)
		mu.Unlock()
		if n == 1 {
			<-answer
			return tooMany(tg, time.Second)
		}
		return core.Attempt{Target: tg, HTTPStatus: 200}
	}
	var runs [][]string
	var runsMu sync.Mutex
	inner := innerFunc(func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		runsMu.Lock()
		defer runsMu.Unlock()
		return sendFirst(&runs)(ctx, snap, run, send, onAttempt)
	})
	done := make(chan string, 2)
	call := func(name string) {
		ctx := context.WithValue(context.Background(), callName{}, name)
		if err := p.Wrap(inner).Do(ctx, snap, res, core.RouteHints{}, send, noAttempt); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		done <- name
	}
	go call("a")
	waitFor(t, "a's first try", func() bool { mu.Lock(); defer mu.Unlock(); return len(order) == 1 })
	go call("b")
	waitFor(t, "b to queue", func() bool { return queued(p, key) == 1 })

	// The 429: a waits again, in front of b.
	close(answer)
	waitFor(t, "a to queue again", func() bool { return queued(p, key) == 2 })
	clk.Advance(time.Second)
	p.locked(func() { p.wakeMemberLocked(ma) })
	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the calls did not end")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"a", "a", "b"}; !slices.Equal(order, want) {
		t.Errorf("tries = %v, want %v: a's second try goes before b's", order, want)
	}
}
