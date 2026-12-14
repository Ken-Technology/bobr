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

// TestInputLimitSkipIsTried: a pool of alpha, whose max_input_tokens the input is over, and beta, both with room. The
// engine skips alpha and beta answers 500. Alpha could take the input on no run, so it counts as tried: the pool
// does not run the call again only to skip alpha and send beta a second try. A full alpha, left out of the copy,
// counts as tried too, so it is not open: when beta declines a field the caller set, the call keeps the decline, as
// no retry makes alpha take the input.
func TestInputLimitSkipIsTried(t *testing.T) {
	cases := []struct {
		name      string
		full      bool
		answer    *core.VendorError
		wantTried []string
	}{
		{"500", false, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "boom"}, []string{"alpha", "beta"}},
		{"500, alpha full", true, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "boom"}, []string{"beta"}},
		{"declined, alpha full", true, &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"},
			[]string{"beta"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkSkipIsTried(t, c.full, c.answer, c.wantTried) })
	}
}

// checkSkipIsTried runs one case of TestInputLimitSkipIsTried: beta answers answer, alpha full or not.
func checkSkipIsTried(t *testing.T, full bool, answer *core.VendorError, wantTried []string) {
	p, _, _ := testPool(t)
	snap := testSnap()
	limit := 100
	a := alpha()
	a.MaxInputTokens = &limit
	res := &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{{Pool: &core.PoolSpec{Initial: 4}, Vendors: []core.RouteVendor{a, beta()}}}}}
	if full {
		setMember(p, memberOf(p, snap, res, 0), 1, 1)
	}
	var sent []string
	send := func(_ context.Context, tg core.Target) core.Attempt {
		sent = append(sent, tg.Vendor)
		return core.Attempt{Target: tg, Err: answer}
	}
	var open atomic.Bool
	r := route.Rule(p.Wrap(&route.Engine{Gate: shutGate{&open}, Rand: func() float64 { return 0 }, MaxRetries: -1}))
	var tried []string
	err := r.Do(context.Background(), snap, res, core.RouteHints{InputEstimate: 500}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != answer.Kind || ve.Declined != answer.Declined || !slices.Equal(tried, wantTried) ||
		!slices.Equal(sent, []string{"beta"}) {
		t.Fatalf("tried %v, sent %v, err %+v; want %v tried and beta sent once, with its error", tried, sent, ve, wantTried)
	}
}

// TestInputLimitNoQueueForASkippedMember: the first tier is a pool of alpha alone, full, with a queue_ms. A call whose
// input is over alpha's max_input_tokens could never take alpha's slot, so it does not wait for one: it goes on at
// once, and the engine skips alpha. A call alpha takes waits its turn, as before. With beta, full too, in the pool, a
// call alpha cannot take waits for beta's slot alone: alpha's free slot does not let it go on.
func TestInputLimitNoQueueForASkippedMember(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	limit := 100
	a := alpha()
	a.MaxInputTokens = &limit
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 5000}, a)
	setMember(p, memberOf(p, snap, res, 0), 1, 1)
	start := time.Now()
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{InputEstimate: 500}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("a call alpha cannot take waited %v for alpha's slot", waited)
	}

	short := poolRes(core.PoolSpec{Initial: 1, QueueMS: 200}, a)
	start = time.Now()
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, short, core.RouteHints{InputEstimate: 50}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < 150*time.Millisecond {
		t.Fatalf("a call alpha takes waited %v, want its queue_ms", waited)
	}

	// Alpha has room but cannot take the input; beta is full: the call waits for beta.
	both := poolRes(core.PoolSpec{Initial: 1, QueueMS: 200}, a, beta())
	setMember(p, memberOf(p, snap, both, 0), 1, 0)
	setMember(p, memberOf(p, snap, both, 1), 1, 1)
	start = time.Now()
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, both, core.RouteHints{InputEstimate: 500}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < 150*time.Millisecond {
		t.Fatalf("a call only beta takes waited %v, want its queue_ms for beta's slot", waited)
	}
}
