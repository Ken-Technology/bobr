// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/hold"
	"github.com/Ken-Technology/bobr/internal/route"
)

// openGate lets every target through.
type openGate struct{}

func (openGate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	return func(core.Usage, *core.VendorError) {}, nil
}

// TestDeclinedAcrossBudgetPasses: when a budget holds fake-a back or drops it, the call's error keeps the field a
// vendor declined (Declined, which the caller gets as 400 bad_request) only when no vendor of the whole call
// could serve it after a retry, over every run of the route engine. A 5xx in the first run, a hard budget's drop,
// or the call's time running out before the held-back run, each answers by the error's own kind instead, while a
// held-back vendor that declines too, or cannot take the request's shape, keeps it.
func TestDeclinedAcrossBudgetPasses(t *testing.T) {
	declined := func() *core.VendorError {
		return &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	}
	outage := &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "down"}
	shape := &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "the adapter takes no aspect_ratio"}
	const soft, hard = `{"match":{"vendor":["fake-a"]},"limit":3}`, `{"match":{"vendor":["fake-a"]},"limit":3,"hard":true}`
	for _, tc := range []struct {
		name      string
		budget    string
		fail      map[string]*core.VendorError // each vendor's answer
		outOfTime bool                         // the call's time ends during fake-b's try
		tried     []string                     // the vendors tried, in order
		keep      bool                         // the error keeps Declined
	}{
		{"soft, 5xx then held-back decline", soft, map[string]*core.VendorError{"fake-b": outage, "fake-a": declined()}, false, []string{"fake-b", "fake-a"}, false},
		{"soft, decline then held-back decline", soft, map[string]*core.VendorError{"fake-b": declined(), "fake-a": declined()}, false, []string{"fake-b", "fake-a"}, true},
		{"soft, decline then held-back shape skip", soft, map[string]*core.VendorError{"fake-b": declined(), "fake-a": shape}, false, []string{"fake-b", "fake-a"}, true},
		{"soft, decline then out of time", soft, map[string]*core.VendorError{"fake-b": declined(), "fake-a": declined()}, true, []string{"fake-b"}, false},
		{"hard drop, then decline", hard, map[string]*core.VendorError{"fake-b": declined()}, false, []string{"fake-b"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"a-cap": tc.budget})
			e.spend(t, "a-cap", map[string]float64{"": 3})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			send := func(_ context.Context, tg core.Target) core.Attempt {
				if tc.outOfTime {
					cancel()
				}
				return core.Attempt{Target: tg, Err: tc.fail[tg.Vendor]}
			}
			var atts []core.Attempt
			inner := &route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}
			err := e.s.Router(inner).Do(ctx, e.snap(t), e.resolved(t), core.RouteHints{CallID: "c1"}, send,
				func(a core.Attempt) { atts = append(atts, a) })
			var tried []string
			for _, a := range atts {
				tried = append(tried, a.Target.Vendor)
				if want := tc.fail[a.Target.Vendor]; a.Err != want {
					t.Errorf("the attempt on %s reports %+v, want its own error %+v", a.Target.Vendor, a.Err, want)
				}
			}
			if !reflect.DeepEqual(tried, tc.tried) {
				t.Fatalf("tried %v, want %v", tried, tc.tried)
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) {
				t.Fatalf("err %v, want a *core.VendorError", err)
			}
			if got := ve.Declined != ""; got != tc.keep || tc.keep && (ve.Declined != "aspect_ratio" || ve.Kind != core.ErrUnavailable) {
				t.Fatalf("err %#v, want Declined kept %v", ve, tc.keep)
			}
		})
	}
}

