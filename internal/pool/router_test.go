// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// countingBox is a core.SecretBox whose sealed text is the plaintext. It counts Open calls and keeps the
// associated data each got. A sealed text of "bad" does not open.
type countingBox struct {
	mu    sync.Mutex
	opens int
	aads  []string
}

func (b *countingBox) Seal(plain, _ []byte) ([]byte, error) { return plain, nil }

func (b *countingBox) Open(sealed, aad []byte) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.opens++
	b.aads = append(b.aads, string(aad))
	if string(sealed) == "bad" {
		return nil, errors.New("does not open")
	}
	return append([]byte(nil), sealed...), nil
}

func (b *countingBox) count() int { b.mu.Lock(); defer b.mu.Unlock(); return b.opens }

// logCount is a slog handler that counts the records at Warn or above.
type logCount struct {
	mu    sync.Mutex
	warns int
}

func (h *logCount) Enabled(context.Context, slog.Level) bool { return true }
func (h *logCount) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *logCount) WithGroup(string) slog.Handler            { return h }
func (h *logCount) Handle(_ context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.mu.Lock()
		h.warns++
		h.mu.Unlock()
	}
	return nil
}
func (h *logCount) count() int { h.mu.Lock(); defer h.mu.Unlock(); return h.warns }

// testSnap is project demo with vendors alpha and beta, each with a key, and gamma with none.
func testSnap() *core.Snapshot {
	return &core.Snapshot{Project: "demo", LastChangeID: 1,
		Vendors: map[string]core.VendorSpec{
			"alpha": {Adapter: "openai", BaseURL: "http://alpha.test/v1", KeyRef: "alpha-key"},
			"beta":  {Adapter: "openai", BaseURL: "http://beta.test/v1", KeyRef: "beta-key"},
			"gamma": {Adapter: "openai", BaseURL: "http://gamma.test/v1"},
		},
		Secrets: map[string][]byte{"alpha-key": []byte("sk-alpha"), "beta-key": []byte("sk-beta")},
	}
}

// poolRes is model m-pooled with a pool tier of entries, then a tier of gamma alone.
func poolRes(spec core.PoolSpec, entries ...core.RouteVendor) *core.Resolved {
	return &core.Resolved{ModelName: "m-pooled", Model: core.ModelSpec{Route: []core.Tier{
		{Pool: &spec, Vendors: entries},
		{Vendors: []core.RouteVendor{{Vendor: "gamma", VendorModel: "m-1", Weight: 3}}},
	}}}
}

func alpha() core.RouteVendor { return core.RouteVendor{Vendor: "alpha", VendorModel: "m-1"} }
func beta() core.RouteVendor  { return core.RouteVendor{Vendor: "beta", VendorModel: "m-1"} }

// fakeInner is an inner router: it records each route it gets, sends to the vendors in sends (the first
// entry of the route with that vendor name, as a target of that tier), and reports to onAttempt each
// vendor in refuse as refused with refuseKind, without a send.
type fakeInner struct {
	sends      []string
	refuse     []string
	refuseKind core.ErrorKind
	err        error

	mu       sync.Mutex
	got      []*core.Resolved
	gotSend  []core.Send
	attempts []core.Attempt
}

func (f *fakeInner) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, _ core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	f.mu.Lock()
	f.got = append(f.got, res)
	f.gotSend = append(f.gotSend, send)
	f.mu.Unlock()
	report := func(att core.Attempt) {
		f.mu.Lock()
		f.attempts = append(f.attempts, att)
		f.mu.Unlock()
		onAttempt(att)
	}
	for _, name := range f.refuse {
		if t, ok := findTarget(snap, res, name); ok {
			report(core.Attempt{Target: t, Err: &core.VendorError{Kind: f.refuseKind}})
		}
	}
	for _, name := range f.sends {
		if t, ok := findTarget(snap, res, name); ok {
			report(send(ctx, t))
		}
	}
	return f.err
}

func (f *fakeInner) last() *core.Resolved {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got[len(f.got)-1]
}

// findTarget is the target of the first entry of vendor in res's route, as the route engine builds it.
func findTarget(snap *core.Snapshot, res *core.Resolved, vendor string) (core.Target, bool) {
	for i, tier := range res.Model.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor {
				return core.Target{Project: snap.Project, Model: res.ModelName, Vendor: rv.Vendor,
					BaseURL: snap.Vendors[rv.Vendor].BaseURL, VendorModel: targetModel(res.ModelName, rv), Route: rv, Tier: i}, true
			}
		}
	}
	return core.Target{}, false
}

// okSend answers every target with a success.
func okSend(_ context.Context, t core.Target) core.Attempt {
	return core.Attempt{Target: t, HTTPStatus: 200}
}

