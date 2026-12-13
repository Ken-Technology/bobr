// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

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
//
// Every attempt is on one vendor, v1, and Rule reads no tier or rule: a 429 before a decline from the same vendor,
// and a vendor left out where the route would not have reached it, past a stop, drop the field too. Both are
// accepted limits: the caller gets a 5xx a retry may not change, never a 400 a retry could.
func TestRuleDropsDeclinedWhenAVendorIsOpen(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	outage := &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "down"}
	limit := &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, Message: "slow down"}
	bad := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "bad request"}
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
		{"a 429, then a decline from the same vendor", false, []*core.VendorError{limit, declined}, false, declined, false, false},
		{"a vendor left out past a stop", true, []*core.VendorError{declined, bad}, false, declined, false, false},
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

// TestRuleKeepsDeclinedPastARuleThatSkipsAVendor, on the real route engine under Rule as the server wires it: the
// route is one tier of v1 and v2, and v1's rule for unavailable is next_tier, stop or retry. A field v1 declines
// came from the caller's request, not from v1's health, so the call moves on to v2 whatever v1's rule says, and
// is never retried on v1. v2 takes the field and serves the call, in either draw order, with no 400 bad_request.
func TestRuleKeepsDeclinedPastARuleThatSkipsAVendor(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter: 'aspect_ratio'."}
	for _, action := range []core.Action{core.ActionNextTier, core.ActionStop, core.ActionRetry} {
		for _, draw := range []float64{0, 0.99} {
			t.Run(fmt.Sprintf("%s, draw %.2f", action, draw), func(t *testing.T) {
				v1 := rv("v1")
				v1.On = map[core.ErrorKind]core.Action{core.ErrUnavailable: action}
				snap, r := world([]core.RouteVendor{v1, rv("v2")})
				f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {declined, declined, declined}}}
				e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return draw },
					Sleep: func(context.Context, time.Duration) error { t.Fatal("a decline was retried"); return nil }}
				err := route.Rule(e).Do(context.Background(), snap, r, core.RouteHints{}, f.send, func(core.Attempt) {})
				want := []string{"v1", "v2"}
				if draw > 0.5 {
					want = []string{"v2"}
				}
				if err != nil || !slices.Equal(f.sent, want) {
					t.Fatalf("sent %v, err %v; want %v and a success", f.sent, err, want)
				}
			})
		}
	}
}

// TestRuleAfterAViaChatEntrysRateLimit, on the real route engine:the route is v1's img-1 through chat, then v1's
// img-1 as an images entry, the same vendor, vendor model and key. The via-chat entry answers a 429 and the images
// entry declines a field the caller set. The via-chat entry sends that field another way and may serve the call on
// a retry, so the call's error keeps no Declined (the caller gets a 5xx, not 400 bad_request).
func TestRuleAfterAViaChatEntrysRateLimit(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	limit := &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, Message: "slow down"}
	snap, r := world([]core.RouteVendor{{Vendor: "v1", VendorModel: "img-1", Via: core.TypeChat}},
		[]core.RouteVendor{{Vendor: "v1", VendorModel: "img-1"}})
	r.ModelName, r.Model.Types = "img-1", []core.OperationType{core.TypeImage}
	send := func(_ context.Context, tg core.Target) core.Attempt {
		if tg.Via == core.TypeChat {
			return core.Attempt{Target: tg, Err: limit}
		}
		return core.Attempt{Target: tg, Err: declined}
	}
	var kinds []core.ErrorKind
	err := route.Rule(&route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }}).Do(context.Background(), snap, r,
		core.RouteHints{}, send, func(a core.Attempt) { kinds = append(kinds, a.Err.Kind) })
	if want := []core.ErrorKind{core.ErrRateLimit, core.ErrUnavailable}; !slices.Equal(kinds, want) {
		t.Fatalf("attempts %v, want %v", kinds, want)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Declined != "" || ve.Kind != core.ErrUnavailable {
		t.Fatalf("err %#v, want the decline without Declined", err)
	}
}

// TestSpeedDeclineAnswersTheLastRealError, on the real route engine under Rule as the server wires it: a fast entry
// whose vendor answers a 4xx declines its speed (core.DeclineSpeed), which only moves the call on to the standard
// tier. A speed decline is not the caller's error, so the call never answers it as one. When the standard tier did
// not answer (its circuit is open, it is limited, its connection failed), the call answers the standard tier's own
// error, which says whether to retry. Only a standard tier that answers a request error of its own makes the call
// answer bad_request. A route of the fast entry alone answers the fast vendor's 4xx as a vendor failure,
// server_error, which the call routes answer 502, never as the caller's bad_request.
func TestSpeedDeclineAnswersTheLastRealError(t *testing.T) {
	speed := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: core.DeclinedSpeed, Message: "fast mode is not supported for this model"}
	own := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "messages: roles must alternate"}
	open := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 30 * time.Second, Message: "bobr: circuit open"}
	limited := &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second, Message: "bobr: limited"}
	down := &core.VendorError{Kind: core.ErrServer, Message: "connection failed"}
	fast := rv("v1")
	fast.Speed = core.SpeedFast
	cases := []struct {
		name       string
		tiers      [][]core.RouteVendor
		refuse     *core.VendorError // the gate's refusal of v2
		v2         *core.VendorError // v2's answer when sent
		kind       core.ErrorKind
		status     int
		retryAfter time.Duration
		message    string // the call's error starts with it
	}{
		{"the standard tier's circuit is open", [][]core.RouteVendor{{fast}, {rv("v2")}}, open, nil,
			core.ErrCircuitOpen, 0, open.RetryAfter, open.Message},
		{"the standard tier is limited", [][]core.RouteVendor{{fast}, {rv("v2")}}, limited, nil,
			core.ErrLimited, 0, limited.RetryAfter, limited.Message},
		{"the standard tier's connection failed", [][]core.RouteVendor{{fast}, {rv("v2")}}, nil, down,
			core.ErrServer, 0, 0, down.Message},
		{"the standard tier answers a request error", [][]core.RouteVendor{{fast}, {rv("v2")}}, nil, own,
			core.ErrBadRequest, 400, 0, own.Message},
		{"no standard tier", [][]core.RouteVendor{{fast}}, nil, nil,
			core.ErrServer, 400, 0, speed.Message},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world(c.tiers...)
			g := &gate{}
			if c.refuse != nil {
				g.refuse = map[string]*core.VendorError{"v2": c.refuse}
			}
			f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {speed}}}
			if c.v2 != nil {
				f.queue["v2"] = []*core.VendorError{c.v2}
			}
			err := route.Rule(&route.Engine{Gate: g, Rand: func() float64 { return 0 }}).Do(context.Background(), snap, r,
				core.RouteHints{}, f.send, func(core.Attempt) {})
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != c.kind || ve.Declined != "" || ve.HTTPStatus != c.status ||
				ve.RetryAfter != c.retryAfter || !strings.HasPrefix(ve.Message, c.message) {
				t.Fatalf("err %#v, want %s %d with no Declined, Retry-After %v, its message from %q", err, c.kind, c.status,
					c.retryAfter, c.message)
			}
			if speed.Kind != core.ErrUnavailable || speed.Declined != core.DeclinedSpeed {
				t.Fatalf("the attempt's own error changed: %#v", speed)
			}
		})
	}
}
