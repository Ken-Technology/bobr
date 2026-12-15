// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/hold"
)

// A tier left with no entry stays in the route, empty, so tier numbers hold: a call's input over max_input_tokens
// leaves one, and so do the billing hold and the budget's hold-back, which wrap the pool. The pool reads the first
// and the last tier with a vendor, so an empty tier changes neither, whichever left it empty.

// fullPair is res's pool members alpha and beta, each with one slot, both taken.
func fullPair(t *testing.T, p *Pool, snap *core.Snapshot, spec core.PoolSpec) (ma, mb *member) {
	t.Helper()
	res := poolRes(spec, alpha(), beta()) // the members are the same whatever tier their entries are in
	ma, mb = memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)
	setMember(p, ma, 1, 1)
	setMember(p, mb, 1, 1)
	return ma, mb
}

// waitAndFree runs res through the pool on inner, wrapped by outer when it is set, waits until the call queues for
// a slot of ma and mb, frees ma's slot, and returns the route the call ran on.
func waitAndFree(t *testing.T, p *Pool, outer func(core.Router) core.Router, snap *core.Snapshot, res *core.Resolved,
	h core.RouteHints, ma, mb *member) []core.Tier {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	inner := &fakeInner{}
	r := p.Wrap(inner)
	if outer != nil {
		r = outer(r)
	}
	done := make(chan error, 1)
	go func() { done <- r.Do(ctx, snap, res, h, okSend, noAttempt) }()
	key := queueKey([]*member{ma, mb})
	for deadline := time.Now().Add(time.Second); queued(p, key) != 1; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) || len(done) > 0 {
			t.Fatal("the call did not queue for a pool slot")
		}
	}
	p.release(ma)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return inner.last().Model.Route
}

// TestPoolQueuesAfterAnEmptyFirstTier: the call's input left tier 0 empty, so the pool tier after it is the one the
// call tries first, and the call waits its queue_ms for a slot there, as on a route that starts with the pool.
func TestPoolQueuesAfterAnEmptyFirstTier(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	spec := core.PoolSpec{Initial: 1, QueueMS: 2000}
	ma, mb := fullPair(t, p, snap, spec)
	res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{
		{}, // the call's input left this tier's entries out
		{Pool: &spec, Vendors: []core.RouteVendor{alpha(), beta()}},
		{Vendors: []core.RouteVendor{{Vendor: "gamma", VendorModel: "m-1"}}},
	}}}
	route := waitAndFree(t, p, nil, snap, res, core.RouteHints{}, ma, mb)
	if len(route) != 3 || len(route[0].Vendors) != 0 || !slices.Equal(vendorsOf(route[1]), []string{"alpha"}) {
		t.Fatalf("route %+v, want tier 0 empty and tier 1 alpha, whose slot freed while the call waited", route)
	}
}

// TestReserveNotKeptForAnEmptyLastTier: the call's input left the last tier empty, so the pool tier is the last with
// a vendor and the route's reserve has nothing to keep time for: the call waits its queue_ms for a slot, as on a route
// of the pool tier alone. A reserve kept for the empty tier, here the whole deadline, would let it wait for none.
func TestReserveNotKeptForAnEmptyLastTier(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	spec := core.PoolSpec{Initial: 1, QueueMS: 2000}
	ma, mb := fullPair(t, p, snap, spec)
	res := poolRes(spec, alpha(), beta())
	res.Model.Route[1] = core.Tier{} // the call's input left gamma out
	route := waitAndFree(t, p, nil, snap, res, core.RouteHints{Reserve: 5 * time.Second}, ma, mb)
	if len(route) != 2 || !slices.Equal(vendorsOf(route[0]), []string{"alpha"}) || len(route[1].Vendors) != 0 {
		t.Fatalf("route %+v, want tier 0 alpha, whose slot freed while the call waited, and tier 1 empty", route)
	}
}

// TestPoolPassesOverATierAHoldEmptied: a billing hold on gamma, the router outside the pool, leaves gamma's tier
// empty. As with a tier max_input_tokens emptied, the call waits its queue_ms on the pool tier when the empty tier is
// first, and keeps no reserve for it when it is last. Before the pool read the first and last tier with a vendor, the
// first case went on at once, and the second capped the wait at the deadline less the reserve.
func TestPoolPassesOverATierAHoldEmptied(t *testing.T) {
	snap := testSnap()
	h := hold.New(hold.Options{}) // no store: the hold lives in memory
	t.Cleanup(func() { h.Close(context.Background()) })
	billing := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 402, Err: &core.VendorError{Kind: core.ErrBilling, HTTPStatus: 402}}
	}
	gammaOnly := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "gamma", VendorModel: "m-1"}}},
	}}}
	if err := h.Wrap(&fakeInner{sends: []string{"gamma"}}).Do(context.Background(), snap, gammaOnly, core.RouteHints{}, billing,
		noAttempt); err != nil {
		t.Fatal(err)
	}

	t.Run("first", func(t *testing.T) {
		p, _, _ := testPool(t)
		spec := core.PoolSpec{Initial: 1, QueueMS: 2000}
		ma, mb := fullPair(t, p, snap, spec)
		res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "gamma", VendorModel: "m-1"}}},
			{Pool: &spec, Vendors: []core.RouteVendor{alpha(), beta()}},
		}}}
		route := waitAndFree(t, p, h.Wrap, snap, res, core.RouteHints{}, ma, mb)
		if len(route) != 2 || len(route[0].Vendors) != 0 || !slices.Equal(vendorsOf(route[1]), []string{"alpha"}) {
			t.Fatalf("route %+v, want tier 0 empty (gamma held) and tier 1 alpha, whose slot freed while the call waited", route)
		}
	})
	t.Run("last", func(t *testing.T) {
		p, _, _ := testPool(t)
		spec := core.PoolSpec{Initial: 1, QueueMS: 2000}
		ma, mb := fullPair(t, p, snap, spec)
		res := poolRes(spec, alpha(), beta()) // then gamma, held
		route := waitAndFree(t, p, h.Wrap, snap, res, core.RouteHints{Reserve: 5 * time.Second}, ma, mb)
		if len(route) != 2 || !slices.Equal(vendorsOf(route[0]), []string{"alpha"}) || len(route[1].Vendors) != 0 {
			t.Fatalf("route %+v, want tier 0 alpha, whose slot freed while the call waited, and tier 1 empty (gamma held)", route)
		}
	})
}