func noAttempt(core.Attempt) {}

// testPool is a pool on a test clock and a counting box, with no store.
func testPool(t *testing.T) (*Pool, *testClock, *countingBox) {
	t.Helper()
	clk, box := newTestClock(), &countingBox{}
	return New(Options{Box: box, Clock: clk, Node: "n-self"}), clk, box
}

// memberOf makes (or finds) the member of res's pool entry j of tier 0, as a call would.
func memberOf(p *Pool, snap *core.Snapshot, res *core.Resolved, j int) *member {
	tier := res.Model.Route[0]
	rv := tier.Vendors[j]
	cred := p.keys.credential(snap, rv)
	var m *member
	p.locked(func() {
		m = p.memberLocked(cred, targetModel(res.ModelName, rv), *tier.Pool, rv, snap.Project, p.now())
	})
	return m
}

// setMember sets m's learned limit to l and its tries in flight to inFlight.
func setMember(p *Pool, m *member, l float64, inFlight int) {
	p.locked(func() {
		m.learner = NewLearner(l, m.min, m.ceiling, p.o.Clock)
		m.inFlight = inFlight
	})
}

func inFlightOf(p *Pool, m *member) int {
	var n int
	p.locked(func() { n = m.inFlight })
	return n
}

func limitNow(p *Pool, m *member) float64 {
	var l *Learner
	p.locked(func() { l = m.learner })
	return l.Limit()
}

func TestNoPoolPassesTheRouteThrough(t *testing.T) {
	p, _, _ := testPool(t)
	inner := &fakeInner{}
	res := &core.Resolved{ModelName: "m-plain", Model: core.ModelSpec{Route: []core.Tier{{Vendors: []core.RouteVendor{alpha()}}}}}
	if err := p.Wrap(inner).Do(context.Background(), testSnap(), res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if inner.last() != res {
		t.Errorf("inner got %p, want the caller's res %p", inner.last(), res)
	}
	if got, want := reflect.ValueOf(inner.gotSend[0]).Pointer(), reflect.ValueOf(core.Send(okSend)).Pointer(); got != want {
		t.Errorf("inner got another send than the caller's")
	}
	if len(p.members) != 0 {
		t.Errorf("a route with no pool made %d members", len(p.members))
	}
}

func TestSpillDropsFullMembersAndKeepsTheTier(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	a, b := alpha(), beta()
	a.Weight, a.Limits = 2, core.Limits{Concurrency: 8, RPM: 100}
	res := poolRes(core.PoolSpec{Initial: 4}, a, b)
	orig := slices.Clone(res.Model.Route[0].Vendors)
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)

	// alpha is full, beta has room: the copy's pool tier holds beta alone, the second tier is untouched.
	setMember(p, ma, 4, 4)
	setMember(p, mb, 4, 1)
	var reported []core.Attempt
	inner := &fakeInner{sends: []string{"beta", "gamma"}}
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend,
		func(att core.Attempt) { reported = append(reported, att) }); err != nil {
		t.Fatal(err)
	}
	got := inner.last()
	if got == res || len(got.Model.Route) != 2 {
		t.Fatalf("inner got %+v, want a copy with both tiers", got.Model.Route)
	}
	if v := got.Model.Route[0].Vendors; len(v) != 1 || v[0].Vendor != "beta" || got.Model.Route[0].Pool != res.Model.Route[0].Pool {
		t.Errorf("pool tier = %+v, want beta alone, still the pool", got.Model.Route[0])
	}
	if !reflect.DeepEqual(got.Model.Route[1], res.Model.Route[1]) {
		t.Errorf("second tier = %+v, want it as configured", got.Model.Route[1])
	}
	if len(reported) != 2 || reported[0].Target.Tier != 0 || reported[1].Target.Tier != 1 {
		t.Errorf("reported %+v, want beta at tier 0 then gamma at tier 1", reported)
	}
	if !reflect.DeepEqual(res.Model.Route[0].Vendors, orig) {
		t.Errorf("the caller's route changed: %+v", res.Model.Route[0])
	}

	// Both full and no queue: the pool tier goes on as configured, entries, weights and limits.
	setMember(p, mb, 4, 4)
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if got := inner.last(); !reflect.DeepEqual(got.Model.Route, res.Model.Route) {
		t.Errorf("both full: route = %+v, want it as configured %+v", got.Model.Route, res.Model.Route)
	}
}