// TestDeclinedAfterABudgetSwitch, on the real route engine under route.Rule as the server wires it: a call the
// switch moved to small-1 (BudgetSwitch) left its own model's vendors out for a spent budget, and they may serve it
// once the budget resets. So when every vendor of small-1 declines a field the caller set, the call's error keeps no
// Declined (the caller gets a 5xx, not 400 bad_request). The same call not switched keeps it.
func TestDeclinedAfterABudgetSwitch(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, switched := range []bool{true, false} {
		e := newEnv(t, map[string]string{"big-cap": `{"match":{"operation":["support.big"]},"limit":3,"hard":true,"switch_to":"small-1"}`})
		e.spend(t, "big-cap", map[string]float64{"": 3})
		r := e.resolved(t)
		if switched {
			r.BudgetSwitch = &core.BudgetSwitch{From: "big-1", To: "small-1", Budgets: []string{"big-cap"}}
		}
		send := func(_ context.Context, tg core.Target) core.Attempt { return core.Attempt{Target: tg, Err: declined} }
		var tried []string
		inner := &route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}
		err := route.Rule(e.s.Router(inner)).Do(context.Background(), e.snap(t), r, core.RouteHints{CallID: "c1"}, send,
			func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
		if want := []string{"fake-a", "fake-b"}; !reflect.DeepEqual(tried, want) {
			t.Fatalf("switched %v: tried %v, want %v", switched, tried, want)
		}
		var ve *core.VendorError
		if !errors.As(err, &ve) {
			t.Fatalf("switched %v: err %v, want a *core.VendorError", switched, err)
		}
		if keep := ve.Declined != ""; keep == switched || ve.Kind != core.ErrUnavailable {
			t.Fatalf("switched %v: err %#v, want Declined kept %v", switched, ve, !switched)
		}
	}
}

// TestDeclinedWhenTheTimeEndsAfterTheLastPass: a soft budget holds fake-a back, fake-b declines a field the caller
// set, the held-back pass sends to fake-a, and fake-a declines too. The call's time ends just as fake-a answers,
// after every pass ran. The budget router counts a call whose time ran out as open, so the call's error keeps no
// Declined (the caller gets a 5xx, not 400 bad_request), with route.Rule around the budget router or without it.
// That is an accepted limit: the router does not ask whether the time ran out before a try or after the last one.
func TestDeclinedWhenTheTimeEndsAfterTheLastPass(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	for _, rule := range []bool{false, true} {
		e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
		e.spend(t, "a-cap", map[string]float64{"": 3})
		ctx, cancel := context.WithCancel(context.Background())
		send := func(_ context.Context, tg core.Target) core.Attempt {
			if tg.Vendor == "fake-a" {
				cancel()
			}
			return core.Attempt{Target: tg, Err: declined}
		}
		var r core.Router = e.s.Router(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }})
		if rule {
			r = route.Rule(r)
		}
		var tried []string
		err := r.Do(ctx, e.snap(t), e.resolved(t), core.RouteHints{CallID: "c1"}, send,
			func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
		cancel()
		if want := []string{"fake-b", "fake-a"}; !reflect.DeepEqual(tried, want) {
			t.Fatalf("rule %v: tried %v, want %v", rule, tried, want)
		}
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Declined != "" || ve.Kind != core.ErrUnavailable {
			t.Fatalf("rule %v: err %#v, want a decline without Declined", rule, err)
		}
	}
}

