// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sessionpin

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeClock is a clock the test moves by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// script is what the fake inner router does in one call: each entry in fail fails with that kind (a
// circuit_open one is refused, with no send), every other entry succeeds, and during runs inside the call,
// before its first attempt is reported. An entry is named as routeNames names it.
type script struct {
	fail      map[string]core.ErrorKind
	reserve   map[string]bool // entries the route's reserve skips: reported, never sent
	entryRate map[string]bool // entries whose rate limit at entry refuses the try: reported, never sent
	during    func()
}

// seen is what the fake inner router got in one call.
type seen struct {
	res      *core.Resolved
	route    [][]string     // the vendors of res.Model.Route, by tier
	ctxState *callState     // the call state of the context Do got
	reported []core.Attempt // the attempts as the inner router reported them, before the wrapper's tier mapping
	hints    core.RouteHints
}

// fakeInner walks the route it gets in order, as a route engine does, and pops one script per call.
type fakeInner struct {
	scripts []script
	calls   []*seen
}

func (f *fakeInner) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	var sc script
	if len(f.scripts) > 0 {
		sc, f.scripts = f.scripts[0], f.scripts[1:]
	}
	s := &seen{res: res, route: routeNames(res.Model.Route), ctxState: stateFrom(ctx), hints: h}
	f.calls = append(f.calls, s)
	report := func(att core.Attempt) {
		if sc.during != nil {
			d := sc.during
			sc.during = nil
			d()
		}
		s.reported = append(s.reported, att)
		onAttempt(att)
	}
	var last error = core.Errorf(core.ErrInvalid, "model %s has no route", res.ModelName)
	for i, tier := range res.Model.Route {
		for _, rv := range tier.Vendors {
			t := core.Target{Project: snap.Project, Model: res.ModelName, Vendor: rv.Vendor, Route: rv, Tier: i}
			kind := sc.fail[entryName(rv)]
			if sc.reserve[entryName(rv)] {
				ve := &core.VendorError{Kind: core.ErrTimeout, Reserve: true}
				report(core.Attempt{Target: t, Err: ve})
				last = ve
				continue
			}
			if sc.entryRate[entryName(rv)] {
				ve := &core.VendorError{Kind: core.ErrLimited, NotSent: true, EntryRate: true}
				report(core.Attempt{Target: t, Err: ve})
				last = ve
				continue
			}
			if kind == core.ErrCircuitOpen {
				ve := &core.VendorError{Kind: kind}
				report(core.Attempt{Target: t, Err: ve})
				last = ve
				continue
			}
			// A real engine may give send a context of its own, made from the one it got.
			sctx, cancel := context.WithCancel(ctx)
			att := send(sctx, t)
			cancel()
			if kind != "" {
				att.Err = &core.VendorError{Kind: kind}
			}
			report(att)
			if att.Err == nil {
				return nil
			}
			last = att.Err
		}
	}
	return last
}

func routeOf(tiers ...[]string) []core.Tier {
	out := make([]core.Tier, len(tiers))
	for i, names := range tiers {
		for _, n := range names {
			out[i].Vendors = append(out[i].Vendors, core.RouteVendor{Vendor: n, VendorModel: n + "-model", Weight: 2,
				On: map[core.ErrorKind]core.Action{core.ErrServer: core.ActionNextVendor}})
		}
	}
	return out
}

func routeNames(route []core.Tier) [][]string {
	out := [][]string{}
	for _, tier := range route {
		names := []string{}
		for _, rv := range tier.Vendors {
			names = append(names, entryName(rv))
		}
		out = append(out, names)
	}
	return out
}

// entryName is an entry's vendor, and "/" and its credential when it runs on a tenant key.
func entryName(rv core.RouteVendor) string {
	if rv.Credential != "" {
		return rv.Vendor + "/" + rv.Credential
	}
	return rv.Vendor
}

func cloneRoute(route []core.Tier) []core.Tier {
	out := make([]core.Tier, len(route))
	for i, tier := range route {
		out[i].Vendors = slices.Clone(tier.Vendors)
	}
	return out
}

