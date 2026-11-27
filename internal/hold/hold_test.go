// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package hold

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The server passes its gate as Options.Gate.
var _ VendorCloser = (*gate.Gate)(nil)

// start is the fake clock's first time: early in a UTC hour, so a probe 10 minutes later is in the same hour.
var start = time.Date(2026, 11, 25, 10, 5, 0, 0, time.UTC)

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
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type panicClock struct{}

func (panicClock) Now() time.Time { panic("the clock broke") }

// releaseCall is one ReleaseHold call the fake store got.
type releaseCall struct {
	project string
	r       core.HoldRelease
	a       core.Audit
	dryRun  bool
}

// fakeStore records the hold methods' calls and answers what the test sets. holds, when set, answers Holds.
type fakeStore struct {
	core.Store
	mu         sync.Mutex
	sets       []core.VendorHold
	setErr     error
	releases   []releaseCall
	releaseErr error
	holdReads  int
	holdRows   []core.VendorHold
	holdErr    error
	holds      func() ([]core.VendorHold, error)
}

func (s *fakeStore) SetHold(ctx context.Context, h core.VendorHold) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets = append(s.sets, h)
	return s.setErr
}

func (s *fakeStore) Holds(ctx context.Context) ([]core.VendorHold, error) {
	s.mu.Lock()
	s.holdReads++
	fn, rows, err := s.holds, s.holdRows, s.holdErr
	s.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return rows, err
}

func (s *fakeStore) ReleaseHold(ctx context.Context, project string, r core.HoldRelease, a core.Audit, dryRun bool) (*core.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases = append(s.releases, releaseCall{project, r, a, dryRun})
	if s.releaseErr != nil {
		return nil, s.releaseErr
	}
	return &core.Change{ID: 1, Kind: core.KindHold, Name: r.Vendor}, nil
}

func (s *fakeStore) setCalls() []core.VendorHold {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sets)
}

func (s *fakeStore) releaseCalls() []releaseCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.releases)
}

func (s *fakeStore) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holdReads
}

// fakeInner is the inner router: it records the route it got and runs do, when set.
type fakeInner struct {
	mu  sync.Mutex
	got []*core.Resolved
	do  func(ctx context.Context, snap *core.Snapshot, r *core.Resolved, onAttempt func(core.Attempt)) error
}

func (f *fakeInner) Do(ctx context.Context, snap *core.Snapshot, r *core.Resolved, _ core.RouteHints, _ core.Send, onAttempt func(core.Attempt)) error {
	f.mu.Lock()
	f.got = append(f.got, r)
	do := f.do
	f.mu.Unlock()
	if do == nil {
		return nil
	}
	return do(ctx, snap, r, onAttempt)
}

func (f *fakeInner) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

func (f *fakeInner) last() *core.Resolved {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got[len(f.got)-1]
}

// reports makes the inner router report atts, in order, and return nil.
func (f *fakeInner) reports(atts ...core.Attempt) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.do = func(_ context.Context, _ *core.Snapshot, _ *core.Resolved, onAttempt func(core.Attempt)) error {
		for _, a := range atts {
			onAttempt(a)
		}
		return nil
	}
}

func attempt(project, vendor string, e *core.VendorError, status int) core.Attempt {
	return core.Attempt{Target: core.Target{Project: project, Model: "billing-1", Vendor: vendor, Route: core.RouteVendor{Vendor: vendor}}, Err: e, HTTPStatus: status}
}

func billingAt(project, vendor string) core.Attempt {
	return attempt(project, vendor, &core.VendorError{Kind: core.ErrBilling, HTTPStatus: 429}, 429)
}

func okAt(project, vendor string) core.Attempt { return attempt(project, vendor, nil, 200) }

// fixture is one Hold on fakes.
type fixture struct {
	h      *Hold
	store  *fakeStore
	clock  *fakeClock
	inner  *fakeInner
	router core.Router
	logs   *syncBuffer
	alerts *alertLog
	gate   *gateLog
}