// TestDeclinedWithADroppedEntryTheCallNeverReaches: a hard budget drops fake-a, and fake-b declines a field the
// caller set. A dropped entry counts as open wherever it sits, so the call's error keeps no Declined (the caller
// gets a 5xx, not 400 bad_request), also when fake-b's rule for unavailable is stop and fake-a sits in a later tier,
// or when it is next_tier and fake-a shares fake-b's tier. Those two are an accepted limit: the budget router does
// not ask whether the engine would have reached the entry, so the call errs toward a retry.
func TestDeclinedWithADroppedEntryTheCallNeverReaches(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	b := func(a core.Action) core.RouteVendor {
		rv := core.RouteVendor{Vendor: "fake-b"}
		if a != "" {
			rv.On = map[core.ErrorKind]core.Action{core.ErrUnavailable: a}
		}
		return rv
	}
	a := core.RouteVendor{Vendor: "fake-a"}
	for _, tc := range []struct {
		name  string
		route []core.Tier
	}{
		{"stop before fake-a's tier", []core.Tier{{Vendors: []core.RouteVendor{b(core.ActionStop)}}, {Vendors: []core.RouteVendor{a}}}},
		{"next_tier out of fake-a's tier", []core.Tier{{Vendors: []core.RouteVendor{b(core.ActionNextTier), a}}}},
		{"fake-a's tier walked", []core.Tier{{Vendors: []core.RouteVendor{b("")}}, {Vendors: []core.RouteVendor{a}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3,"hard":true}`})
			e.spend(t, "a-cap", map[string]float64{"": 3})
			r := e.resolved(t)
			r.Model.Route = tc.route
			send := func(_ context.Context, tg core.Target) core.Attempt { return core.Attempt{Target: tg, Err: declined} }
			var tried []string
			err := e.s.Router(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}).Do(context.Background(), e.snap(t), r,
				core.RouteHints{CallID: "c1"}, send, func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
			if want := []string{"fake-b"}; !reflect.DeepEqual(tried, want) {
				t.Fatalf("tried %v, want %v", tried, want)
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Declined != "" || ve.Kind != core.ErrUnavailable {
				t.Fatalf("err %#v, want a decline without Declined", err)
			}
		})
	}
}

// TestDeclinedWithAHeldKeyAndAStopInALaterPass runs route.Rule, the budget router, the real billing hold and the
// route engine, as the server wires them. The route is fake-b and fake-a, then fake-c. fake-c's key is held, and a
// soft budget holds fake-a back. The first pass runs fake-b, which declines a field the caller set, and reaches
// fake-c's tier, which the hold left empty. The held-back pass runs fake-a, which answers bad_request, whose rule is
// stop. fake-c may serve the call once its key is paid, so the call's error keeps no Declined (the caller gets a
// 5xx, not 400 bad_request).
func TestDeclinedWithAHeldKeyAndAStopInALaterPass(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	bad := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "bad request"}
	e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
	e.spend(t, "a-cap", map[string]float64{"": 3})
	snap := withFakeC(e.snap(t))
	eng := &route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}
	h := hold.New(hold.Options{Clock: e.clock, Log: slog.New(slog.DiscardHandler)})
	defer h.Close(context.Background())
	// Hold fake-c's key: one call where fake-c answers that its account has no money.
	billing := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrBilling, HTTPStatus: 402, Message: "no credit"}}
	}
	seed := &core.Resolved{ModelName: "small-1", Model: core.ModelSpec{Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "small-1"}}}}}}
	_ = h.Wrap(eng).Do(context.Background(), snap, seed, core.RouteHints{}, billing, func(core.Attempt) {})

	r := e.resolved(t)
	r.Model.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1"}, {Vendor: "fake-a", VendorModel: "small-1"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "small-1"}}},
	}
	fail := map[string]*core.VendorError{"fake-b": declined, "fake-a": bad, "fake-c": declined}
	send := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, Err: fail[tg.Vendor]}
	}
	var tried []string
	err := route.Rule(e.s.Router(h.Wrap(eng))).Do(context.Background(), snap, r, core.RouteHints{CallID: "c1"}, send,
		func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
	if want := []string{"fake-b", "fake-a"}; !reflect.DeepEqual(tried, want) {
		t.Fatalf("tried %v, want %v", tried, want)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Declined != "" {
		t.Fatalf("err %#v, want no Declined", err)
	}
}

// TestDeclinedWithADroppedEntryAndAStopInALaterPass: the route is fake-b and fake-a, then fake-c. A hard budget drops
// fake-c and a soft one holds fake-a back. The first pass runs fake-b, which declines a field the caller set, and
// reaches fake-c's tier, which the drop left empty. fake-c may serve the call once its budget resets, so the call's
// error keeps no Declined, with route.Rule around the budget router or without it, whatever fake-a answers in the
// held-back pass: its own bad_request (a 400 by its own kind), or a decline of the field too (a 5xx, not 400
// bad_request).
func TestDeclinedWithADroppedEntryAndAStopInALaterPass(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	bad := &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "bad request"}
	for _, tc := range []struct {
		name  string
		fakeA *core.VendorError
	}{
		{"fake-a stops", bad},
		{"fake-a declines", declined},
	} {
		for _, rule := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, rule %v", tc.name, rule), func(t *testing.T) {
				e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`,
					"c-cap": `{"match":{"vendor":["fake-c"]},"limit":3,"hard":true}`})
				e.spend(t, "a-cap", map[string]float64{"": 3})
				e.spend(t, "c-cap", map[string]float64{"": 3})
				r := e.resolved(t)
				r.Model.Route = []core.Tier{
					{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1"}, {Vendor: "fake-a", VendorModel: "small-1"}}},
					{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "small-1"}}},
				}
				fail := map[string]*core.VendorError{"fake-b": declined, "fake-a": tc.fakeA, "fake-c": declined}
				send := func(_ context.Context, tg core.Target) core.Attempt {
					return core.Attempt{Target: tg, Err: fail[tg.Vendor]}
				}
				var rt core.Router = e.s.Router(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }})
				if rule {
					rt = route.Rule(rt)
				}
				var tried []string
				err := rt.Do(context.Background(), withFakeC(e.snap(t)), r, core.RouteHints{CallID: "c1"}, send,
					func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
				if want := []string{"fake-b", "fake-a"}; !reflect.DeepEqual(tried, want) {
					t.Fatalf("tried %v, want %v", tried, want)
				}
				var ve *core.VendorError
				if !errors.As(err, &ve) || ve.Declined != "" || ve.Kind != tc.fakeA.Kind {
					t.Fatalf("err %#v, want fake-a's kind %s without Declined", err, tc.fakeA.Kind)
				}
			})
		}
	}
}