func TestWeightsFollowFreeShare(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	a, b := alpha(), beta()
	a.Weight, b.Weight = 2, 1
	res := poolRes(core.PoolSpec{}, a, b)
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)
	setMember(p, ma, 4, 2)
	setMember(p, mb, 8, 2)
	inner := &fakeInner{}
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	v := inner.last().Model.Route[0].Vendors
	if len(v) != 2 || v[0].Weight != 1000 || v[1].Weight != 750 {
		t.Errorf("weights = %+v, want alpha 1000 (2 x half free) and beta 750 (1 x three quarters free)", v)
	}

	// A member with almost no room still weighs at least 1.
	setMember(p, mb, 256, 255)
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if v := inner.last().Model.Route[0].Vendors; len(v) != 2 || v[1].Weight != 4 {
		t.Errorf("weights = %+v, want beta round(1000 x 1/256) = 4", v)
	}
}

func TestLearnedLimitsGoInTheCopy(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	a, b := alpha(), beta()
	a.Limits = core.Limits{RPM: 100}
	b.Limits = core.Limits{Concurrency: 16, RPM: 50, TPM: 1000}
	res := poolRes(core.PoolSpec{}, a, b)
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)
	setMember(p, ma, 3.7, 0)
	setMember(p, mb, 5, 0)
	// alpha's headers state 600 requests a minute, above its configured 100, and 50000 tokens with none configured.
	ma.learner.RateLimit(core.VendorRateLimit{LimitRequests: 600, RemainingRequests: 599, LimitTokens: 50000, RemainingTokens: 49000}, 1)

	inner := &fakeInner{}
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	v := inner.last().Model.Route[0].Vendors
	if want := (core.Limits{Concurrency: 3, RPM: 100, TPM: 50000}); v[0].Limits != want {
		t.Errorf("alpha limits = %+v, want %+v", v[0].Limits, want)
	}
	if want := (core.Limits{Concurrency: 5, RPM: 50, TPM: 1000}); v[1].Limits != want {
		t.Errorf("beta limits = %+v, want %+v (nothing learned keeps the configured rpm and tpm)", v[1].Limits, want)
	}

	// A learned rpm under the configured one is used.
	mb.learner.RateLimit(core.VendorRateLimit{LimitRequests: 30, RemainingRequests: 29}, 1)
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if got := inner.last().Model.Route[0].Vendors[1].Limits.RPM; got != 30 {
		t.Errorf("beta rpm = %d, want the learned 30", got)
	}
}

func TestWaitForAFreeSlot(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 500}, alpha(), beta())
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)
	setMember(p, ma, 1, 1)
	setMember(p, mb, 1, 1)
	inner := &fakeInner{}

	// A try of alpha ends after 50 ms: the waiting call goes through with alpha.
	go func() {
		time.Sleep(50 * time.Millisecond)
		p.release(ma)
	}()
	start := time.Now()
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < 40*time.Millisecond || waited > 400*time.Millisecond {
		t.Errorf("waited %v, want about 50 ms", waited)
	}
	if v := inner.last().Model.Route[0].Vendors; len(v) != 1 || v[0].Vendor != "alpha" {
		t.Errorf("after the wait, pool tier = %+v, want alpha alone", v)
	}

	// A call whose context ends after 20 ms goes on at once, with the tier as configured.
	setMember(p, ma, 1, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start = time.Now()
	if err := p.Wrap(inner).Do(ctx, snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > 300*time.Millisecond {
		t.Errorf("a call whose context ended waited %v", waited)
	}
	if got := inner.last(); !reflect.DeepEqual(got.Model.Route, res.Model.Route) {
		t.Errorf("context ended: route = %+v, want it as configured", got.Model.Route)
	}

	// 4 x the total limit (2) callers already wait: one more does not.
	key := queueKey([]*member{ma, mb})
	p.locked(func() {
		p.queues[key] = &queue{waiters: make([]*waiter, 8), members: []*member{ma, mb}, freed: make(chan struct{})}
	})
	start = time.Now()
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > 300*time.Millisecond {
		t.Errorf("a caller past 4 x the limit waited %v", waited)
	}
	if got := inner.last(); !reflect.DeepEqual(got.Model.Route, res.Model.Route) {
		t.Errorf("past the waiters' cap: route = %+v, want it as configured", got.Model.Route)
	}
	p.locked(func() {
		if n := len(p.queues[key].waiters); n != 8 {
			t.Errorf("waiters = %d, want the 8 the test set", n)
		}
	})
}

func TestLearnerFedBySendOnly(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)

	// A vendor 429 on a sent try lowers alpha's limit.
	rateLimited := func(_ context.Context, t core.Target) core.Attempt {
		return core.Attempt{Target: t, HTTPStatus: 429, Err: &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429}}
	}
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, rateLimited, noAttempt); err != nil {
		t.Fatal(err)
	}
	if l := limitNow(p, ma); !nearly(l, 2.8) {
		t.Errorf("alpha L = %v after a 429, want 2.8", l)
	}
	if n := inFlightOf(p, ma); n != 0 {
		t.Errorf("alpha in flight = %d after the try, want 0", n)
	}

	// A refusal reported to onAttempt with no send leaves beta's limit alone, whatever its kind.
	var reported int
	inner := &fakeInner{refuse: []string{"beta"}, refuseKind: core.ErrRateLimit}
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, func(core.Attempt) { reported++ }); err != nil {
		t.Fatal(err)
	}
	if reported != 1 {
		t.Errorf("onAttempt got %d attempts, want the refusal", reported)
	}
	if l := limitNow(p, mb); l != 4 {
		t.Errorf("beta L = %v after a refusal with no send, want 4", l)
	}

	// The rate-limit headers a send reports reach the learner of its member.
	withHeaders := func(ctx context.Context, t core.Target) core.Attempt {
		core.ReportRateLimit(ctx, core.VendorRateLimit{LimitRequests: 600, RemainingRequests: 500})
		return core.Attempt{Target: t, HTTPStatus: 200}
	}
	if err := p.Wrap(&fakeInner{sends: []string{"beta"}}).Do(context.Background(), snap, res, core.RouteHints{}, withHeaders, noAttempt); err != nil {
		t.Fatal(err)
	}
	if st := mb.learner.State(); st.RPM != 600 || st.Source != sourceVendorHeader {
		t.Errorf("beta state = %+v, want rpm 600 from vendor_header", st)
	}
}

