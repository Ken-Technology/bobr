// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// limited is route vendor vendor with max_input_tokens n.
func limited(vendor string, n int) core.RouteVendor {
	v := rv(vendor)
	v.MaxInputTokens = &n
	return v
}

// doInput runs one call whose input estimate is estimate through a fresh engine on g, on ctx.
func doInput(ctx context.Context, g *gate, f *fakeSend, estimate int, tiers ...[]core.RouteVendor) run {
	snap, r := world(tiers...)
	e := &route.Engine{Gate: g, Rand: func() float64 { return 0 }}
	var out run
	out.err = e.Do(ctx, snap, r, core.RouteHints{InputEstimate: estimate}, f.send,
		func(a core.Attempt) { out.reported = append(out.reported, a) })
	return out
}

// checkSkip checks that a is the skip of vendor for an input estimate over limit.
func checkSkip(t *testing.T, a core.Attempt, vendor, estimate, limit string) {
	t.Helper()
	e := a.Err
	if a.Target.Vendor != vendor || e == nil || e.Kind != core.ErrContextLength || !e.NotSent || !e.OverInput || e.HTTPStatus != 0 ||
		!strings.Contains(e.Message, "about "+estimate+" tokens") || !strings.Contains(e.Message, "max_input_tokens of "+limit) {
		t.Fatalf("skip of %s = %+v, err %+v", vendor, a, e)
	}
}

// TestInputLimitSkipsEntry: an entry whose max_input_tokens the input estimate is over gets nothing, not even the
// gate's Allow, and is reported once as a refused context_length attempt; the next entry runs as it would have.
func TestInputLimitSkipsEntry(t *testing.T) {
	g, f := &gate{}, &fakeSend{}
	out := doInput(context.Background(), g, f, 2401, []core.RouteVendor{limited("v1", 2400)}, []core.RouteVendor{rv("v2")})
	if out.err != nil {
		t.Fatalf("err = %v", out.err)
	}
	if !same(f.sent, []string{"v2"}) || g.calls != 1 || g.done != 1 || !same(vendors(out.reported), []string{"v1", "v2"}) {
		t.Fatalf("sent %v, gate calls %d done %d, reported %v", f.sent, g.calls, g.done, vendors(out.reported))
	}
	checkSkip(t, out.reported[0], "v1", "2401", "2400")
	if out.reported[0].Target.Tier != 0 || out.reported[1].Target.Tier != 1 || out.reported[1].Err != nil {
		t.Fatalf("reported %+v", out.reported)
	}

	// At the limit the entry takes the input.
	g, f = &gate{}, &fakeSend{}
	out = doInput(context.Background(), g, f, 2400, []core.RouteVendor{limited("v1", 2400)}, []core.RouteVendor{rv("v2")})
	if out.err != nil || !same(f.sent, []string{"v1"}) || len(out.reported) != 1 {
		t.Fatalf("at the limit: err %v, sent %v, reported %d", out.err, f.sent, len(out.reported))
	}

	// A call that is not a chat estimates 0, which no limit skips.
	g, f = &gate{}, &fakeSend{}
	out = doInput(context.Background(), g, f, 0, []core.RouteVendor{limited("v1", 1)})
	if out.err != nil || !same(f.sent, []string{"v1"}) {
		t.Fatalf("estimate 0: err %v, sent %v", out.err, f.sent)
	}
}

// TestInputLimitUnset: with no max_input_tokens on any entry, however large the input, the route runs as before.
func TestInputLimitUnset(t *testing.T) {
	g := &gate{}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {{Kind: core.ErrContextLength, HTTPStatus: 400}}}}
	out := doInput(context.Background(), g, f, 10_000_000, []core.RouteVendor{rv("v1"), rv("v2")})
	if out.err != nil || !same(f.sent, []string{"v1", "v2"}) || g.calls != 2 {
		t.Fatalf("err %v, sent %v, gate calls %d", out.err, f.sent, g.calls)
	}
	if e := out.reported[0].Err; e == nil || e.NotSent || e.OverInput {
		t.Fatalf("the vendor's own context_length: %+v", e)
	}
}

// TestInputLimitIgnoresRules: the skip moves on to the next vendor whatever the entry's rule for context_length
// says: a retry would skip again, and a stop or next_tier would leave out entries that take the input.
func TestInputLimitIgnoresRules(t *testing.T) {
	for _, action := range []core.Action{core.ActionRetry, core.ActionStop, core.ActionNextTier} {
		t.Run(string(action), func(t *testing.T) {
			v1 := limited("v1", 100)
			v1.On = map[core.ErrorKind]core.Action{core.ErrContextLength: action}
			g, f := &gate{}, &fakeSend{}
			out := doInput(context.Background(), g, f, 101, []core.RouteVendor{v1, rv("v2")}, []core.RouteVendor{rv("v3")})
			if out.err != nil || !same(f.sent, []string{"v2"}) || !same(vendors(out.reported), []string{"v1", "v2"}) {
				t.Fatalf("err %v, sent %v, reported %v", out.err, f.sent, vendors(out.reported))
			}
		})
	}
}