// TestDeclinedByEveryVendorWithNoneLeftOut, on the real route engine under route.Rule as the server wires it: a soft
// budget holds fake-a back, so the call runs fake-b, then fake-a in the held-back pass. Both decline a field the
// caller set and no vendor was left out, so the call's error keeps Declined (the caller gets 400 bad_request).
func TestDeclinedByEveryVendorWithNoneLeftOut(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
	e.spend(t, "a-cap", map[string]float64{"": 3})
	send := func(_ context.Context, tg core.Target) core.Attempt { return core.Attempt{Target: tg, Err: declined} }
	var tried []string
	r := route.Rule(e.s.Router(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}))
	err := r.Do(context.Background(), e.snap(t), e.resolved(t), core.RouteHints{CallID: "c1"}, send,
		func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
	if want := []string{"fake-b", "fake-a"}; !reflect.DeepEqual(tried, want) {
		t.Fatalf("tried %v, want %v", tried, want)
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Declined != "aspect_ratio" || ve.Kind != core.ErrUnavailable {
		t.Fatalf("err %#v, want a decline with Declined aspect_ratio", err)
	}
}

// TestSoftHeldBackPastADeclineWithAStopRule, on the real route engine under route.Rule as the server wires it: the
// route is fake-b, then fake-a, and fake-b's rule for unavailable is stop. A soft budget holds fake-a back, so the
// first pass runs fake-b alone, which declines a field the caller set. The decline came from the caller's request,
// not fake-b's health, so it moves on whatever fake-b's rule says: the held-back pass runs fake-a, which serves the
// call. A soft budget never makes a call fail.
func TestSoftHeldBackPastADeclineWithAStopRule(t *testing.T) {
	declined := &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio", Message: "Unknown parameter"}
	e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
	e.spend(t, "a-cap", map[string]float64{"": 3})
	r := e.resolved(t)
	r.Model.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1", On: map[core.ErrorKind]core.Action{core.ErrUnavailable: core.ActionStop}}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}},
	}
	send := func(_ context.Context, tg core.Target) core.Attempt {
		if tg.Vendor == "fake-b" {
			return core.Attempt{Target: tg, Err: declined}
		}
		return core.Attempt{Target: tg}
	}
	var tried []string
	rt := route.Rule(e.s.Router(&route.Engine{Gate: openGate{}, Rand: func() float64 { return 0 }}))
	err := rt.Do(context.Background(), e.snap(t), r, core.RouteHints{CallID: "c1"}, send,
		func(a core.Attempt) { tried = append(tried, a.Target.Vendor) })
	if want := []string{"fake-b", "fake-a"}; err != nil || !reflect.DeepEqual(tried, want) {
		t.Fatalf("tried %v, err %v; want %v and a success", tried, err, want)
	}
}

// withFakeC is a copy of snap that also holds vendor fake-c.
func withFakeC(snap *core.Snapshot) *core.Snapshot {
	out := *snap
	out.Vendors = maps.Clone(snap.Vendors)
	out.Vendors["fake-c"] = core.VendorSpec{Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}
	return &out
}