func TestPanicHandsTheTierOn(t *testing.T) {
	logs := &logCount{}
	p := New(Options{Box: &countingBox{}, Clock: newTestClock(), Log: slog.New(logs), Node: "n-self"})
	p.buildHook = func() { panic("boom") }
	innerErr := errors.New("the inner router's error")
	inner := &fakeInner{sends: []string{"alpha"}, err: innerErr}
	res := poolRes(core.PoolSpec{}, alpha(), beta())
	for range 2 {
		if err := p.Wrap(inner).Do(context.Background(), testSnap(), res, core.RouteHints{}, okSend, noAttempt); err != innerErr {
			t.Fatalf("Do = %v, want the inner router's error", err)
		}
		if inner.last() != res {
			t.Fatalf("inner got %p, want the caller's res %p", inner.last(), res)
		}
	}
	if n := logs.count(); n != 1 {
		t.Errorf("%d warnings for two failed copies in one minute, want 1", n)
	}
}

func TestInFlightReleasedOnPanicInSend(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{}, alpha(), beta())
	ma := memberOf(p, snap, res, 0)
	panics := func(context.Context, core.Target) core.Attempt { panic("send blew up") }
	func() {
		defer func() {
			if v := recover(); v != "send blew up" {
				t.Errorf("recovered %v, want the send's panic", v)
			}
		}()
		_ = p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, panics, noAttempt)
	}()
	if n := inFlightOf(p, ma); n != 0 {
		t.Errorf("alpha in flight = %d after a send that panicked, want 0", n)
	}
}

// innerFunc is an inner router made of one function.
type innerFunc func(ctx context.Context, snap *core.Snapshot, res *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error

func (f innerFunc) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, _ core.RouteHints,
	send core.Send, onAttempt func(core.Attempt)) error {
	return f(ctx, snap, res, send, onAttempt)
}

// vendorsOf is the vendor names of a tier, in order.
func vendorsOf(tier core.Tier) []string {
	var out []string
	for _, rv := range tier.Vendors {
		out = append(out, rv.Vendor)
	}
	return out
}

// waitFor fails t when cond is not true within a second.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited a second for %s", what)
		}
	}
}

func queued(p *Pool, key string) int {
	var n int
	p.locked(func() {
		if q := p.queues[key]; q != nil {
			n = len(q.waiters)
		}
	})
	return n
}

// tooMany answers a vendor 429 that asks to wait d.
func tooMany(t core.Target, d time.Duration) core.Attempt {
	return core.Attempt{Target: t, HTTPStatus: 429, Err: &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, RetryAfter: d}}
}

// sendFirst is an inner router that sends to the first entry of the first tier, reports the attempt, and
// returns its error. It records the vendors of each run's first tier.
func sendFirst(runs *[][]string) innerFunc {
	return func(ctx context.Context, snap *core.Snapshot, res *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		names := vendorsOf(res.Model.Route[0])
		*runs = append(*runs, names)
		tg, _ := findTarget(snap, res, names[0])
		att := send(ctx, tg)
		onAttempt(att)
		if att.Err != nil {
			return att.Err
		}
		return nil
	}
}

