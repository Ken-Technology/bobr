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

// TestDeclinedPastARuleWithASpilledMember, on the real route engine under route.Rule as the server wires it: the
// route is a pool of alpha and beta, alpha is full, so the first run's copy holds beta alone. Beta declines a field
// the caller set, and its rule for unavailable is retry, next_tier or stop, which a decline ignores: the field came
// from the caller's request, not beta's health. So the pool runs the call again as configured, and alpha, which takes
// the field, serves it, where a stop rule used to end the call on beta's decline with a 5xx.
func TestDeclinedPastARuleWithASpilledMember(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, action := range []core.Action{core.ActionRetry, core.ActionNextTier, core.ActionStop} {
		t.Run(string(action), func(t *testing.T) {
			p, _, _ := testPool(t)
			snap := testSnap()
			spec := core.PoolSpec{Initial: 4}
			b := beta()
			b.On = map[core.ErrorKind]core.Action{core.ErrUnavailable: action}
			res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{{Pool: &spec, Vendors: []core.RouteVendor{alpha(), b}}}}}
			setMember(p, memberOf(p, snap, res, 0), 1, 1) // alpha is full
			send := func(_ context.Context, tg core.Target) core.Attempt {
				if tg.Vendor == "beta" {
					return core.Attempt{Target: tg, HTTPStatus: 400, Err: declined}
				}
				return core.Attempt{Target: tg, HTTPStatus: 200}
			}
			var open atomic.Bool // never shut: the gate lets every target through
			r := route.Rule(p.Wrap(&route.Engine{Gate: shutGate{&open}, Rand: func() float64 { return 0 }}))
			var tried []string
			err := r.Do(context.Background(), snap, res, core.RouteHints{}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
			if want := []string{"beta", "alpha"}; err != nil || !slices.Equal(tried, want) {
				t.Fatalf("tried %v, err %v; want %v and a success", tried, err, want)
			}
		})
	}
}

// TestDeclinedAfterTheSameMemberAbsorbedA429, on the real route engine and gate under route.Rule as the server wires
// them: the pool holds alpha alone. Alpha answers a 429 with a Retry-After, the pool absorbs it and runs the call
// again once alpha cools down, and alpha then declines a field the caller set. The 429 counts as open though the
// same target declined after it, so the call's error keeps no Declined (the caller gets a 5xx, not 400
// bad_request). That is an accepted limit: Rule does not tell a retry of the same vendor apart from another vendor.
func TestDeclinedAfterTheSameMemberAbsorbedA429(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	r, _, res := gatedPool(core.PoolSpec{Initial: 4, QueueMS: 2000})
	var sends atomic.Int32
	send := func(_ context.Context, tg core.Target) core.Attempt {
		if sends.Add(1) == 1 {
			return tooMany(tg, 50*time.Millisecond)
		}
		return core.Attempt{Target: tg, HTTPStatus: 400, Err: declined}
	}
	var kinds []core.ErrorKind
	err := route.Rule(r).Do(context.Background(), testSnap(), res, core.RouteHints{}, send, func(a core.Attempt) {
		if a.Target.Vendor != "alpha" || a.Err == nil {
			t.Errorf("attempt %+v, want a failed try of alpha", a)
			return
		}
		kinds = append(kinds, a.Err.Kind)
	})
	if want := []core.ErrorKind{core.ErrRateLimit, core.ErrUnavailable}; !slices.Equal(kinds, want) {
		t.Fatalf("attempts %v, want %v", kinds, want)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Declined != "" || ve.Kind != core.ErrUnavailable {
		t.Fatalf("err %#v, want alpha's decline without Declined", err)
	}
}

// TestDeclinedWithAFullMemberTheCallNeverReaches, on the real route engine under route.Rule as the server wires it:
// the pool tier holds beta, then alpha, which is full, and gamma follows, which declines a field the caller set.
//   - beta no longer serves the model (unavailable, not a decline), and its rule for unavailable is next_tier: the
//     engine leaves the pool tier for gamma without alpha, whether alpha is full or not, in every run. The full
//     member counts as open wherever it sits, so the call's error keeps no Declined (the caller gets a 5xx, not 400
//     bad_request). That is an accepted limit: the pool does not ask whether the engine would have reached the
//     member, so the call errs toward a retry.
//   - beta declines the field too, and its rule for unavailable is stop or next_tier, which a decline ignores: the
//     first run's copy left alpha out, so the engine moves on to gamma, and the pool runs the call again as
//     configured, where alpha declines too. Every vendor declined and none was left out over the call, so the
//     call's error keeps Declined (400 bad_request).
func TestDeclinedWithAFullMemberTheCallNeverReaches(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	gone := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 404, Message: "model not found"}
	for _, tc := range []struct {
		name   string
		action core.Action
		beta   *core.VendorError
		tried  []string
		keep   bool
	}{
		{"gone, next_tier", core.ActionNextTier, gone, []string{"beta", "gamma", "beta", "gamma"}, false},
		{"declined, next_tier", core.ActionNextTier, declined, []string{"beta", "gamma", "beta", "alpha", "gamma"}, true},
		{"declined, stop", core.ActionStop, declined, []string{"beta", "gamma", "beta", "alpha", "gamma"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
				if tg.Vendor == "beta" {
					return core.Attempt{Target: tg, HTTPStatus: tc.beta.HTTPStatus, Err: tc.beta}
				}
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
			if !errors.As(err, &ve) || (ve.Declined != "") != tc.keep || ve.Kind != core.ErrUnavailable {
				t.Fatalf("err %#v, want a decline with Declined kept %v", err, tc.keep)
			}
		})
	}
}

// TestDeclinedByEveryMemberWithNoneLeftOut, on the real route engine under route.Rule as the server wires it: the
// pool tier holds alpha and beta, both with room, and gamma follows. Every vendor declines a field the caller set
// and the pool left no member out, so the call runs once and its error keeps Declined (the caller gets 400
// bad_request).
func TestDeclinedByEveryMemberWithNoneLeftOut(t *testing.T) {
	p, _, _ := testPool(t)
	tried, err := runDeclined(p, testSnap(), poolRes(core.PoolSpec{Initial: 4}, alpha(), beta()))
	if want := []string{"alpha", "beta", "gamma"}; !slices.Equal(tried, want) {
		t.Fatalf("tried %v, want %v", tried, want)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Declined != "aspect_ratio" || ve.Kind != core.ErrUnavailable {
		t.Fatalf("err %#v, want a decline with Declined aspect_ratio", err)
	}
}

// runDeclined runs one call of res through p on the real route engine under route.Rule, every vendor declining a
// field the caller set, and answers the vendors tried and the call's error.
func runDeclined(p *Pool, snap *core.Snapshot, res *core.Resolved) ([]string, error) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	send := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 400, Err: declined}
	}
	var open atomic.Bool // never shut: the gate lets every target through
	r := route.Rule(p.Wrap(&route.Engine{Gate: shutGate{&open}, Rand: func() float64 { return 0 }}))
	var tried []string
	err := r.Do(context.Background(), snap, res, core.RouteHints{}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
	return tried, err
}