// gateLog is a gate that records each vendor circuit it is asked to close, as "project/vendor/credential".
type gateLog struct {
	mu     sync.Mutex
	closed []string
}

func (g *gateLog) CloseVendor(project, vendor, credential string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = append(g.closed, project+"/"+vendor+"/"+credential)
}

func (g *gateLog) all() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.closed)
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *syncBuffer) warns() int { return strings.Count(s.String(), "level=WARN") }

type alertLog struct {
	mu sync.Mutex
	a  []core.BudgetAlert
}

func (l *alertLog) fire(a core.BudgetAlert) {
	l.mu.Lock()
	l.a = append(l.a, a)
	l.mu.Unlock()
}

func (l *alertLog) all() []core.BudgetAlert {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.a)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{store: &fakeStore{}, clock: &fakeClock{now: start}, inner: &fakeInner{}, logs: &syncBuffer{}, alerts: &alertLog{},
		gate: &gateLog{}}
	f.h = New(Options{Store: f.store, Clock: f.clock, Log: slog.New(slog.NewTextHandler(f.logs, nil)), Node: "n1", Fire: f.alerts.fire,
		Gate: f.gate})
	f.router = f.h.Wrap(f.inner)
	t.Cleanup(func() { f.h.Close(context.Background()) })
	return f
}

// close waits for the background writes.
func (f *fixture) close() { f.h.Close(context.Background()) }

func snapOf(project string, lastChange int64) *core.Snapshot {
	return &core.Snapshot{Project: project, LastChangeID: lastChange, Vendors: map[string]core.VendorSpec{
		"fake-c": {Adapter: "openai"}, "fake-d": {Adapter: "openai"},
	}}
}

// resolved is model billing-1 routed fake-d (a pool tier) then fake-c, unless vendors names other tiers.
func resolved(tiers ...[]string) *core.Resolved {
	if len(tiers) == 0 {
		tiers = [][]string{{"fake-d"}, {"fake-c"}}
	}
	r := &core.Resolved{ModelName: "billing-1"}
	for i, vs := range tiers {
		tr := core.Tier{Vendors: []core.RouteVendor{}}
		if i == 0 {
			tr.Pool = &core.PoolSpec{Initial: 4}
		}
		for _, v := range vs {
			tr.Vendors = append(tr.Vendors, core.RouteVendor{Vendor: v})
		}
		r.Model.Route = append(r.Model.Route, tr)
	}
	return r
}

// routeOf is the vendors of each tier of r.
func routeOf(r *core.Resolved) [][]string {
	out := [][]string{}
	for _, tr := range r.Model.Route {
		vs := []string{}
		for _, rv := range tr.Vendors {
			vs = append(vs, rv.Vendor)
		}
		out = append(out, vs)
	}
	return out
}

func sameRoute(r *core.Resolved, want ...[]string) bool {
	got := routeOf(r)
	return slices.EqualFunc(got, want, func(a, b []string) bool { return slices.Equal(a, b) })
}

// call runs one call of project in f, with attempts collected.
func (f *fixture) call(project string, lastChange int64, r *core.Resolved) ([]core.Attempt, error) {
	var got []core.Attempt
	var mu sync.Mutex
	err := f.router.Do(context.Background(), snapOf(project, lastChange), r, core.RouteHints{}, nil, func(a core.Attempt) {
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
	})
	return got, err
}

// holdFakeD makes a call of demo whose fake-d attempt answers billing, and fake-c serves it.
func (f *fixture) holdFakeD(t *testing.T, lastChange int64) {
	t.Helper()
	f.inner.reports(billingAt("demo", "fake-d"), okAt("demo", "fake-c"))
	if _, err := f.call("demo", lastChange, resolved()); err != nil {
		t.Fatal(err)
	}
	f.inner.reports()
}