func TestRescueRunsAgainWithTheMemberLeftOut(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)
	setMember(p, mb, 1, 1) // beta is full: the first run holds alpha alone

	// alpha answers a 429 while beta's try ends: the call runs again, on beta, and succeeds.
	send := func(_ context.Context, tg core.Target) core.Attempt {
		if tg.Vendor == "alpha" {
			p.release(mb)
			return tooMany(tg, time.Second)
		}
		return core.Attempt{Target: tg, HTTPStatus: 200}
	}
	var runs [][]string
	var reported []core.Attempt
	if err := p.Wrap(sendFirst(&runs)).Do(context.Background(), snap, res, core.RouteHints{}, send,
		func(att core.Attempt) { reported = append(reported, att) }); err != nil {
		t.Fatalf("Do = %v, want the second run's success", err)
	}
	if want := [][]string{{"alpha"}, {"beta"}}; !reflect.DeepEqual(runs, want) {
		t.Errorf("runs = %v, want %v", runs, want)
	}
	if len(reported) != 2 || reported[0].Err == nil || reported[1].Err != nil {
		t.Errorf("onAttempt got %+v, want the 429 then the success", reported)
	}
	if n := inFlightOf(p, ma) + inFlightOf(p, mb); n != 0 {
		t.Errorf("%d tries in flight after the call, want 0", n)
	}
	p.locked(func() {
		if len(p.reserved) != 0 || len(p.queues) != 0 {
			t.Errorf("reserved %v and queues %v after the call, want none", p.reserved, p.queues)
		}
	})
}

func TestNoRescue(t *testing.T) {
	serverErr := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 500, Err: &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}}
	}
	badRequest := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 400, Err: &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400}}
	}
	committed := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 200, Committed: true, Err: &core.VendorError{Kind: core.ErrServer}}
	}
	for _, tc := range []struct {
		name     string
		betaFull bool
		send     core.Send
	}{
		{"every member was sent to", false, serverErr},
		{"a failure that stops the route", true, badRequest},
		{"a stream that committed", true, committed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, _ := testPool(t)
			snap := testSnap()
			res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
			if tc.betaFull {
				setMember(p, memberOf(p, snap, res, 1), 1, 1)
			}
			runs := 0
			inner := innerFunc(func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
				runs++
				var err error
				for _, name := range vendorsOf(run.Model.Route[0]) {
					tg, _ := findTarget(snap, run, name)
					att := send(ctx, tg)
					onAttempt(att)
					err = att.Err
				}
				return err
			})
			if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, tc.send, noAttempt); err == nil {
				t.Fatal("Do = nil, want the run's error")
			}
			if runs != 1 {
				t.Errorf("%d runs, want 1", runs)
			}
		})
	}
}

// targetOf is the target of the entry rv of tier i of res, as the route engine builds it.
func targetOf(snap *core.Snapshot, res *core.Resolved, i int, rv core.RouteVendor) core.Target {
	return core.Target{Project: snap.Project, Model: res.ModelName, Vendor: rv.Vendor,
		BaseURL: snap.Vendors[rv.Vendor].BaseURL, VendorModel: targetModel(res.ModelName, rv), Route: rv, Tier: i}
}

func TestTheLastRunGoesAsConfigured(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	a2, b2 := alpha(), beta()
	a2.VendorModel, b2.VendorModel = "m-2", "m-2"
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), a2, beta(), b2) // four members
	refused := errors.New("refused")
	var got []*core.Resolved
	// Each run, the gate refuses the first entry of the pool tier with its circuit open for a second: the
	// member cools down, so each fresh copy leaves one more out.
	inner := innerFunc(func(_ context.Context, snap *core.Snapshot, run *core.Resolved, _ core.Send, onAttempt func(core.Attempt)) error {
		got = append(got, run)
		tg := targetOf(snap, run, 0, run.Model.Route[0].Vendors[0])
		onAttempt(core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: time.Second}})
		return refused
	})
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != refused {
		t.Fatalf("Do = %v, want the last run's error", err)
	}
	if len(got) != maxPasses || maxPasses != 4 {
		t.Fatalf("%d runs, want %d (maxPasses 4)", len(got), maxPasses)
	}
	for i, run := range got[:len(got)-1] {
		if want := len(res.Model.Route[0].Vendors) - i; run == res || len(run.Model.Route[0].Vendors) != want {
			t.Errorf("run %d: pool tier %v, want a copy with %d members", i+1, vendorsOf(run.Model.Route[0]), want)
		}
	}
	if got[len(got)-1] != res {
		t.Errorf("the last run went on %p, want the caller's res %p", got[len(got)-1], res)
	}
}

