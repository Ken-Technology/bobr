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

// TestDeclinedWithAHeldKeyTheCallNeverReaches, on the real route engine under route.Rule as the server wires it:
// fake-c declines a field the caller set, and fake-d's key is held or not. With no hold, fake-d declines too where
// the engine reaches it, and the call's error keeps Declined (the caller gets 400 bad_request). With the hold it
// keeps none (a 5xx), as fake-d may serve the call once the key is paid:
//   - drawn before a stop: one tier holds fake-c, fake-d and fake-e, drawn in that order, and fake-e answers
//     bad_request, whose rule is stop. The held fake-d would have had its try before the stop;
//   - stop before the held tier: the route is fake-c, then fake-e, then fake-d, and fake-e's stop ends the call
//     before fake-d's tier;
//   - next_tier out of the held tier: fake-c and fake-d share the first tier, then fake-e. fake-c no longer serves
//     the model (unavailable, not a decline), and its rule for unavailable is next_tier, so the engine leaves the
//     first tier without fake-d, and fake-e declines;
//   - a decline past a next_tier rule: the same route, but fake-c declines the field, which moves on whatever its
//     rule says, so fake-d has its try, and fake-e declines too.
//
// The middle two answer a 5xx with the hold though the tries are the same as without it. That is an accepted limit:
// the hold does not ask whether the engine would have reached the entry, so the call errs toward a retry.
func TestDeclinedWithAHeldKeyTheCallNeverReaches(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	bad := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "bad request"}
	rv := func(v string, on map[core.ErrorKind]core.Action) core.RouteVendor {
		return core.RouteVendor{Vendor: v, On: on}
	}
	gone := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 404, Message: "model not found"}
	nextTier := map[core.ErrorKind]core.Action{core.ErrUnavailable: core.ActionNextTier}
	fail := map[string]*core.VendorError{"fake-d": declined}
	for _, tc := range []struct {
		name             string
		route            []core.Tier
		fakeC, fakeE     *core.VendorError
		tried, triedHeld []string
	}{
		{"drawn before a stop", []core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nil), rv("fake-d", nil), rv("fake-e", nil)}}},
			declined, bad, []string{"fake-c", "fake-d", "fake-e"}, []string{"fake-c", "fake-e"}},
		{"stop before the held tier",
			[]core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nil)}}, {Vendors: []core.RouteVendor{rv("fake-e", nil)}}, {Vendors: []core.RouteVendor{rv("fake-d", nil)}}},
			declined, bad, []string{"fake-c", "fake-e"}, []string{"fake-c", "fake-e"}},
		{"next_tier out of the held tier",
			[]core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nextTier), rv("fake-d", nil)}}, {Vendors: []core.RouteVendor{rv("fake-e", nil)}}},
			gone, declined, []string{"fake-c", "fake-e"}, []string{"fake-c", "fake-e"}},
		{"a decline past a next_tier rule",
			[]core.Tier{{Vendors: []core.RouteVendor{rv("fake-c", nextTier), rv("fake-d", nil)}}, {Vendors: []core.RouteVendor{rv("fake-e", nil)}}},
			declined, declined, []string{"fake-c", "fake-d", "fake-e"}, []string{"fake-c", "fake-e"}},
	} {
		for _, held := range []string{"", "fake-d"} {
			t.Run(fmt.Sprintf("%s, held %q", tc.name, held), func(t *testing.T) {
				fail["fake-c"], fail["fake-e"] = tc.fakeC, tc.fakeE
				tried, ve := runHeld(t, tc.route, fail, held)
				want := tc.tried
				if held != "" {
					want = tc.triedHeld
				}
				if !slices.Equal(tried, want) {
					t.Fatalf("tried %v, want %v", tried, want)
				}
				if keep := ve.Declined != ""; keep != (held == "") || ve.Kind != core.ErrUnavailable {
					t.Fatalf("err %#v, want Declined kept %v", ve, held == "")
				}
			})
		}
	}
}

// TestDeclinedByEveryVendorWithNoneLeftOut, on the real route engine under route.Rule as the server wires it: the
// key of fake-e, a vendor outside the route, is held, so the hold leaves no entry out. fake-d and fake-c both
// decline a field the caller set, so the call's error keeps Declined (the caller gets 400 bad_request).
func TestDeclinedByEveryVendorWithNoneLeftOut(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	fail := map[string]*core.VendorError{"fake-c": declined, "fake-d": declined}
	tried, ve := runHeld(t, resolved().Model.Route, fail, "fake-e")
	if want := []string{"fake-d", "fake-c"}; !slices.Equal(tried, want) {
		t.Fatalf("tried %v, want %v", tried, want)
	}
	if ve.Declined != "aspect_ratio" || ve.Kind != core.ErrUnavailable {
		t.Fatalf("err %#v, want a decline with Declined aspect_ratio", ve)
	}
}

// runHeld runs one call of billing-1 on tiers, each vendor answering its error in fail, on the real route engine
// under route.Rule and the hold, with the key of vendor held held ("" for none). It answers the vendors tried and
// the call's error.
func runHeld(t *testing.T, tiers []core.Tier, fail map[string]*core.VendorError, held string) ([]string, *core.VendorError) {
	t.Helper()
	f := newFixture(t)
	if held != "" {
		f.h.hold(key{"p1", held, ""}, f.clock.Now())
	}
	snap := snapOf("p1", 1)
	snap.Vendors["fake-e"] = core.VendorSpec{Adapter: "openai"}
	res := &core.Resolved{ModelName: "billing-1", Model: core.ModelSpec{Route: tiers}}
	r := route.Rule(f.h.Wrap(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}))
	send := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, Err: fail[tg.Vendor]}
	}
	var tried []string
	err := r.Do(context.Background(), snap, res, core.RouteHints{}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("err %v, want a *core.VendorError", err)
	}
	return tried, ve
}
