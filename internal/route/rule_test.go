// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"errors"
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
				for i, e := range tc.atts {
					onAttempt(core.Attempt{Target: core.Target{Vendor: "v1"}, Err: e, Committed: tc.committed && i == len(tc.atts)-1})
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
