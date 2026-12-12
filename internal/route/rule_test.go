// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// routerFunc is a core.Router that runs a function.
type routerFunc func(ctx context.Context, onAttempt func(core.Attempt)) error

func (f routerFunc) Do(ctx context.Context, _ *core.Snapshot, _ *core.Resolved, _ core.RouteHints, _ core.Send, onAttempt func(core.Attempt)) error {
	return f(ctx, onAttempt)
}

// TestRuleDropsDeclinedWhenAVendorIsOpen: Rule drops the field a vendor declined from the call's error when a
// router inside it left a vendor out for a reason a retry can change (Opened), or when an attempt of any run failed
// for one, and keeps it when every vendor declined. It never adds the field back, and leaves the error of a
// committed attempt as it is. Each attempt reaches the caller as it was reported.
func TestRuleDropsDeclinedWhenAVendorIsOpen(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	outage := &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "down"}
	plain := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Message: "Unknown parameter"}
	for _, tc := range []struct {
		name      string
		opened    bool                // the inner router calls Opened
		atts      []*core.VendorError // the attempts it reports
		committed bool                // its last attempt committed
		ret       *core.VendorError   // what it returns
		keep      bool                // the call's error keeps Declined
		same      bool                // the call's error is ret itself
	}{
		{"every vendor declined", false, []*core.VendorError{declined, declined}, false, declined, true, true},
		{"a vendor left out", true, []*core.VendorError{declined}, false, declined, false, false},
		{"a 5xx in an earlier run", false, []*core.VendorError{outage, declined}, false, declined, false, false},
		{"dropped inside, nothing open", false, []*core.VendorError{declined}, false, plain, false, true},
		{"committed", true, []*core.VendorError{declined}, true, declined, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reported []*core.VendorError
			inner := routerFunc(func(ctx context.Context, onAttempt func(core.Attempt)) error {
				if tc.opened {
					route.Opened(ctx)
				}
				for i, e := range tc.atts { // each attempt on a vendor of its own
					onAttempt(core.Attempt{Target: core.Target{Vendor: "v" + strconv.Itoa(i+1)}, Err: e, Committed: tc.committed && i == len(tc.atts)-1})
				}
				return tc.ret
			})
			err := route.Rule(inner).Do(context.Background(), nil, nil, core.RouteHints{}, nil, func(a core.Attempt) {
				reported = append(reported, a.Err)
			})
			for i, e := range reported {
				if e != tc.atts[i] {
					t.Errorf("attempt %d reports %+v, want its own error %+v", i+1, e, tc.atts[i])
				}
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("err %v, want a *core.VendorError", err)
			}
			if got := ve.Declined != ""; got != tc.keep || (ve == tc.ret) != tc.same {
				t.Fatalf("err %#v, want Declined kept %v and the inner error itself %v", ve, tc.keep, tc.same)
			}
			if ve.Kind != tc.ret.Kind || ve.HTTPStatus != tc.ret.HTTPStatus || ve.Message != tc.ret.Message {
				t.Fatalf("err %#v, want the inner error %#v less Declined", ve, tc.ret)
			}
			if declined.Declined != "aspect_ratio" {
				t.Fatalf("Rule changed the inner error: %#v", declined)
			}
		})
	}
	route.Opened(context.Background()) // with no Rule around it, Opened does nothing
}

// TestRuleCountsTargetsAndUnreachedEntries: an earlier failure a retry can change keeps the call open only while
// its target never declined the field, and an entry a router left out of a tier (LeftOut) keeps it open only where
// the engine would have reached it: not in or after the tier where a stop rule ended the call, nor in a tier a
// next_tier rule left, after a failure no retry changes. Opened counts wherever the vendor is.
func TestRuleCountsTargetsAndUnreachedEntries(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	limit := &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, Message: "slow down"}
	bad := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "bad request"}
	stop := map[core.ErrorKind]core.Action{core.ErrUnavailable: core.ActionStop}
	nextTier := map[core.ErrorKind]core.Action{core.ErrUnavailable: core.ActionNextTier}
	type att struct {
		vendor, model string
		tier          int
		on            map[core.ErrorKind]core.Action
		err           *core.VendorError
	}
	for _, tc := range []struct {
		name   string
		left   []int // the tiers LeftOut marks
		opened bool
		atts   []att
		keep   bool
	}{
		{"a 429 then a decline from the same target", nil, false, []att{{"v1", "m", 0, nil, limit}, {"v1", "m", 0, nil, declined}}, true},
		{"a decline then a 429 from the same target", nil, false, []att{{"v1", "m", 0, nil, declined}, {"v1", "m", 0, nil, limit}}, true},
		{"a 429 from the same vendor's other model", nil, false, []att{{"v1", "m2", 0, nil, limit}, {"v1", "m", 0, nil, declined}}, false},
		{"a 429 from another vendor", nil, false, []att{{"v2", "m", 0, nil, limit}, {"v1", "m", 0, nil, declined}}, false},
		{"left out of a tier the call walked", []int{1}, false, []att{{"v1", "m", 0, nil, declined}, {"v2", "m", 2, nil, declined}}, false},
		{"left out past a stop", []int{2}, false, []att{{"v1", "m", 0, nil, declined}, {"v2", "m", 1, nil, bad}}, true},
		{"left out before a stop", []int{0}, false, []att{{"v1", "m", 1, nil, declined}, {"v2", "m", 2, stop, declined}}, false},
		{"left out of the tier a stop ended", []int{2}, false, []att{{"v1", "m", 1, nil, declined}, {"v2", "m", 2, stop, declined}}, true},
		{"left out of a tier next_tier left", []int{0}, false, []att{{"v1", "m", 0, nextTier, declined}, {"v2", "m", 1, nil, declined}}, true},
		{"left out of another tier than next_tier left", []int{1}, false, []att{{"v1", "m", 0, nextTier, declined}, {"v2", "m", 2, nil, declined}}, false},
		{"a 429 then a stop", nil, false, []att{{"v2", "m", 0, nil, limit}, {"v1", "m", 1, nil, bad}, {"v3", "m", 1, nil, declined}}, false},
		{"opened, then a stop", nil, true, []att{{"v1", "m", 0, nil, declined}, {"v2", "m", 1, nil, bad}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inner := routerFunc(func(ctx context.Context, onAttempt func(core.Attempt)) error {
				for _, tier := range tc.left {
					route.LeftOut(ctx, tier)
				}
				if tc.opened {
					route.Opened(ctx)
				}
				for _, a := range tc.atts {
					onAttempt(core.Attempt{Target: core.Target{Vendor: a.vendor, VendorModel: a.model, Tier: a.tier,
						Route: core.RouteVendor{Vendor: a.vendor, On: a.on}}, Err: a.err})
				}
				return declined
			})
			err := route.Rule(inner).Do(context.Background(), nil, nil, core.RouteHints{}, nil, func(core.Attempt) {})
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("err %v, want a *core.VendorError", err)
			}
			if got := ve.Declined != ""; got != tc.keep {
				t.Fatalf("err %#v, want Declined kept %v", ve, tc.keep)
			}
		})
	}
	route.LeftOut(context.Background(), 0) // with no Rule around it, LeftOut does nothing
}