func TestNoHoldPassesTheRoute(t *testing.T) {
	f := newFixture(t)
	want := []core.Attempt{attempt("demo", "fake-d", &core.VendorError{Kind: core.ErrTimeout}, 0), okAt("demo", "fake-c")}
	f.inner.reports(want...)
	r := resolved()
	got, err := f.call("demo", 7, r)
	if err != nil {
		t.Fatal(err)
	}
	if f.inner.last() != r {
		t.Error("with no hold, the inner router did not get the caller's *core.Resolved")
	}
	if len(got) != 2 || got[0].Target.Vendor != "fake-d" || got[0].Err == nil || got[1].Target.Vendor != "fake-c" || got[1].Err != nil {
		t.Errorf("attempts = %+v, want fake-d's timeout then fake-c's success", got)
	}
	f.close()
	if n := len(f.store.setCalls()); n != 0 {
		t.Errorf("SetHold was called %d times", n)
	}
}

func TestBillingSetsAHold(t *testing.T) {
	f := newFixture(t)
	f.inner.reports(billingAt("demo", "fake-d"), okAt("demo", "fake-c"))
	got, err := f.call("demo", 7, resolved())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Err == nil || got[0].Err.Kind != core.ErrBilling {
		t.Fatalf("the caller's attempts = %+v, want the billing attempt then the success", got)
	}

	// The next call's route drops fake-d and keeps both tiers.
	f.inner.reports()
	r := resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	in := f.inner.last()
	if in == r || !sameRoute(in, []string{}, []string{"fake-c"}) {
		t.Errorf("the inner route = %v, want [[] [fake-c]] in a copy", routeOf(in))
	}
	if in.Model.Route[0].Pool == nil || in.Model.Route[0].Pool.Initial != 4 {
		t.Errorf("the emptied tier lost its pool: %+v", in.Model.Route[0])
	}
	if !sameRoute(r, []string{"fake-d"}, []string{"fake-c"}) {
		t.Errorf("the caller's route changed: %v", routeOf(r))
	}

	f.close()
	sets := f.store.setCalls()
	want := core.VendorHold{Project: "demo", Vendor: "fake-d", KeyID: "", Reason: "billing", HeldUntil: start.Add(10 * time.Minute), SetAt: start}
	if len(sets) != 1 || sets[0] != want {
		t.Errorf("SetHold calls = %+v, want one %+v", sets, want)
	}
	alerts := f.alerts.all()
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v, want one", alerts)
	}
	a := alerts[0]
	if a.Kind != core.BudgetAlertVendorBilling || a.Budget != "" || a.DefHash != "" || a.Bucket != "vendor=fake-d,key_id=" ||
		!a.WindowStart.Equal(start.Truncate(time.Hour)) || a.Vendor != "fake-d" || a.KeyID != "" || a.Project != "demo" || !a.FiredAt.Equal(start) {
		t.Errorf("alert = %+v", a)
	}
}

func TestBillingRefusalSetsNoHold(t *testing.T) {
	f := newFixture(t)
	// A billing error with no HTTP status is a refusal bobr made, not the vendor's answer.
	f.inner.reports(attempt("demo", "fake-d", &core.VendorError{Kind: core.ErrBilling}, 0), okAt("demo", "fake-c"))
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	f.inner.reports()
	r := resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	if f.inner.last() != r {
		t.Errorf("a refusal held fake-d: the inner route = %v", routeOf(f.inner.last()))
	}
	f.close()
	if sets := f.store.setCalls(); len(sets) != 0 || len(f.alerts.all()) != 0 {
		t.Errorf("a refusal set a hold %+v or fired an alert", sets)
	}
}

func TestHoldIsPerProject(t *testing.T) {
	f := newFixture(t)
	f.holdFakeD(t, 7)
	r := resolved()
	if _, err := f.call("other", 3, r); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{"fake-d"}, []string{"fake-c"}) {
		t.Errorf("a hold of demo changed other's route: %v", routeOf(f.inner.last()))
	}
}