// TestInputLimitAllSkipped: when every entry is skipped, nothing is sent and the call answers context_length, the
// error a vendor that refused the input itself would give, naming each skip.
func TestInputLimitAllSkipped(t *testing.T) {
	g, f := &gate{}, &fakeSend{}
	out := doInput(context.Background(), g, f, 5000, []core.RouteVendor{limited("v1", 2400)}, []core.RouteVendor{limited("v2", 4000)})
	var ve *core.VendorError
	if !errors.As(out.err, &ve) || ve.Kind != core.ErrContextLength || ve.HTTPStatus != 0 {
		t.Fatalf("err = %v", out.err)
	}
	if !strings.Contains(ve.Message, "max_input_tokens of 4000") || !strings.Contains(ve.Message, "tried v1: context_length, v2: context_length") {
		t.Fatalf("message %q", ve.Message)
	}
	if len(f.sent) != 0 || g.calls != 0 || len(out.reported) != 2 {
		t.Fatalf("sent %v, gate calls %d, reported %d", f.sent, g.calls, len(out.reported))
	}
	checkSkip(t, out.reported[0], "v1", "5000", "2400")
	checkSkip(t, out.reported[1], "v2", "5000", "4000")

	// One entry: its own skip, as it is.
	out = doInput(context.Background(), &gate{}, &fakeSend{}, 5000, []core.RouteVendor{limited("v1", 2400)})
	if !errors.As(out.err, &ve) || ve != out.reported[0].Err {
		t.Fatalf("one entry: err %v, reported %+v", out.err, out.reported)
	}
}

// TestInputLimitOtherErrorsWin: a skip is the call's error only when it is all there is. A vendor that failed or was
// refused for another reason might take the input, so its error wins, sent or not, in any order.
func TestInputLimitOtherErrorsWin(t *testing.T) {
	// Sent and failed after a skip.
	f := &fakeSend{queue: map[string][]*core.VendorError{"v2": {{Kind: core.ErrServer, HTTPStatus: 500, Message: "boom"}}}}
	out := doInput(context.Background(), &gate{}, f, 500, []core.RouteVendor{limited("v1", 100)}, []core.RouteVendor{rv("v2")})
	var ve *core.VendorError
	if !errors.As(out.err, &ve) || ve.Kind != core.ErrServer || ve.HTTPStatus != 500 || ve.Message != "boom; tried v1: context_length, v2: server_error" {
		t.Fatalf("skip then 500: err %v", out.err)
	}

	// Refused by the gate before or after a skip: an open circuit can close, so the call says when to retry.
	open := &core.VendorError{Kind: core.ErrCircuitOpen, Message: "circuit open"}
	for _, tiers := range [][][]core.RouteVendor{
		{{rv("v1")}, {limited("v2", 100)}},
		{{limited("v1", 100)}, {rv("v2")}},
	} {
		g := &gate{refuse: map[string]*core.VendorError{"v1": open, "v2": open}}
		out := doInput(context.Background(), g, &fakeSend{}, 500, tiers...)
		if !errors.As(out.err, &ve) || ve.Kind != core.ErrCircuitOpen {
			t.Fatalf("open circuit and a skip: err %v", out.err)
		}
	}
}

// TestInputLimitStopped: entries skipped for the input were never tried, so a call whose context ends after them
// answers as one that ended before any attempt, not context_length.
func TestInputLimitStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	snap, r := world([]core.RouteVendor{limited("v1", 100)}, []core.RouteVendor{rv("v2")})
	f := &fakeSend{}
	var reported []core.Attempt
	err := (&route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }}).Do(ctx, snap, r, core.RouteHints{InputEstimate: 101}, f.send,
		func(a core.Attempt) { reported = append(reported, a); cancel() })
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrCanceled || len(f.sent) != 0 || len(reported) != 1 {
		t.Fatalf("err %v, sent %v, reported %d", err, f.sent, len(reported))
	}
}

// TestInputLimitBeatsSettledRefusals: a skip loses only to an error a retry can change or to a vendor's own answer.
// A refusal bobr or the adapter made before sending (NotSent) of a kind no retry changes, or a fast entry's speed
// decline, says nothing about the input, so the skip's context_length answers: it points the caller at the input,
// and a retry would not help. A vendor's own answer of a settled kind still wins.
func TestInputLimitBeatsSettledRefusals(t *testing.T) {
	refusals := map[string]*core.VendorError{
		"unavailable":    {Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: cannot send this shape"},
		"privacy":        {Kind: core.ErrPrivacy, NotSent: true, Message: "bobr: no vendor meets the privacy requirement"},
		"bad_request":    {Kind: core.ErrBadRequest, NotSent: true, Message: "bobr: cannot relay"},
		"speed declined": {Kind: core.ErrUnavailable, Declined: core.DeclinedSpeed, HTTPStatus: 400, Message: "no fast mode"},
	}
	for name, refusal := range refusals {
		for _, skipFirst := range []bool{false, true} {
			f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {refusal}}}
			v1 := rv("v1")
			v1.On = map[core.ErrorKind]core.Action{refusal.Kind: core.ActionNextTier} // bad_request stops by default
			tiers := [][]core.RouteVendor{{v1}, {limited("v2", 100)}}
			if skipFirst {
				tiers = [][]core.RouteVendor{{limited("v2", 100)}, {v1}}
			}
			out := doInput(context.Background(), &gate{}, f, 500, tiers...)
			var ve *core.VendorError
			if !errors.As(out.err, &ve) || ve.Kind != core.ErrContextLength || ve.Declined != "" || !strings.Contains(ve.Message, "max_input_tokens of 100") {
				t.Fatalf("%s, skip first %v: err %v", name, skipFirst, out.err)
			}
		}
	}

	// A vendor's own answer of a settled kind, with its HTTP status, is still the call's error.
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {{Kind: core.ErrUnavailable, HTTPStatus: 404, Message: "no such model"}}}}
	out := doInput(context.Background(), &gate{}, f, 500, []core.RouteVendor{rv("v1")}, []core.RouteVendor{limited("v2", 100)})
	var ve *core.VendorError
	if !errors.As(out.err, &ve) || ve.Kind != core.ErrUnavailable || ve.HTTPStatus != 404 {
		t.Fatalf("a vendor's 404, then a skip: err %v", out.err)
	}
}