func resolvedWith(route []core.Tier) *core.Resolved {
	return &core.Resolved{ModelName: "m", Model: core.ModelSpec{Route: route}}
}

var testSnap = &core.Snapshot{Project: "p"}

// okSend is a send that succeeds and records the call state of the context it got.
func okSend(states *[]*callState) core.Send {
	return func(ctx context.Context, t core.Target) core.Attempt {
		if states != nil {
			*states = append(*states, stateFrom(ctx))
		}
		return core.Attempt{Target: t}
	}
}

// pinTest is a router over a fake inner router and a fake clock.
func pinTest(scripts ...script) (*Router, *fakeInner, *fakeClock) {
	inner := &fakeInner{scripts: scripts}
	clock := &fakeClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	return New(inner, clock), inner, clock
}

// run makes one call through r and returns the attempts the caller's onAttempt got.
func run(t *testing.T, r *Router, res *core.Resolved, h core.RouteHints) ([]core.Attempt, error) {
	t.Helper()
	var got []core.Attempt
	err := r.Do(context.Background(), testSnap, res, h, okSend(nil), func(a core.Attempt) { got = append(got, a) })
	return got, err
}

func wantPin(t *testing.T, r *Router, id, vendor string, tier int) {
	t.Helper()
	wantTenantPin(t, r, "", id, vendor, "", tier)
}

func wantNoPin(t *testing.T, r *Router, id string) {
	t.Helper()
	wantNoTenantPin(t, r, "", id)
}

// wantTenantPin checks tenant's pin of id: vendor on cred ("" for the operator's key), at tier.
func wantTenantPin(t *testing.T, r *Router, tenant, id, vendor, cred string, tier int) {
	t.Helper()
	v, c, i, ok := r.Pinned("p", "m", tenant, id)
	if !ok || v != vendor || c != cred || i != tier {
		t.Fatalf("pin of %q for %q = %q/%q tier %d (%v), want %q/%q tier %d", id, tenant, v, c, i, ok, vendor, cred, tier)
	}
}

func wantNoTenantPin(t *testing.T, r *Router, tenant, id string) {
	t.Helper()
	if v, c, i, ok := r.Pinned("p", "m", tenant, id); ok {
		t.Fatalf("pin of %q for %q = %q/%q tier %d, want none", id, tenant, v, c, i)
	}
}

func TestNoSessionNoKey(t *testing.T) {
	r, inner, _ := pinTest()
	res := resolvedWith(routeOf([]string{"v1"}, []string{"v2"}))
	if _, err := run(t, r, res, core.RouteHints{}); err != nil {
		t.Fatal(err)
	}
	if inner.calls[0].res != res {
		t.Fatal("the inner router did not get the caller's *core.Resolved")
	}
	if inner.calls[0].ctxState != nil {
		t.Fatal("a call with no session and no cache key has a call state")
	}
	if len(r.pins) != 0 {
		t.Fatalf("pins = %v", r.pins)
	}
}

func TestPrefixPin(t *testing.T) {
	r, inner, _ := pinTest()
	var states []*callState
	res := resolvedWith(routeOf([]string{"v1"}, []string{"v2"}))
	res.Model.Capabilities.PromptCache = true
	err := r.Do(context.Background(), testSnap, res, core.RouteHints{CacheKey: "abc"}, okSend(&states), func(core.Attempt) {})
	if err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "prefix:abc", "v1", 0)
	wantNoPin(t, r, "abc")
	if len(states) != 1 || states[0] == nil || states[0].key != "" || !states[0].modelCache || inner.calls[0].ctxState != states[0] {
		t.Fatalf("call state = %+v", states)
	}
}

