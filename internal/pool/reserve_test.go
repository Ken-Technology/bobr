// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/route"
)

// TestReserveEndsTheQueueWait: a call whose route keeps a reserve for its last tier waits for a pool slot no later
// than the reserve starts, however long queue_ms is: the wait would only eat the last tier's time.
func TestReserveEndsTheQueueWait(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 2000}, alpha(), beta())
	setMember(p, memberOf(p, snap, res, 0), 1, 1)
	setMember(p, memberOf(p, snap, res, 1), 1, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := p.Wrap(&fakeInner{}).Do(ctx, snap, res, core.RouteHints{Reserve: 4950 * time.Millisecond}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("waited %v for a slot, past the reserve", waited)
	}
}

// TestNoRescueAfterAReserveSkip: a member the route's reserve skipped (reported, never sent) counts as tried, so
// the call does not run again only to skip it again and send the last tier twice.
func TestNoRescueAfterAReserveSkip(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	runs := 0
	inner := innerFunc(func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		runs++
		tg, _ := findTarget(snap, run, "alpha")
		onAttempt(send(ctx, tg))
		tg, _ = findTarget(snap, run, "beta")
		onAttempt(core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrTimeout, Reserve: true}})
		tg, _ = findTarget(snap, run, "gamma")
		att := send(ctx, tg)
		onAttempt(att)
		return att.Err
	})
	serverErr := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 500, Err: &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}}
	}
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, serverErr, noAttempt); err == nil {
		t.Fatal("Do = nil, want the run's error")
	}
	if runs != 1 {
		t.Errorf("%d runs, want 1", runs)
	}
}

// TestReserveNoRescueForAFullMember, on the real route engine and gate: beta is full, so the run holds alpha only.
// The reserve cuts alpha and gamma, the last tier, answers 500. beta was never sent to, but past the cut a run
// again would only skip alpha and beta and send gamma a second time: the call does not run again.
func TestReserveNoRescueForAFullMember(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	setMember(p, memberOf(p, snap, res, 1), 1, 1) // beta is full
	r := p.Wrap(route.New(gate.New(wallClock{}, nil, gate.Options{})))
	var mu sync.Mutex
	sends := map[string]int{}
	send := func(ctx context.Context, tg core.Target) core.Attempt {
		mu.Lock()
		sends[tg.Vendor]++
		mu.Unlock()
		if tg.Vendor == "alpha" {
			<-ctx.Done() // slower than the reserve's cut
			return core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}}
		}
		return core.Attempt{Target: tg, HTTPStatus: 500, Err: &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}}
	}
	var reported []string
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := r.Do(ctx, snap, res, core.RouteHints{Reserve: 1800 * time.Millisecond}, send, func(a core.Attempt) {
		reported = append(reported, a.Target.Vendor)
	})
	if err == nil {
		t.Fatal("Do = nil, want gamma's 500")
	}
	mu.Lock()
	defer mu.Unlock()
	if !maps.Equal(sends, map[string]int{"alpha": 1, "gamma": 1}) || !slices.Equal(reported, []string{"alpha", "gamma"}) {
		t.Fatalf("sends %v, reported %v; want alpha and gamma once each", sends, reported)
	}
}

// TestBeforeLast: the members of pool tiers before the route's last tier, each once, less a member of a pool that
// is the last tier, which a run again could still send to.
func TestBeforeLast(t *testing.T) {
	a, b, c := &member{key: "a"}, &member{key: "b"}, &member{key: "c"}
	rv := []core.RouteVendor{{Vendor: "v"}}
	rt := []core.Tier{{Vendors: rv}, {Vendors: rv}, {Vendors: rv}, {}}
	if got := beforeLast(rt, [][]*member{{a, b}, {b}, {b, c}, nil}); !slices.Equal(got, []*member{a}) {
		t.Errorf("last tier a pool: %v", got)
	}
	if got := beforeLast(rt, [][]*member{{a, b}, nil, nil, nil}); !slices.Equal(got, []*member{a, b}) {
		t.Errorf("last tier no pool: %v", got)
	}
	if got := beforeLast(rt[:1], [][]*member{{a, b}}); len(got) != 0 {
		t.Errorf("one tier: %v", got)
	}
}