// sendAll is an inner router that sends to each entry of each tier of its route in order, reports each
// attempt, stops at the first success, and returns the last error. It counts its runs.
func sendAll(runs *[]*core.Resolved) innerFunc {
	return func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		*runs = append(*runs, run)
		var err error
		for i, tier := range run.Model.Route {
			for _, rv := range tier.Vendors {
				att := send(ctx, targetOf(snap, run, i, rv))
				onAttempt(att)
				if att.Err == nil {
					return nil
				}
				err = att.Err
			}
		}
		return err
	}
}

func TestNoFreshCopyAfterOtherFailures(t *testing.T) {
	// alpha and gamma find the input too long and beta is full the whole call: a fresh copy would be the
	// same one and fail the same way, so the second run goes as configured, and beta serves it.
	t.Run("too long with its peer full", func(t *testing.T) {
		p, _, _ := testPool(t)
		snap := testSnap()
		res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
		setMember(p, memberOf(p, snap, res, 1), 1, 1)
		sends := map[string]int{}
		send := func(_ context.Context, tg core.Target) core.Attempt {
			sends[tg.Vendor]++
			if tg.Vendor == "beta" {
				return core.Attempt{Target: tg, HTTPStatus: 200}
			}
			return core.Attempt{Target: tg, HTTPStatus: 400, Err: &core.VendorError{Kind: core.ErrContextLength, HTTPStatus: 400}}
		}
		var runs []*core.Resolved
		if err := p.Wrap(sendAll(&runs)).Do(context.Background(), snap, res, core.RouteHints{}, send, noAttempt); err != nil {
			t.Fatalf("Do = %v, want the configured run's success", err)
		}
		if len(runs) != 2 || runs[0] == res || runs[1] != res {
			t.Fatalf("%d runs, want 2: a copy, then the route as configured", len(runs))
		}
		if want := map[string]int{"alpha": 2, "gamma": 1, "beta": 1}; !reflect.DeepEqual(sends, want) {
			t.Errorf("sends = %v, want %v", sends, want)
		}
	})

	// The gate refuses every member for its learned limit, with a Retry-After, and the pool has no queue_ms:
	// both members are held out, so the fresh copy is the route as configured, and its run is the last.
	t.Run("the gate refuses for its limit", func(t *testing.T) {
		p, _, _ := testPool(t)
		snap := testSnap()
		res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
		limited := errors.New("limited")
		var runs []*core.Resolved
		attempts := 0
		inner := innerFunc(func(_ context.Context, snap *core.Snapshot, run *core.Resolved, _ core.Send, onAttempt func(core.Attempt)) error {
			runs = append(runs, run)
			for _, rv := range run.Model.Route[0].Vendors {
				onAttempt(core.Attempt{Target: targetOf(snap, run, 0, rv), Err: &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second}})
			}
			return limited
		})
		if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, func(core.Attempt) { attempts++ }); err != limited {
			t.Fatalf("Do = %v, want the inner router's error", err)
		}
		if len(runs) != 2 || runs[0] == res || runs[1] != res {
			t.Fatalf("%d runs, want 2: a copy, then the route as configured", len(runs))
		}
		if attempts != 4 {
			t.Errorf("%d attempt rows, want 4 (two refusals a run)", attempts)
		}
	})
}

func TestTheErrorIsTheLastSentRuns(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	refused := &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second}
	var vendorErr error
	runs := 0
	// Run one sends to alpha, which answers a 429 that cools it; run two's copy holds beta, which the gate
	// refuses; run three, as configured, is all refusals.
	inner := innerFunc(func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		runs++
		if runs == 1 {
			att := send(ctx, targetOf(snap, run, 0, run.Model.Route[0].Vendors[0]))
			onAttempt(att)
			vendorErr = att.Err
			return att.Err
		}
		for _, rv := range run.Model.Route[0].Vendors {
			onAttempt(core.Attempt{Target: targetOf(snap, run, 0, rv), Err: refused})
		}
		return refused
	})
	r429 := func(_ context.Context, tg core.Target) core.Attempt { return tooMany(tg, time.Second) }
	err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, r429, noAttempt)
	if runs != 3 {
		t.Fatalf("%d runs, want 3", runs)
	}
	if vendorErr == nil || err != vendorErr {
		t.Errorf("Do = %v, want the vendor's 429 from the run that sent, not a later refusal", err)
	}
}