func TestPinMovesAndMapsTiers(t *testing.T) {
	r, inner, _ := pinTest(
		script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}},
		script{fail: map[string]core.ErrorKind{"v2": core.ErrServer}},
	)
	route := routeOf([]string{"v1"}, []string{"v2"})
	before := cloneRoute(route)
	h := core.RouteHints{SessionID: "s-1"}

	// First call: v1 fails, v2 serves and is pinned at tier 1.
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v2", 1)

	// Second call: v2 goes first, alone, and the emptied tier 1 is left out.
	got, err := run(t, r, resolvedWith(route), h)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"v2"}, {"v1"}}; !reflect.DeepEqual(inner.calls[1].route, want) {
		t.Fatalf("pinned route = %v, want %v", inner.calls[1].route, want)
	}
	rep := inner.calls[1].reported
	if len(rep) != 2 || rep[0].Target.Tier != 0 || rep[1].Target.Tier != 1 {
		t.Fatalf("the inner router reported %+v", rep)
	}
	if len(got) != 2 || got[0].Target.Vendor != "v2" || got[0].Target.Tier != 1 || got[1].Target.Vendor != "v1" || got[1].Target.Tier != 0 {
		t.Fatalf("the caller got %+v", got)
	}
	// The pinned route vendor keeps its own settings.
	if rv := inner.calls[1].res.Model.Route[0].Vendors[0]; !reflect.DeepEqual(rv, route[1].Vendors[0]) {
		t.Fatalf("pinned route vendor = %+v", rv)
	}
	// v2 failed, so the pin ended, and v1 served, so the pin is on v1 now.
	wantPin(t, r, "s-1", "v1", 0)
	if !reflect.DeepEqual(route, before) {
		t.Fatalf("the original route changed: %+v", route)
	}
}

// TestPinOnTheLastTierDropsTheReserve: a pin on an entry of the route's last tier moves it first, so the reserve
// kept for that tier is dropped and the pinned entry has the call's whole deadline. A pin on an earlier tier
// leaves the last tier last, and keeps the reserve.
func TestPinOnTheLastTierDropsTheReserve(t *testing.T) {
	r, inner, _ := pinTest(
		script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}},
		script{fail: map[string]core.ErrorKind{"v2": core.ErrServer}},
		script{},
	)
	route := routeOf([]string{"v1"}, []string{"v2"})
	h := core.RouteHints{SessionID: "s-1", Reserve: 3 * time.Second}
	for range 3 {
		if _, err := run(t, r, resolvedWith(route), h); err != nil {
			t.Fatal(err)
		}
	}
	// The first call pinned v2, of the last tier; the second ran it first, and pinned v1, which the third ran first.
	if got := []time.Duration{inner.calls[0].hints.Reserve, inner.calls[1].hints.Reserve, inner.calls[2].hints.Reserve}; !slices.Equal(got,
		[]time.Duration{3 * time.Second, 0, 3 * time.Second}) {
		t.Fatalf("reserves %v", got)
	}
	if !reflect.DeepEqual(inner.calls[2].route, [][]string{{"v1"}, {"v2"}}) {
		t.Fatalf("third route %v", inner.calls[2].route)
	}
}

func TestPinInTheMiddleOfATier(t *testing.T) {
	r, inner, _ := pinTest(
		script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}},
		script{},
	)
	route := routeOf([]string{"v1", "v2", "v3"})
	before := cloneRoute(route)
	res := resolvedWith(route)
	h := core.RouteHints{SessionID: "s-1"}
	if _, err := run(t, r, res, h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v2", 0)
	if _, err := run(t, r, res, h); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"v2"}, {"v1", "v3"}}; !reflect.DeepEqual(inner.calls[1].route, want) {
		t.Fatalf("pinned route = %v, want %v", inner.calls[1].route, want)
	}
	if inner.calls[1].res == res {
		t.Fatal("the inner router got the caller's *core.Resolved, not a copy")
	}
	if !reflect.DeepEqual(route, before) || !reflect.DeepEqual(res.Model.Route, before) {
		t.Fatalf("the original route changed: %+v", route)
	}
}

