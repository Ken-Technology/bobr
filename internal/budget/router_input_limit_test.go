// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// TestInputLimitSkipBeforeAHeldBackRoute, on the real route engine: a soft budget holds fake-a back, and the first
// run reaches fake-b alone, which the engine skips because the input is over its max_input_tokens. fake-b's rule for
// context_length is retry, next_tier or stop, which a skip ignores, so the held-back run still sends to fake-a, which
// answers. A stop rule used to end the call on fake-b's skip.
func TestInputLimitSkipBeforeAHeldBackRoute(t *testing.T) {
	for _, action := range []core.Action{core.ActionRetry, core.ActionNextTier, core.ActionStop} {
		t.Run(string(action), func(t *testing.T) {
			e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
			e.spend(t, "a-cap", map[string]float64{"": 3})
			limit := 100
			b := core.RouteVendor{Vendor: "fake-b", VendorModel: "small-1", MaxInputTokens: &limit,
				On: map[core.ErrorKind]core.Action{core.ErrContextLength: action}}
			r := e.resolved(t)
			r.Model.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}, {Vendors: []core.RouteVendor{b}}}
			var sent []string
			send := func(_ context.Context, tg core.Target) core.Attempt {
				sent = append(sent, tg.Vendor)
				return core.Attempt{Target: tg}
			}
			var atts []core.Attempt
			inner := &route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}
			err := e.s.Router(inner).Do(context.Background(), e.snap(t), r, core.RouteHints{CallID: "c1", InputEstimate: 500}, send,
				func(a core.Attempt) { atts = append(atts, a) })
			if err != nil || !reflect.DeepEqual(sent, []string{"fake-a"}) || len(atts) != 2 {
				t.Fatalf("err %v, sent %v, attempts %+v", err, sent, atts)
			}
			if a := atts[0]; a.Target.Vendor != "fake-b" || a.Err == nil || !a.Err.OverInput || a.Err.Kind != core.ErrContextLength {
				t.Fatalf("first attempt %+v, want fake-b's skip", a)
			}
		})
	}
}

// TestInputLimitHeldBackSkipKeepsTheEarlierError: a soft budget holds fake-b back, so the first run reaches fake-a
// alone, which answers 503. The held-back run reaches fake-b, which the engine skips for the input's size. The call
// answers fake-a's 503, which a retry can change, not the skip's context_length, which says not to retry: a run that
// only skipped never replaces such an error of an earlier run. It does replace a refusal no vendor answered of a kind
// no retry changes, as the engine does inside one run, and when every run only skipped, the call answers
// context_length.
func TestInputLimitHeldBackSkipKeepsTheEarlierError(t *testing.T) {
	limit := 100
	cases := []struct {
		name  string
		aErr  *core.VendorError // fake-a's answer; nil when the engine skips fake-a too
		want  core.ErrorKind
		wantA []string // what was sent
	}{
		{"503", &core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "busy"}, core.ErrServer, []string{"fake-a"}},
		{"refused before sending", &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: cannot send this shape"},
			core.ErrContextLength, []string{"fake-a"}},
		{"skipped too", nil, core.ErrContextLength, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"b-cap": `{"match":{"vendor":["fake-b"]},"limit":3}`})
			e.spend(t, "b-cap", map[string]float64{"": 3})
			a := core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1"}
			if c.aErr == nil {
				a.MaxInputTokens = &limit
			}
			r := e.resolved(t)
			r.Model.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1", MaxInputTokens: &limit}}},
				{Vendors: []core.RouteVendor{a}}}
			var sent []string
			send := func(_ context.Context, tg core.Target) core.Attempt {
				sent = append(sent, tg.Vendor)
				return core.Attempt{Target: tg, Err: c.aErr}
			}
			var atts []string
			inner := &route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }, MaxRetries: -1}
			err := e.s.Router(inner).Do(context.Background(), e.snap(t), r, core.RouteHints{CallID: "c1", InputEstimate: 500}, send,
				func(a core.Attempt) { atts = append(atts, a.Target.Vendor+":"+string(a.Err.Kind)) })
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != c.want || !reflect.DeepEqual(sent, c.wantA) || len(atts) != 2 || atts[1] != "fake-b:context_length" {
				t.Fatalf("err %v, sent %v, attempts %v; want kind %s", err, sent, atts, c.want)
			}
		})
	}
}
