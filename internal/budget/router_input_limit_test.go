// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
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