func TestPinnedVendorLeftTheRoute(t *testing.T) {
	r, inner, _ := pinTest(
		script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}},
		script{during: func() {}},
	)
	h := core.RouteHints{SessionID: "s-1"}
	if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"}, []string{"v2"})), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v2", 1)

	route := routeOf([]string{"v1"}, []string{"v3"})
	res := resolvedWith(route)
	// The pin is gone before the first attempt.
	inner.scripts[0].during = func() { wantNoPin(t, r, "s-1") }
	if _, err := run(t, r, res, h); err != nil {
		t.Fatal(err)
	}
	if inner.calls[1].res != res || !reflect.DeepEqual(inner.calls[1].route, [][]string{{"v1"}, {"v3"}}) {
		t.Fatalf("the inner router got %v", inner.calls[1].route)
	}
	wantPin(t, r, "s-1", "v1", 0)
}

func TestPinnedVendorFoundInAnotherTier(t *testing.T) {
	r, inner, _ := pinTest()
	h := core.RouteHints{SessionID: "s-1"}
	if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"}, []string{"v2"})), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v1", 0)
	// The route is turned around: v1 is now in tier 1, and the call still goes to v1 first.
	got, err := run(t, r, resolvedWith(routeOf([]string{"v2"}, []string{"v1"})), h)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inner.calls[1].route, [][]string{{"v1"}, {"v2"}}) || len(got) != 1 || got[0].Target.Tier != 1 {
		t.Fatalf("route %v, attempts %+v", inner.calls[1].route, got)
	}
	wantPin(t, r, "s-1", "v1", 1)
}

func TestPinEndsOnRefusal(t *testing.T) {
	r, _, _ := pinTest(
		script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}},
		script{fail: map[string]core.ErrorKind{"v2": core.ErrCircuitOpen, "v1": core.ErrServer}},
	)
	h := core.RouteHints{SessionID: "s-1"}
	route := routeOf([]string{"v1"}, []string{"v2"})
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v2", 1)
	if _, err := run(t, r, resolvedWith(route), h); err == nil {
		t.Fatal("a call where every target failed returned nil")
	}
	wantNoPin(t, r, "s-1")
}

// TestPinStaysWhenTheReserveSkipsIt: a pinned entry the route's reserve skipped or cut was not the vendor's
// failure, so the pin stays.
func TestPinStaysWhenTheReserveSkipsIt(t *testing.T) {
	r, _, _ := pinTest(
		script{},
		script{reserve: map[string]bool{"v1": true}, fail: map[string]core.ErrorKind{"v2": core.ErrServer}},
	)
	h := core.RouteHints{SessionID: "s-1"}
	route := routeOf([]string{"v1"}, []string{"v2"})
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, r, resolvedWith(route), h); err == nil {
		t.Fatal("a failed call returned nil")
	}
	wantPin(t, r, "s-1", "v1", 0)
}

