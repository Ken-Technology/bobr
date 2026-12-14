// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// TestInputLimitPastARuleWithASpilledMember, on the real route engine under route.Rule as the server wires it: the
// route is a pool of alpha and beta, alpha is full, so the first run's copy holds beta alone, which the engine skips
// because the input is over its max_input_tokens. Beta's rule for context_length is retry, next_tier or stop, which a
// skip ignores, as a declined field does. So the pool runs the call again as configured, and alpha serves it.
func TestInputLimitPastARuleWithASpilledMember(t *testing.T) {
	for _, action := range []core.Action{core.ActionRetry, core.ActionNextTier, core.ActionStop} {
		t.Run(string(action), func(t *testing.T) {
			p, _, _ := testPool(t)
			snap := testSnap()
			spec := core.PoolSpec{Initial: 4}
			limit := 100
			b := beta()
			b.MaxInputTokens = &limit
			b.On = map[core.ErrorKind]core.Action{core.ErrContextLength: action}
			res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{{Pool: &spec, Vendors: []core.RouteVendor{alpha(), b}}}}}
			setMember(p, memberOf(p, snap, res, 0), 1, 1) // alpha is full
			var sent []string
			send := func(_ context.Context, tg core.Target) core.Attempt {
				sent = append(sent, tg.Vendor)
				return core.Attempt{Target: tg, HTTPStatus: 200}
			}
			var open atomic.Bool // never shut: the gate lets every target through
			r := route.Rule(p.Wrap(&route.Engine{Gate: shutGate{&open}, Rand: func() float64 { return 0 }}))
			var tried []string
			err := r.Do(context.Background(), snap, res, core.RouteHints{InputEstimate: 500}, send,
				func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
			if err != nil || !slices.Equal(tried, []string{"beta", "alpha"}) || !slices.Equal(sent, []string{"alpha"}) {
				t.Fatalf("tried %v, sent %v, err %v; want beta skipped, then alpha's success", tried, sent, err)
			}
		})
	}
}