func TestHoldIsPerKey(t *testing.T) {
	f := newFixture(t)
	// fake-d with a tenant key answers billing: the operator's key of fake-d stays in the route.
	tenantD := core.RouteVendor{Vendor: "fake-d", Credential: "k1"}
	billing := billingAt("demo", "fake-d")
	billing.Target.Route = tenantD
	f.inner.reports(billing)
	r := resolved()
	r.Model.Route[0].Vendors = append(r.Model.Route[0].Vendors, tenantD)
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	f.inner.reports()
	r = resolved()
	r.Model.Route[0].Vendors = append(r.Model.Route[0].Vendors, tenantD)
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	in := f.inner.last()
	if got := in.Model.Route[0].Vendors; len(got) != 1 || got[0].Credential != "" {
		t.Errorf("tier 0 = %+v, want only the operator's fake-d", got)
	}
	f.close()
	if sets := f.store.setCalls(); len(sets) != 1 || sets[0].KeyID != "k1" {
		t.Errorf("SetHold calls = %+v, want one of key k1", sets)
	}
	if a := f.alerts.all(); len(a) != 1 || a[0].Bucket != "vendor=fake-d,key_id=k1" || a[0].KeyID != "k1" {
		t.Errorf("alerts = %+v, want one of key k1", a)
	}
}

func TestVendorBillingAlertOncePerHour(t *testing.T) {
	f := newFixture(t)
	for range 3 {
		f.holdFakeD(t, 7)
		f.clock.add(11 * time.Minute) // past the hold, so the next call probes fake-d
	}
	if n := len(f.alerts.all()); n != 1 {
		t.Fatalf("three billing answers in one hour fired %d alerts, want 1", n)
	}
	f.clock.add(time.Hour)
	f.holdFakeD(t, 7)
	alerts := f.alerts.all()
	if len(alerts) != 2 || !alerts[1].WindowStart.Equal(start.Add(time.Hour+33*time.Minute).Truncate(time.Hour)) {
		t.Fatalf("alerts = %+v, want a second one in the next hour", alerts)
	}
}

func TestProbeAfterTheHold(t *testing.T) {
	f := newFixture(t)
	f.holdFakeD(t, 7)
	f.clock.add(10*time.Minute + time.Second)

	var second *core.Resolved
	f.inner.mu.Lock()
	f.inner.do = func(ctx context.Context, snap *core.Snapshot, r *core.Resolved, onAttempt func(core.Attempt)) error {
		if second == nil {
			second = resolved()
			f.inner.mu.Lock()
			f.inner.do = nil
			f.inner.mu.Unlock()
			if _, err := f.call("demo", 7, second); err != nil {
				t.Error(err)
			}
		}
		onAttempt(okAt("demo", "fake-d"))
		return nil
	}
	f.inner.mu.Unlock()
	r := resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	if f.inner.calls() != 3 {
		t.Fatalf("the inner router ran %d times, want 3", f.inner.calls())
	}
	if got := f.inner.got[1]; !sameRoute(got, []string{"fake-d"}, []string{"fake-c"}) {
		t.Errorf("the probe call's route = %v, want fake-d kept", routeOf(got))
	}
	if got := f.inner.got[2]; !sameRoute(got, []string{}, []string{"fake-c"}) {
		t.Errorf("the call during the probe = %v, want fake-d dropped", routeOf(got))
	}

	// The probe succeeded: the hold is gone, and it had ended, so nothing was released.
	r = resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	if f.inner.last() != r {
		t.Errorf("after the probe, the route = %v, want the caller's", routeOf(f.inner.last()))
	}
	f.close()
	if rel := f.store.releaseCalls(); len(rel) != 0 {
		t.Errorf("ReleaseHold calls = %+v, want none: the hold had ended", rel)
	}
}