// TestPinStaysWhenAPoolPassesOverAFullEntry: the pinned entry's rate limit at entry was full for one call at its start
// (RouteHints.RateFull), and a pool left it out of the call's route. The call runs on the route it got, the entry that
// serves it is not pinned, and the pin stays: the next call, whose route has the entry again, tries it first. An entry
// that left the route without being full still ends the pin.
func TestPinStaysWhenAPoolPassesOverAFullEntry(t *testing.T) {
	r, inner, clock := pinTest()
	h := core.RouteHints{SessionID: "s-1"}
	route := routeOf([]string{"v1"}, []string{"v2"})
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v1", 0)

	clock.add(4 * time.Minute)
	full := h
	full.RateFull = []core.RouteVendor{route[0].Vendors[0]}
	got, err := run(t, r, resolvedWith(routeOf(nil, []string{"v2"})), full)
	if err != nil || len(got) != 1 || got[0].Target.Vendor != "v2" {
		t.Fatalf("full: attempts %+v, err %v", got, err)
	}
	wantPin(t, r, "s-1", "v1", 0)
	clock.add(2 * time.Minute) // the call that passed over it did not move the pin's expiry either
	wantNoPin(t, r, "s-1")

	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	got, err = run(t, r, resolvedWith(routeOf(nil, []string{"v2"})), full)
	if err != nil || len(got) != 1 {
		t.Fatalf("full again: attempts %+v, err %v", got, err)
	}
	got, err = run(t, r, resolvedWith(route), h)
	if err != nil || len(got) != 1 || got[0].Target.Vendor != "v1" || !reflect.DeepEqual(inner.calls[4].route, [][]string{{"v1"}, {"v2"}}) {
		t.Fatalf("back: route %v, attempts %+v, err %v", inner.calls[4].route, got, err)
	}
	wantPin(t, r, "s-1", "v1", 0)

	if _, err := run(t, r, resolvedWith(routeOf(nil, []string{"v2"})), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v2", 1)
}

// TestPinMovesWhenItsEntryIsLeftOutForInput: max_input_tokens left the pinned entry out of the call's route, as it
// does for a session whose input outgrew the entry. That entry cannot take the session's longer calls again, so the
// pin moves to the entry that serves the call, and the session's next calls go there.
func TestPinMovesWhenItsEntryIsLeftOutForInput(t *testing.T) {
	r, inner, _ := pinTest()
	h := core.RouteHints{SessionID: "s-1"}
	if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"}, []string{"v2", "v3"})), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v1", 0)
	long := routeOf(nil, []string{"v2", "v3"}) // v1 left out, its tier kept empty
	got, err := run(t, r, resolvedWith(long), h)
	if err != nil || len(got) != 1 || got[0].Target.Vendor != "v2" {
		t.Fatalf("long: attempts %+v, err %v", got, err)
	}
	wantPin(t, r, "s-1", "v2", 1)
	if got, err := run(t, r, resolvedWith(long), h); err != nil || got[0].Target.Vendor != "v2" ||
		!reflect.DeepEqual(inner.calls[2].route, [][]string{{"v2"}, {"v3"}}) {
		t.Fatalf("next long: route %v, attempts %+v, err %v", inner.calls[2].route, got, err)
	}
}

// TestPinStaysWhenItsEntryRateIsFull: the pinned entry's rate limit at entry refused the try (EntryRate). That is the
// call's bucket, not the entry's state: the pin stays, the entry that served the call is not pinned, and the next
// call tries the pinned entry first again, even when the pin would have expired in between.
func TestPinStaysWhenItsEntryRateIsFull(t *testing.T) {
	r, inner, clock := pinTest(
		script{},
		script{entryRate: map[string]bool{"v1": true}},
		script{entryRate: map[string]bool{"v1": true}, during: func() {}},
	)
	h := core.RouteHints{SessionID: "s-1"}
	route := routeOf([]string{"v1"}, []string{"v2"})
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	got, err := run(t, r, resolvedWith(route), h)
	if err != nil || len(got) != 2 || got[0].Target.Vendor != "v1" || got[1].Target.Vendor != "v2" {
		t.Fatalf("full: attempts %+v, err %v", got, err)
	}
	wantPin(t, r, "s-1", "v1", 0)

	// The pin expires while the call runs: the entry that serves it is still not pinned.
	inner.scripts[0].during = func() { clock.add(ShortTTL) }
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	wantNoPin(t, r, "s-1")
	if got, err := run(t, r, resolvedWith(route), h); err != nil || got[0].Target.Vendor != "v1" {
		t.Fatalf("back: attempts %+v, err %v", got, err)
	}
	wantPin(t, r, "s-1", "v1", 0)
}

func TestPinStaysWhenTheCallerGivesUp(t *testing.T) {
	r, _, _ := pinTest(
		script{},
		script{fail: map[string]core.ErrorKind{"v1": core.ErrCanceled, "v2": core.ErrCanceled}},
	)
	h := core.RouteHints{SessionID: "s-1"}
	route := routeOf([]string{"v1"}, []string{"v2"})
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, r, resolvedWith(route), h); err == nil {
		t.Fatal("a canceled call returned nil")
	}
	wantPin(t, r, "s-1", "v1", 0)
}