func TestQueuesAreByMembers(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	ta, tb := alpha(), alpha()
	ta.Credential, tb.Credential = "tk_tenant_a", "tk_tenant_b" // each tenant's own key on alpha
	resA := poolRes(core.PoolSpec{Initial: 1, QueueMS: 1500}, ta)
	resB := poolRes(core.PoolSpec{Initial: 4, QueueMS: 1500}, tb)
	ma := memberOf(p, snap, resA, 0)
	setMember(p, ma, 1, 1) // tenant A's one slot is taken
	keyA := queueKey([]*member{ma})

	// Tenant A's queue fills: 4 x its one slot wait.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = p.Wrap(&fakeInner{}).Do(context.Background(), snap, resA, core.RouteHints{}, okSend, noAttempt)
		}()
	}
	waitFor(t, "tenant A's waiters", func() bool {
		n := 0
		p.locked(func() {
			for _, q := range p.queues {
				n += len(q.waiters)
			}
		})
		return n == 4
	})

	// Tenant B's key has 4 free slots: its call on the same model goes at once, on its own member.
	inner := &fakeInner{}
	start := time.Now()
	if err := p.Wrap(inner).Do(context.Background(), snap, resB, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > 500*time.Millisecond {
		t.Errorf("tenant B waited %v behind tenant A's queue", waited)
	}
	if v := inner.last().Model.Route[0].Vendors; len(v) != 1 || v[0].Credential != "tk_tenant_b" || v[0].Limits.Concurrency != 4 {
		t.Errorf("tenant B's pool tier = %+v, want its own alpha with 4 slots", v)
	}
	if n := queued(p, keyA); n != 4 {
		t.Errorf("tenant A's queue holds %d, want its 4", n)
	}

	// A's slot frees: its waiters go in turn.
	p.release(ma)
	wg.Wait()
	p.locked(func() {
		if len(p.reserved) != 0 || len(p.queues) != 0 {
			t.Errorf("reserved %v and queues %v after the calls, want none", p.reserved, p.queues)
		}
	})
}

func TestAFreedSlotWakesOnlyItsQueues(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{}, alpha(), beta())
	ma, mb := memberOf(p, snap, res, 0), memberOf(p, snap, res, 1)
	qa := &queue{members: []*member{ma}, freed: make(chan struct{})}
	qab := &queue{members: []*member{ma, mb}, freed: make(chan struct{})}
	p.locked(func() {
		p.queues[queueKey(qa.members)], p.queues[queueKey(qab.members)] = qa, qab
		mb.inFlight = 1
	})
	fa, fab := qa.freed, qab.freed
	p.release(mb)
	select {
	case <-fa:
		t.Error("a try of beta ending woke a queue that waits for alpha alone")
	default:
	}
	select {
	case <-fab:
	default:
		t.Error("a try of beta ending did not wake the queue that waits for alpha and beta")
	}
}

func TestLargeWeightsKeepTheirRatio(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	weights := func(wa, wb int, inFlightA int) []int {
		t.Helper()
		a, b := alpha(), beta()
		a.Weight, b.Weight = wa, wb
		res := poolRes(core.PoolSpec{}, a, b)
		setMember(p, memberOf(p, snap, res, 0), 4, inFlightA)
		setMember(p, memberOf(p, snap, res, 1), 4, 0)
		inner := &fakeInner{}
		if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, rv := range inner.last().Model.Route[0].Vendors {
			out = append(out, rv.Weight)
		}
		return out
	}
	// 5000 and 1000 keep 5 to 1 under the engine's cap, and alpha half busy still halves its weight.
	if got, want := weights(5000, 1000, 0), []int{1_000_000, 200_000}; !reflect.DeepEqual(got, want) {
		t.Errorf("weights = %v, want %v", got, want)
	}
	if got, want := weights(5000, 1000, 2), []int{500_000, 200_000}; !reflect.DeepEqual(got, want) {
		t.Errorf("alpha half busy: weights = %v, want %v", got, want)
	}
	// A weight past the engine's cap counts as the cap, and does not overflow.
	if got, want := weights(math.MaxInt/2, 1, 0), []int{1_000_000, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("huge weight: weights = %v, want %v", got, want)
	}
}