func TestProbeThatFailsHoldsAgain(t *testing.T) {
	f := newFixture(t)
	f.holdFakeD(t, 7)
	f.clock.add(10*time.Minute + time.Second)
	probeAt := f.clock.Now()
	f.holdFakeD(t, 7) // the probe answers billing
	r := resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Errorf("after a failed probe, the route = %v, want fake-d dropped", routeOf(f.inner.last()))
	}
	f.clock.add(10*time.Minute - time.Second)
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Errorf("9:59 after the failed probe, the route = %v, want fake-d still held", routeOf(f.inner.last()))
	}
	f.close()
	sets := f.store.setCalls() // the background writes may land in either order
	if len(sets) != 2 || !slices.ContainsFunc(sets, func(h core.VendorHold) bool { return h.HeldUntil.Equal(probeAt.Add(10 * time.Minute)) }) {
		t.Errorf("SetHold calls = %+v, want a second one until %v", sets, probeAt.Add(10*time.Minute))
	}
	if n := len(f.alerts.all()); n != 1 {
		t.Errorf("%d alerts fired in one hour, want 1", n)
	}
}

func TestProbeNotTriedIsFreed(t *testing.T) {
	f := newFixture(t)
	f.holdFakeD(t, 7)
	f.clock.add(10*time.Minute + time.Second)
	f.inner.reports(okAt("demo", "fake-c"))
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{"fake-d"}, []string{"fake-c"}) {
		t.Fatalf("the first call after the hold = %v, want the probe", routeOf(f.inner.last()))
	}
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{"fake-d"}, []string{"fake-c"}) {
		t.Errorf("the call after an untried probe = %v, want the probe again", routeOf(f.inner.last()))
	}
}

// A vendor call that panics up through the inner router still frees the probe it took.
func TestProbeFreedWhenTheCallPanics(t *testing.T) {
	f := newFixture(t)
	f.holdFakeD(t, 7)
	f.clock.add(10*time.Minute + time.Second)
	f.inner.mu.Lock()
	f.inner.do = func(context.Context, *core.Snapshot, *core.Resolved, func(core.Attempt)) error {
		panic("the vendor call broke")
	}
	f.inner.mu.Unlock()
	func() {
		defer func() { _ = recover() }()
		_, _ = f.call("demo", 7, resolved())
		t.Error("the inner router's panic did not reach the caller")
	}()
	if !sameRoute(f.inner.last(), []string{"fake-d"}, []string{"fake-c"}) {
		t.Fatalf("the first call after the hold = %v, want the probe", routeOf(f.inner.last()))
	}
	f.inner.reports(okAt("demo", "fake-c"))
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{"fake-d"}, []string{"fake-c"}) {
		t.Errorf("the call after a probe whose call panicked = %v, want the probe again", routeOf(f.inner.last()))
	}
}

// A panic inside a locked section is recovered with the lock released, so later calls do not wait on it.
func TestLockReleasedAfterAPanic(t *testing.T) {
	f := newFixture(t)
	f.h.alerted = nil // hold's write to it panics, with h.mu held
	f.inner.reports(billingAt("demo", "fake-d"))
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !f.h.mu.TryLock() {
		f.h.mu.Unlock() // so Close in the cleanup does not wait forever
		t.Fatal("h.mu is still locked after a panic while setting a hold")
	}
	f.h.mu.Unlock()
	if n := f.logs.warns(); n != 1 {
		t.Errorf("%d warnings logged, want the panic's 1: %s", n, f.logs)
	}
}