func TestFirstSuccessWins(t *testing.T) {
	route := routeOf([]string{"v1"}, []string{"v2"})
	h := core.RouteHints{CacheKey: "k"}
	var r *Router
	var errA error
	r, _, _ = pinTest(
		// Call B: v1 fails, v2 serves. Before B reports anything, call A runs and succeeds on v1.
		script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}, during: func() {
			wantNoPin(t, r, "prefix:k")
			errA = r.Do(context.Background(), testSnap, resolvedWith(route), h, okSend(nil), func(core.Attempt) {})
			wantPin(t, r, "prefix:k", "v1", 0)
		}},
		script{}, // call A
	)
	if _, errB := run(t, r, resolvedWith(route), h); errB != nil || errA != nil {
		t.Fatalf("A: %v, B: %v", errA, errB)
	}
	wantPin(t, r, "prefix:k", "v1", 0)
}

func TestPinExpires(t *testing.T) {
	r, inner, clock := pinTest()
	h := core.RouteHints{SessionID: "s-1"}
	if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"}, []string{"v2"})), h); err != nil {
		t.Fatal(err)
	}
	wantPin(t, r, "s-1", "v1", 0)
	clock.add(ShortTTL + time.Second)
	wantNoPin(t, r, "s-1")
	if _, err := run(t, r, resolvedWith(routeOf([]string{"v2"}, []string{"v1"})), h); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inner.calls[1].route, [][]string{{"v2"}, {"v1"}}) {
		t.Fatalf("after the pin expired the route was %v", inner.calls[1].route)
	}
	wantPin(t, r, "s-1", "v2", 0)
}

func TestLongCachePinsLonger(t *testing.T) {
	r, _, clock := pinTest()
	ad := CacheKeys(&fakeAdapter{name: "anthropic"})
	req := &core.Request{
		System:   []core.ContentPart{{Type: core.PartText, Text: "Long rules.", Cache: &core.CacheHint{TTLSeconds: 3600}}},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}},
	}
	send := func(ctx context.Context, t core.Target) core.Attempt {
		if _, err := ad.Chat(ctx, t, req); err != nil {
			return core.Attempt{Target: t, Err: &core.VendorError{Kind: core.ErrServer}}
		}
		return core.Attempt{Target: t}
	}
	err := r.Do(context.Background(), testSnap, resolvedWith(routeOf([]string{"v1"})), core.RouteHints{SessionID: "s-1"}, send, func(core.Attempt) {})
	if err != nil {
		t.Fatal(err)
	}
	clock.add(ShortTTL + time.Second)
	wantPin(t, r, "s-1", "v1", 0)
	clock.add(LongTTL - ShortTTL)
	wantNoPin(t, r, "s-1")
}

func TestMaxPins(t *testing.T) {
	r, _, _ := pinTest()
	r.Max = 2
	for _, s := range []string{"s-1", "s-2", "s-3"} {
		if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"})), core.RouteHints{SessionID: s}); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.pins) != 2 {
		t.Fatalf("%d pins", len(r.pins))
	}
	wantPin(t, r, "s-3", "v1", 0)
	// A full map drops the expired pins first: all three of them, not one at random. The count is read
	// before Pinned, which deletes an expired pin itself.
	r2, _, clock := pinTest()
	r2.Max = 4
	pinSessions(t, r2, "s-1", "s-2", "s-3")
	clock.add(ShortTTL + time.Second)
	pinSessions(t, r2, "s-4", "s-5")
	if len(r2.pins) != 2 {
		t.Fatalf("%d pins after the expired ones went, want 2", len(r2.pins))
	}
	wantPin(t, r2, "s-4", "v1", 0)
	wantPin(t, r2, "s-5", "v1", 0)
}

