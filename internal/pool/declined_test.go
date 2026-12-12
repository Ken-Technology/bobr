// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// shutGate lets every target through until shut is set, then refuses each one as limited, before any send.
type shutGate struct{ shut *atomic.Bool }

func (g shutGate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	if g.shut.Load() {
		return nil, &core.VendorError{Kind: core.ErrLimited, Message: "bobr: concurrency limit"}
	}
	return func(core.Usage, *core.VendorError) {}, nil
}

// TestDeclinedWithASpilledMember, on the real route engine under route.Rule as the server wires it: the route is a
// pool of alpha and beta, alpha is full, so the first run's copy holds beta alone, which declines a field the caller
// set. The call's error keeps Declined (the caller gets 400 bad_request) only when alpha declines too:
//   - the call's time runs out during beta's try: the call does not run again, and alpha, left out as full, might
//     serve it on a retry, so Declined is dropped;
//   - the call runs again as configured and alpha declines too: Declined is kept;
//   - the call runs again as configured and the gate refuses both before any send: the pool answers the first run's
//     error, the one run that sent, and the refusals, which a retry can change, drop Declined.
func TestDeclinedWithASpilledMember(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, tc := range []struct {
		name      string
		outOfTime bool // the call's time ends during beta's first try
		shut      bool // the gate refuses every target after beta's first try
		tried     []string
		keep      bool
	}{
		{"out of time after the spill", true, false, []string{"beta"}, false},
		{"run again, alpha declines too", false, false, []string{"beta", "alpha", "beta"}, true},
		{"run again, the gate refuses both", false, true, []string{"beta", "alpha", "beta"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, _ := testPool(t)
			snap := testSnap()
			spec := core.PoolSpec{Initial: 4}
			res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{{Pool: &spec, Vendors: []core.RouteVendor{alpha(), beta()}}}}}
			setMember(p, memberOf(p, snap, res, 0), 1, 1) // alpha is full
			var shut atomic.Bool
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			send := func(_ context.Context, tg core.Target) core.Attempt {
				if tc.outOfTime {
					cancel()
				}
				shut.Store(tc.shut)
				return core.Attempt{Target: tg, HTTPStatus: 400, Err: declined}
			}
			r := route.Rule(p.Wrap(&route.Engine{Gate: shutGate{&shut}, Rand: func() float64 { return 0 }}))
			var tried []string
			err := r.Do(ctx, snap, res, core.RouteHints{}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
			if !slices.Equal(tried, tc.tried) {
				t.Fatalf("tried %v, want %v", tried, tc.tried)
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("err %v, want a *core.VendorError", err)
			}
			if got := ve.Declined != ""; got != tc.keep || ve.Kind != core.ErrUnavailable {
				t.Fatalf("err %#v, want Declined kept %v", ve, tc.keep)
			}
		})
	}
}

// TestDeclinedAfterTheSameMemberAbsorbedA429, on the real route engine and gate under route.Rule as the server wires
// them: the pool holds alpha alone. Alpha answers a 429 with a Retry-After, the pool absorbs it and runs the call
// again once alpha cools down, and alpha then declines a field the caller set. The only vendor declined it, so the
// 429 before, from the same target, does not keep the call open: the error keeps Declined (the caller gets 400
// bad_request) with Rule around the pool or without it.
func TestDeclinedAfterTheSameMemberAbsorbedA429(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, rule := range []bool{false, true} {
		r, _, res := gatedPool(core.PoolSpec{Initial: 4, QueueMS: 2000})
		if rule {
			r = route.Rule(r)
		}
		var sends atomic.Int32
		send := func(_ context.Context, tg core.Target) core.Attempt {
			if sends.Add(1) == 1 {
				return tooMany(tg, 50*time.Millisecond)
			}
			return core.Attempt{Target: tg, HTTPStatus: 400, Err: declined}
		}
		var kinds []core.ErrorKind
		err := r.Do(context.Background(), testSnap(), res, core.RouteHints{}, send, func(a core.Attempt) {
			if a.Target.Vendor != "alpha" || a.Err == nil {
				t.Errorf("rule %v: attempt %+v, want a failed try of alpha", rule, a)
				return
			}
			kinds = append(kinds, a.Err.Kind)
		})
		if want := []core.ErrorKind{core.ErrRateLimit, core.ErrUnavailable}; !slices.Equal(kinds, want) {
			t.Fatalf("rule %v: attempts %v, want %v", rule, kinds, want)
		}
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Declined != "aspect_ratio" || ve.Kind != core.ErrUnavailable {
			t.Fatalf("rule %v: err %#v, want alpha's decline with Declined aspect_ratio", rule, err)
		}
	}
}

// TestDeclinedWithAFullMemberTheCallNeverReaches, on the real route engine under route.Rule as the server wires it:
// the pool tier holds beta, then alpha, which is full, and gamma follows. Beta declines a field the caller set, and
// its rule for unavailable keeps the engine from alpha whether alpha is full or not: stop ends the call, and next_tier
// leaves the pool tier for gamma, which declines too, in every run. A full member counts as open only where the
// engine would have reached it, so the call's error keeps Declined (the caller gets 400 bad_request).
func TestDeclinedWithAFullMemberTheCallNeverReaches(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, tc := range []struct {
		action core.Action
		tried  []string
	}{
		{core.ActionStop, []string{"beta"}},
		{core.ActionNextTier, []string{"beta", "gamma", "beta", "gamma"}},
	} {
		t.Run(string(tc.action), func(t *testing.T) {
			p, _, _ := testPool(t)
			snap := testSnap()
			spec := core.PoolSpec{Initial: 4}
			b := beta()
			b.On = map[core.ErrorKind]core.Action{core.ErrUnavailable: tc.action}
			res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{
				{Pool: &spec, Vendors: []core.RouteVendor{b, alpha()}},
				{Vendors: []core.RouteVendor{{Vendor: "gamma", VendorModel: "m-1"}}},
			}}}
			setMember(p, memberOf(p, snap, res, 1), 1, 1) // alpha is full
			send := func(_ context.Context, tg core.Target) core.Attempt {
				return core.Attempt{Target: tg, HTTPStatus: 400, Err: declined}
			}
			var open atomic.Bool // never shut: the gate lets every target through
			r := route.Rule(p.Wrap(&route.Engine{Gate: shutGate{&open}, Rand: func() float64 { return 0 }}))
			var tried []string
			err := r.Do(context.Background(), snap, res, core.RouteHints{}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
			if !slices.Equal(tried, tc.tried) {
				t.Fatalf("tried %v, want %v", tried, tc.tried)
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Declined != "aspect_ratio" || ve.Kind != core.ErrUnavailable {
				t.Fatalf("err %#v, want a decline with Declined aspect_ratio", err)
			}
		})
	}
}
