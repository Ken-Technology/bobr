// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package hold

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// openGate lets every target through.
type openGate struct{}

func (openGate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	return func(core.Usage, *core.VendorError) {}, nil
}

// TestDeclinedWithAHeldKey, on the real route engine under route.Rule as the server wires it: fake-c declines a
// field the caller set. With fake-d's key held, the hold leaves fake-d out, and fake-d may serve the call once the
// key is paid, so the call's error keeps no Declined (the caller gets a 5xx, not 400 bad_request). With no hold,
// fake-d declines too, and the error keeps it.
func TestDeclinedWithAHeldKey(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, tc := range []struct {
		name  string
		held  bool
		tried []string
		keep  bool
	}{
		{"fake-d held", true, []string{"fake-c"}, false},
		{"no hold", false, []string{"fake-d", "fake-c"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.held {
				f.h.hold(key{"p1", "fake-d", ""}, f.clock.Now())
			}
			r := route.Rule(f.h.Wrap(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}))
			send := func(_ context.Context, tg core.Target) core.Attempt { return core.Attempt{Target: tg, Err: declined} }
			var tried []string
			err := r.Do(context.Background(), snapOf("p1", 1), resolved(), core.RouteHints{}, send, func(a core.Attempt) {
				tried = append(tried, a.Target.Vendor)
			})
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

// TestDeclinedWithAHeldKeyTheCallNeverReaches, on the real route engine under route.Rule as the server wires it: a
// held entry counts as open only where the engine would have reached it. fake-c declines a field the caller set, and
// with no hold the route never reaches fake-d either way:
//   - stop: the route is fake-c, then fake-e, then fake-d. fake-e answers bad_request, whose rule is stop, so the
//     call ends before fake-d's tier;
//   - next_tier: fake-c and fake-d share the first tier, then fake-e. fake-c's rule for unavailable is next_tier, so
//     the engine leaves the first tier without fake-d, and fake-e declines too.
//
// Holding fake-d's key changes none of the tries, so the call's error keeps Declined (the caller gets 400
// bad_request) whether fake-d is held or not. When the engine does reach the held entry's tier, its hold still
// drops Declined.
func TestDeclinedWithAHeldKeyTheCallNeverReaches(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	bad := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "bad request"}
	rv := func(v string, on map[core.ErrorKind]core.Action) core.RouteVendor {
		return core.RouteVendor{Vendor: v, On: on}
	}
	nextTier := map[core.ErrorKind]core.Action{core.ErrUnavailable: core.ActionNextTier}
	for _, tc := range []struct {
		name      string
		route     []core.Tier
		fail      map[string]*core.VendorError
		tried     []string // with no hold
		triedHeld []string // with fake-d held
		keepHeld  bool     // with fake-d held, the error keeps Declined; with no hold it always does
	}{
		{"stop before the held tier",
			[]core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nil)}}, {Vendors: []core.RouteVendor{rv("fake-e", nil)}}, {Vendors: []core.RouteVendor{rv("fake-d", nil)}}},
			map[string]*core.VendorError{"fake-c": declined, "fake-e": bad}, []string{"fake-c", "fake-e"}, []string{"fake-c", "fake-e"}, true},
		{"next_tier out of the held tier",
			[]core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nextTier), rv("fake-d", nil)}}, {Vendors: []core.RouteVendor{rv("fake-e", nil)}}},
			map[string]*core.VendorError{"fake-c": declined, "fake-e": declined}, []string{"fake-c", "fake-e"}, []string{"fake-c", "fake-e"}, true},
		{"the held tier reached",
			[]core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nil)}}, {Vendors: []core.RouteVendor{rv("fake-d", nil)}}, {Vendors: []core.RouteVendor{rv("fake-e", nil)}}},
			map[string]*core.VendorError{"fake-c": declined, "fake-d": declined, "fake-e": declined},
			[]string{"fake-c", "fake-d", "fake-e"}, []string{"fake-c", "fake-e"}, false},
	} {
		for _, held := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, held %v", tc.name, held), func(t *testing.T) {
				f := newFixture(t)
				if held {
					f.h.hold(key{"p1", "fake-d", ""}, f.clock.Now())
				}
				snap := snapOf("p1", 1)
				snap.Vendors["fake-e"] = core.VendorSpec{Adapter: "openai"}
				res := &core.Resolved{ModelName: "billing-1", Model: core.ModelSpec{Route: tc.route}}
				r := route.Rule(f.h.Wrap(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}))
				send := func(_ context.Context, tg core.Target) core.Attempt {
					return core.Attempt{Target: tg, Err: tc.fail[tg.Vendor]}
				}
				var tried []string
				err := r.Do(context.Background(), snap, res, core.RouteHints{}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
				want, keep := tc.tried, true
				if held {
					want, keep = tc.triedHeld, tc.keepHeld
				}
				if !slices.Equal(tried, want) {
					t.Fatalf("tried %v, want %v", tried, want)
				}
				var ve *core.VendorError
				if !errors.As(err, &ve) {
					t.Fatalf("err %v, want a *core.VendorError", err)
				}
				if got := ve.Declined != ""; got != keep || ve.Kind != core.ErrUnavailable {
					t.Fatalf("err %#v, want Declined kept %v", ve, keep)
				}
			})
		}
	}
}