// A map full of live pins looks for expired ones at most once a second: in between, a new pin deletes one
// pin and walks no further, so a client that makes a new session on every call cannot hold the lock.
func TestFullMapSweepsOnceASecond(t *testing.T) {
	r, _, clock := pinTest()
	r.Max = 4
	pinSessions(t, r, "s-1", "s-2", "s-3", "s-4")
	clock.add(ShortTTL - 500*time.Millisecond)
	pinSessions(t, r, "s-5") // full: sweeps, finds nothing expired, deletes one pin
	clock.add(600 * time.Millisecond)
	// Three of s-1 to s-4 are left and have expired, but the last sweep was 600ms ago.
	pinSessions(t, r, "s-6")
	if len(r.pins) != 4 {
		t.Fatalf("%d pins, want 4: a new pin within a second of a sweep deletes one and sweeps no more", len(r.pins))
	}
	clock.add(400 * time.Millisecond) // a second after the last sweep
	pinSessions(t, r, "s-7")
	now := clock.Now()
	for k, p := range r.pins {
		if !now.Before(p.expires) {
			t.Fatalf("pin %s expired at %v is still there at %v", k, p.expires, now)
		}
	}
	wantPin(t, r, "s-7", "v1", 0)
}

// keyedRoute is a fallback-mode route: k on the tenant key tk_1, then the operator's k.
func keyedRoute() []core.Tier {
	route := routeOf([]string{"k"}, []string{"k"})
	route[0].Vendors[0].Credential = "tk_1"
	return route
}

// TestOperatorEntryNeverPinnedOverTenantKey: in fallback mode the operator's entry serves a call whose tenant key
// failed, and is not pinned, so the next call of the session tries the tenant's key first again.
func TestOperatorEntryNeverPinnedOverTenantKey(t *testing.T) {
	r, inner, _ := pinTest(script{fail: map[string]core.ErrorKind{"k/tk_1": core.ErrServer}})
	h := core.RouteHints{SessionID: "s-1", Tenant: "acme"}
	got, err := run(t, r, resolvedWith(keyedRoute()), h)
	if err != nil || len(got) != 2 || got[1].Target.Route.Credential != "" {
		t.Fatalf("first call: %v, attempts %+v", err, got)
	}
	wantNoTenantPin(t, r, "acme", "s-1")

	for i := 1; i <= 2; i++ {
		got, err := run(t, r, resolvedWith(keyedRoute()), h)
		if err != nil || len(got) != 1 || got[0].Target.Route.Credential != "tk_1" || got[0].Target.Tier != 0 {
			t.Fatalf("call %d: %v, attempts %+v", i+1, err, got)
		}
		if want := [][]string{{"k/tk_1"}, {"k"}}; !reflect.DeepEqual(inner.calls[i].route, want) {
			t.Fatalf("call %d: route %v, want %v", i+1, inner.calls[i].route, want)
		}
		wantTenantPin(t, r, "acme", "s-1", "k", "tk_1", 0)
	}
}

// TestOperatorPinDroppedOnKeyedRoute: a pin on the operator's k at tier 1, made while the route had no tenant
// key, does not put that entry first once the route runs on the tenant's key.
func TestOperatorPinDroppedOnKeyedRoute(t *testing.T) {
	r, inner, _ := pinTest(script{fail: map[string]core.ErrorKind{"j": core.ErrServer}})
	h := core.RouteHints{SessionID: "s-1", Tenant: "acme"}
	if _, err := run(t, r, resolvedWith(routeOf([]string{"j"}, []string{"k"})), h); err != nil {
		t.Fatal(err)
	}
	wantTenantPin(t, r, "acme", "s-1", "k", "", 1)

	got, err := run(t, r, resolvedWith(keyedRoute()), h)
	if err != nil || len(got) != 1 || got[0].Target.Route.Credential != "tk_1" {
		t.Fatalf("keyed call: %v, attempts %+v", err, got)
	}
	if want := [][]string{{"k/tk_1"}, {"k"}}; !reflect.DeepEqual(inner.calls[1].route, want) {
		t.Fatalf("keyed route %v, want %v", inner.calls[1].route, want)
	}
	wantTenantPin(t, r, "acme", "s-1", "k", "tk_1", 0)
}