// A hold that had not ended and is gone from the store was released elsewhere: budget.holds ends this
// process's gate circuit of that key. A hold that ended, or one this process just set, is no release.
func TestReleaseElsewhereClosesTheGate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.holdFakeD(t, 7) // set here, until start + 10 minutes
	f.store.holdRows = []core.VendorHold{
		{Project: "demo", Vendor: "fake-d", Reason: "billing", HeldUntil: start.Add(10 * time.Minute), SetAt: start},
		{Project: "demo", Vendor: "fake-c", KeyID: "tk_1", Reason: "billing", HeldUntil: start.Add(10 * time.Minute), SetAt: start},
	}
	if err := f.h.reread(ctx); err != nil {
		t.Fatal(err)
	}
	// Both are released elsewhere; fake-d was set here 10 seconds ago, so it is kept for now.
	f.clock.add(10 * time.Second)
	f.store.holdRows = nil
	if err := f.h.reread(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := f.gate.all(), []string{"demo/fake-c/tk_1"}; !slices.Equal(got, want) {
		t.Fatalf("gate circuits closed %v, want %v", got, want)
	}
	// 30 seconds after it was set, the store's answer stands for fake-d too.
	f.clock.add(30 * time.Second)
	if err := f.h.reread(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := f.gate.all(), []string{"demo/fake-c/tk_1", "demo/fake-d/"}; !slices.Equal(got, want) {
		t.Fatalf("gate circuits closed %v, want %v", got, want)
	}

	// A hold that ends by itself closes nothing.
	f.store.holdRows = []core.VendorHold{{Project: "demo", Vendor: "fake-c", Reason: "billing", HeldUntil: f.clock.Now().Add(time.Minute)}}
	if err := f.h.reread(ctx); err != nil {
		t.Fatal(err)
	}
	f.clock.add(time.Minute)
	f.store.holdRows = nil
	if err := f.h.reread(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.gate.all(); len(got) != 2 {
		t.Errorf("gate circuits closed %v after a hold ended, want no more", got)
	}
}

func TestChangeLetsOneProbeThrough(t *testing.T) {
	f := newFixture(t)
	f.holdFakeD(t, 7)
	f.clock.add(5 * time.Minute)
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Fatalf("with no change, the route = %v, want fake-d dropped", routeOf(f.inner.last()))
	}

	// A change: the background re-read waits until the test lets it go, and then finds nothing held.
	reading, letGo := make(chan struct{}), make(chan struct{})
	f.store.mu.Lock()
	f.store.holds = func() ([]core.VendorHold, error) {
		close(reading)
		<-letGo
		return []core.VendorHold{}, nil
	}
	f.store.mu.Unlock()
	var during *core.Resolved
	f.inner.mu.Lock()
	f.inner.do = func(ctx context.Context, snap *core.Snapshot, r *core.Resolved, onAttempt func(core.Attempt)) error {
		if during == nil {
			during = resolved()
			f.inner.mu.Lock()
			f.inner.do = nil
			f.inner.mu.Unlock()
			if _, err := f.call("demo", 8, during); err != nil {
				t.Error(err)
			}
		}
		onAttempt(okAt("demo", "fake-d"))
		return nil
	}
	f.inner.mu.Unlock()
	if _, err := f.call("demo", 8, resolved()); err != nil {
		t.Fatal(err)
	}
	<-reading
	if got := f.inner.got[len(f.inner.got)-2]; !sameRoute(got, []string{"fake-d"}, []string{"fake-c"}) {
		t.Errorf("the first call after the change = %v, want the probe", routeOf(got))
	}
	if got := f.inner.last(); !sameRoute(got, []string{}, []string{"fake-c"}) {
		t.Errorf("a concurrent call after the change = %v, want fake-d dropped", routeOf(got))
	}
	close(letGo)
	f.close()
	if n := f.store.reads(); n != 1 {
		t.Errorf("the change started %d reads of the holds, want 1", n)
	}
	want := releaseCall{"demo", core.HoldRelease{Vendor: "fake-d"}, core.Audit{Reason: "a probe call succeeded", Actor: "gateway", ActorKind: "system"}, false}
	if rel := f.store.releaseCalls(); len(rel) != 1 || rel[0] != want {
		t.Errorf("ReleaseHold calls = %+v, want %+v", rel, want)
	}
	if n := f.logs.warns(); n != 0 {
		t.Errorf("%d warnings logged: %s", n, f.logs)
	}

	// An admin released it first: ReleaseHold answers not found, and nothing is logged.
	g := newFixture(t)
	g.store.releaseErr = core.Errorf(core.ErrNotFound, "vendor fake-d is not held")
	g.store.holdRows = []core.VendorHold{{Project: "demo", Vendor: "fake-d", Reason: "billing", HeldUntil: start.Add(10 * time.Minute)}}
	g.holdFakeD(t, 7)
	g.clock.add(5 * time.Minute)
	g.inner.reports(okAt("demo", "fake-d"))
	if _, err := g.call("demo", 8, resolved()); err != nil {
		t.Fatal(err)
	}
	g.close()
	if rel := g.store.releaseCalls(); len(rel) != 1 {
		t.Errorf("ReleaseHold calls = %+v, want one", rel)
	}
	if n := g.logs.warns(); n != 0 {
		t.Errorf("a release an admin made first logged %d warnings: %s", n, g.logs)
	}
}

func TestFirstCallOnlyRecordsTheChangeID(t *testing.T) {
	f := newFixture(t)
	f.store.holdRows = []core.VendorHold{{Project: "demo", Vendor: "fake-d", Reason: "billing", HeldUntil: start.Add(10 * time.Minute)}}
	if err := f.h.Jobs()[0].Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	reads := f.store.reads()
	// The process's first call of demo records its change id: no probe, no re-read.
	if _, err := f.call("demo", 9, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Errorf("the first call = %v, want fake-d dropped", routeOf(f.inner.last()))
	}
	f.close()
	if n := f.store.reads(); n != reads {
		t.Errorf("the first call read the holds %d times", n-reads)
	}
}

func TestEveryEntryHeld(t *testing.T) {
	f := newFixture(t)
	f.inner.reports(billingAt("demo", "fake-d"))
	if _, err := f.call("demo", 7, resolved([]string{"fake-d"})); err != nil {
		t.Fatal(err)
	}
	f.inner.reports()
	f.clock.add(6 * time.Minute)
	calls := f.inner.calls()
	got, err := f.call("demo", 7, resolved([]string{"fake-d"}))
	if f.inner.calls() != calls {
		t.Error("with every entry held, the inner router was called")
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBilling || ve.HTTPStatus != 0 || ve.RetryAfter != 4*time.Minute ||
		!strings.Contains(ve.Message, "bobr capacity release --vendor fake-d") {
		t.Fatalf("Do = %v, want a billing *core.VendorError naming the release", err)
	}
	if len(got) != 1 || got[0].Target.Vendor != "fake-d" || got[0].Target.Tier != 0 || got[0].Err != ve || got[0].HTTPStatus != 0 ||
		!got[0].StartedAt.Equal(f.clock.Now()) {
		t.Errorf("attempts = %+v, want one refused attempt for fake-d", got)
	}
	want := "bobr: vendor fake-d is held until " + start.Add(10*time.Minute).Format(time.RFC3339) +
		" after it answered that the account has no money; run bobr capacity release --vendor fake-d once it is paid"
	if ve.Message != want {
		t.Errorf("message = %q, want %q", ve.Message, want)
	}

	// A route naming a vendor the snapshot does not have passes through unchanged.
	r := resolved([]string{"fake-d"})
	snap := snapOf("demo", 7)
	delete(snap.Vendors, "fake-d")
	if err := f.router.Do(context.Background(), snap, r, core.RouteHints{}, nil, func(core.Attempt) {}); err != nil {
		t.Fatal(err)
	}
	if f.inner.last() != r {
		t.Errorf("with the vendor missing from the snapshot, the inner route = %v, want the caller's", routeOf(f.inner.last()))
	}
	f.close()
	if n := len(f.store.setCalls()); n != 1 {
		t.Errorf("SetHold was called %d times, want once", n)
	}
}

func TestHoldsJob(t *testing.T) {
	f := newFixture(t)
	jobs := f.h.Jobs()
	if len(jobs) != 1 || jobs[0].Name != "budget.holds" || jobs[0].Every != 10*time.Second || !jobs[0].PerProcess {
		t.Fatalf("Jobs() = %+v, want budget.holds every 10s in every process", jobs)
	}
	run := func() error { return jobs[0].Run(context.Background(), nil) }

	f.store.holdRows = []core.VendorHold{{Project: "demo", Vendor: "fake-d", Reason: "billing", HeldUntil: start.Add(10 * time.Minute), SetAt: start}}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Errorf("after a round read a hold, the route = %v, want fake-d dropped", routeOf(f.inner.last()))
	}

	f.store.holdRows, f.store.holdErr = nil, store.ErrNotBuilt
	if err := run(); err != nil {
		t.Errorf("a round answering not built = %v, want nil", err)
	}
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Errorf("after a not-built round, the route = %v, want fake-d still dropped", routeOf(f.inner.last()))
	}

	f.store.holdRows, f.store.holdErr = []core.VendorHold{}, nil
	if err := run(); err != nil {
		t.Fatal(err)
	}
	r := resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	if f.inner.last() != r {
		t.Errorf("after a round found nothing held, the route = %v, want the caller's", routeOf(f.inner.last()))
	}

	// A hold this process set less than 30 seconds ago stays when the store does not list it yet.
	f.holdFakeD(t, 7)
	f.clock.add(29 * time.Second)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Fatal(err)
	}
	if !sameRoute(f.inner.last(), []string{}, []string{"fake-c"}) {
		t.Errorf("a hold set 29s ago was dropped: the route = %v", routeOf(f.inner.last()))
	}
	f.clock.add(2 * time.Second)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	r = resolved()
	if _, err := f.call("demo", 7, r); err != nil {
		t.Fatal(err)
	}
	if f.inner.last() != r {
		t.Errorf("a hold set 31s ago and not in the store stayed: the route = %v", routeOf(f.inner.last()))
	}

	boom := errors.New("the database is down")
	f.store.holdErr = boom
	if err := run(); !errors.Is(err, boom) {
		t.Errorf("a round answering an error = %v, want it", err)
	}

	if jobs := New(Options{Clock: f.clock}).Jobs(); len(jobs) != 0 {
		t.Errorf("with no store, Jobs() = %+v, want none", jobs)
	}
}