func TestChangedBoundsTakeEffect(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	a := alpha()
	a.Limits.Concurrency = 8
	res8 := poolRes(core.PoolSpec{}, a)
	ma := memberOf(p, snap, res8, 0)
	setMember(p, ma, 8, 4) // at its ceiling, half busy

	// The entry's ceiling is raised to 16: the next call's try lifts L past 8.
	a.Limits.Concurrency = 16
	res16 := poolRes(core.PoolSpec{}, a)
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res16, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if l := limitNow(p, ma); !nearly(l, 8.125) {
		t.Errorf("L = %v after a success under the raised ceiling, want 8 + 1/8", l)
	}
	// An entry with the old ceiling still holds the member to it.
	setMember(p, ma, 12, 0)
	inner := &fakeInner{}
	if err := p.Wrap(inner).Do(context.Background(), snap, res8, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if c := inner.last().Model.Route[0].Vendors[0].Limits.Concurrency; c != 8 {
		t.Errorf("concurrency = %d for an entry with ceiling 8, want 8", c)
	}
	// A pool whose min is raised to 4 gives the member at least 4 slots.
	setMember(p, ma, 2, 0)
	if err := p.Wrap(inner).Do(context.Background(), snap, poolRes(core.PoolSpec{Min: 4}, a), core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if c := inner.last().Model.Route[0].Vendors[0].Limits.Concurrency; c != 4 {
		t.Errorf("concurrency = %d under a pool min of 4, want 4", c)
	}
}

func TestCoolDownAfterA429(t *testing.T) {
	p, clk, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	ma := memberOf(p, snap, res, 0)
	pool0 := func(inner *fakeInner) core.Tier {
		t.Helper()
		if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Fatal(err)
		}
		return inner.last().Model.Route[0]
	}

	// alpha answers a 429 that asks to wait 2 seconds: it is out of the copies for 2 seconds.
	r429 := func(_ context.Context, tg core.Target) core.Attempt { return tooMany(tg, 2*time.Second) }
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, r429, noAttempt); err != nil {
		t.Fatal(err)
	}
	if v := vendorsOf(pool0(&fakeInner{})); !reflect.DeepEqual(v, []string{"beta"}) {
		t.Errorf("cooling down: pool tier = %v, want beta alone", v)
	}

	// After it, alpha takes one try at a time, as the gate's half open circuit does.
	clk.Advance(2 * time.Second)
	tier := pool0(&fakeInner{})
	if len(tier.Vendors) != 2 || tier.Vendors[0].Limits.Concurrency != 1 {
		t.Errorf("half open: pool tier = %+v, want alpha with concurrency 1, and beta", tier.Vendors)
	}
	// Its trial succeeds: alpha has its learned slots again, floor(2.8) = 2.
	pool0(&fakeInner{sends: []string{"alpha"}})
	if tier := pool0(&fakeInner{}); tier.Vendors[0].Limits.Concurrency != 2 {
		t.Errorf("after the trial: alpha's concurrency = %d, want 2", tier.Vendors[0].Limits.Concurrency)
	}

	// The gate refuses alpha with its circuit open for a second: alpha cools down for it too, and its
	// limit stays where it was.
	before := limitNow(p, ma)
	refuse := innerFunc(func(_ context.Context, snap *core.Snapshot, run *core.Resolved, _ core.Send, onAttempt func(core.Attempt)) error {
		tg, _ := findTarget(snap, run, "alpha")
		onAttempt(core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: time.Second}})
		return nil
	})
	if err := p.Wrap(refuse).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if v := vendorsOf(pool0(&fakeInner{})); !reflect.DeepEqual(v, []string{"beta"}) {
		t.Errorf("circuit open: pool tier = %v, want beta alone", v)
	}
	if l := limitNow(p, ma); l != before {
		t.Errorf("alpha L = %v after a refusal, want %v", l, before)
	}
}

func TestWaitersGoFirstComeFirstServed(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 5000}, alpha())
	ma := memberOf(p, snap, res, 0)
	setMember(p, ma, 1, 1) // alpha's one slot is taken
	key := queueKey([]*member{ma})

	// first holds its slot until the test lets it go, without a try: the slot stays reserved.
	letGo := make(chan struct{})
	var mu sync.Mutex
	var order []string
	inner := func(name string, hold chan struct{}) innerFunc {
		return func(_ context.Context, _ *core.Snapshot, run *core.Resolved, _ core.Send, _ func(core.Attempt)) error {
			mu.Lock()
			order = append(order, name+":"+fmt.Sprint(vendorsOf(run.Model.Route[0])))
			mu.Unlock()
			if hold != nil {
				<-hold
			}
			return nil
		}
	}
	done := make(chan string, 2)
	call := func(name string, hold chan struct{}) {
		if err := p.Wrap(inner(name, hold)).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Error(err)
		}
		done <- name
	}
	go call("first", letGo)
	waitFor(t, "first to queue", func() bool { return queued(p, key) == 1 })
	go call("second", nil)
	waitFor(t, "second to queue", func() bool { return queued(p, key) == 2 })

	// The slot frees: first goes, second waits behind first's reserved slot.
	p.release(ma)
	waitFor(t, "first to go", func() bool { mu.Lock(); defer mu.Unlock(); return len(order) == 1 })
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	if want := []string{"first:[alpha]"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	mu.Unlock()
	if n := queued(p, key); n != 1 {
		t.Errorf("%d waiting while first holds the slot, want second", n)
	}

	// first's run ends without a try: its slot goes to second.
	close(letGo)
	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the calls did not end")
		}
	}
	if want := []string{"first:[alpha]", "second:[alpha]"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	p.locked(func() {
		if len(p.reserved) != 0 || len(p.queues) != 0 {
			t.Errorf("reserved %v and queues %v after the calls, want none", p.reserved, p.queues)
		}
	})
}
