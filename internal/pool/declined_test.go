// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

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