// TestPinMatchesTheCredential: a pin on a tenant key that has left the route (revoked, or rotated to a new id)
// ends; the operator's entry of the same vendor does not take its place.
func TestPinMatchesTheCredential(t *testing.T) {
	r, inner, _ := pinTest()
	h := core.RouteHints{SessionID: "s-1", Tenant: "acme"}
	if _, err := run(t, r, resolvedWith(keyedRoute()), h); err != nil {
		t.Fatal(err)
	}
	wantTenantPin(t, r, "acme", "s-1", "k", "tk_1", 0)

	// The tenant now has a key for j only: k's operator entry is in the route, the pinned key is not.
	route := routeOf([]string{"j"}, []string{"j"}, []string{"k"})
	route[0].Vendors[0].Credential = "tk_2"
	if _, err := run(t, r, resolvedWith(route), h); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"j/tk_2"}, {"j"}, {"k"}}; !reflect.DeepEqual(inner.calls[1].route, want) {
		t.Fatalf("route %v, want %v", inner.calls[1].route, want)
	}
	wantTenantPin(t, r, "acme", "s-1", "j", "tk_2", 0)
}

// TestPinsArePerTenant: two tenants that share a session id, or a prompt prefix, never share a pin.
func TestPinsArePerTenant(t *testing.T) {
	for _, h := range []core.RouteHints{{SessionID: "shared"}, {CacheKey: "abc"}} {
		r, inner, _ := pinTest(script{fail: map[string]core.ErrorKind{"v1": core.ErrServer}})
		id := h.SessionID
		if id == "" {
			id = "prefix:" + h.CacheKey
		}
		hb, ha := h, h
		hb.Tenant, ha.Tenant = "beta", "acme"
		if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"}, []string{"v2"})), hb); err != nil {
			t.Fatal(err)
		}
		wantTenantPin(t, r, "beta", id, "v2", "", 1)
		wantNoTenantPin(t, r, "acme", id)
		wantNoPin(t, r, id)

		if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"}, []string{"v2"})), ha); err != nil {
			t.Fatal(err)
		}
		if want := [][]string{{"v1"}, {"v2"}}; !reflect.DeepEqual(inner.calls[1].route, want) {
			t.Fatalf("%s: acme's route %v, want %v", id, inner.calls[1].route, want)
		}
		wantTenantPin(t, r, "acme", id, "v1", "", 0)
		wantTenantPin(t, r, "beta", id, "v2", "", 1)
	}
}

// pinSessions pins each session to v1 with one call.
func pinSessions(t *testing.T, r *Router, sessions ...string) {
	t.Helper()
	for _, s := range sessions {
		if _, err := run(t, r, resolvedWith(routeOf([]string{"v1"})), core.RouteHints{SessionID: s}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCallStateWithSession(t *testing.T) {
	r, _, _ := pinTest()
	var states []*callState
	res := resolvedWith(routeOf([]string{"v1"}))
	res.Model.Capabilities.PromptCache = true
	err := r.Do(context.Background(), testSnap, res, core.RouteHints{SessionID: "s-1", CacheKey: "k"}, okSend(&states), func(core.Attempt) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0] == nil || states[0].key != CacheKey("p", "m", "s-1") || !states[0].modelCache {
		t.Fatalf("call state = %+v", states)
	}
	// A call with a session pins by the session, not by the prefix.
	wantPin(t, r, "s-1", "v1", 0)
	wantNoPin(t, r, "prefix:k")
}

func TestCacheKey(t *testing.T) {
	k := CacheKey("p", "m", "s-1")
	if !strings.HasPrefix(k, "bobr-") || len(k) != 37 || strings.Contains(k, "s-1") {
		t.Fatalf("CacheKey = %q", k)
	}
	if k == CacheKey("p", "m", "s-2") || k == CacheKey("q", "m", "s-1") || k == CacheKey("p", "n", "s-1") {
		t.Fatal("two different sessions share a key")
	}
	if k != CacheKey("p", "m", "s-1") {
		t.Fatal("CacheKey is not stable")
	}
}