func TestHoldNeverFailsTheCall(t *testing.T) {
	inner := &fakeInner{}
	logs := &syncBuffer{}
	h := New(Options{Store: &fakeStore{}, Clock: panicClock{}, Log: slog.New(slog.NewTextHandler(logs, nil)), Node: "n1"})
	defer h.Close(context.Background())
	sentinel := errors.New("inner result")
	inner.do = func(_ context.Context, _ *core.Snapshot, _ *core.Resolved, onAttempt func(core.Attempt)) error {
		onAttempt(billingAt("demo", "fake-d"))
		onAttempt(okAt("demo", "fake-c"))
		return sentinel
	}
	r := resolved()
	var got []core.Attempt
	err := h.Wrap(inner).Do(context.Background(), snapOf("demo", 7), r, core.RouteHints{}, nil, func(a core.Attempt) { got = append(got, a) })
	if !errors.Is(err, sentinel) {
		t.Errorf("Do = %v, want the inner router's result", err)
	}
	if inner.last() != r {
		t.Error("with a broken clock, the inner router did not get the caller's route")
	}
	if len(got) != 2 {
		t.Errorf("the caller got %d attempts, want 2", len(got))
	}
	planWarns := 0
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "planning the route panicked") {
			planWarns++
		}
	}
	if planWarns != 1 {
		t.Errorf("%d Warn lines for the planning panic, want 1: %s", planWarns, logs)
	}

	// A SetHold that fails: the call's result is unchanged, and one warning is logged.
	f := newFixture(t)
	f.store.setErr = errors.New("the database is down")
	f.inner.reports(billingAt("demo", "fake-d"), okAt("demo", "fake-c"))
	if _, err := f.call("demo", 7, resolved()); err != nil {
		t.Errorf("Do = %v, want nil", err)
	}
	f.close()
	if n := f.logs.warns(); n != 1 {
		t.Errorf("%d warnings logged, want 1: %s", n, f.logs)
	}
}
