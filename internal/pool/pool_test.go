// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

type fakeTransport struct{ http.RoundTripper }

// fakeStore answers LiveNodes and LoadCapacity with nodes and rows, records each SaveCapacity, and
// answers err from all three when it is set. Every other core.Store method is nil and panics.
type fakeStore struct {
	core.Store

	mu    sync.Mutex
	nodes []core.NodeInfo
	rows  []core.VendorCapacity
	err   error
	saves [][]core.VendorCapacity
}

func (s *fakeStore) LiveNodes(context.Context) ([]core.NodeInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nodes, s.err
}

func (s *fakeStore) LoadCapacity(context.Context) ([]core.VendorCapacity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows, s.err
}

func (s *fakeStore) SaveCapacity(_ context.Context, node string, rows []core.VendorCapacity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for i := range rows {
		rows[i].Node = node
	}
	s.saves = append(s.saves, rows)
	return nil
}

func (s *fakeStore) set(f func(s *fakeStore)) { s.mu.Lock(); defer s.mu.Unlock(); f(s) }

// lastSave is the rows of the last save, by vendor.
func (s *fakeStore) lastSave(t *testing.T) map[string]core.VendorCapacity {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.saves) == 0 {
		t.Fatal("nothing saved")
	}
	out := map[string]core.VendorCapacity{}
	for _, r := range s.saves[len(s.saves)-1] {
		out[r.Vendor] = r
	}
	return out
}

func (s *fakeStore) saveCount() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.saves) }

// storePool is a pool on st, a test clock and a counting box, logging to logs.
func storePool(st core.Store, logs *logCount) (*Pool, *testClock) {
	clk := newTestClock()
	return New(Options{Store: st, Box: &countingBox{}, Clock: clk, Log: slog.New(logs), Node: "n-self"}), clk
}

func runJob(t *testing.T, p *Pool) error {
	t.Helper()
	return p.Jobs()[0].Run(context.Background(), nil)
}

func TestRateLimitTransportWraps(t *testing.T) {
	if got := RateLimitTransport(&fakeTransport{}); got == nil {
		t.Errorf("RateLimitTransport(rt) = nil, want a transport")
	}
	if got := RateLimitTransport(nil); got == nil {
		t.Errorf("RateLimitTransport(nil) = nil, want a transport")
	}
}

func TestCapacityJobAndClose(t *testing.T) {
	st, logs := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}}}, &logCount{}
	p, _ := storePool(st, logs)
	inner := &fakeInner{}
	if p.Wrap(inner) == core.Router(inner) {
		t.Fatal("Wrap(inner) returned inner")
	}

	jobs := p.Jobs()
	if len(jobs) != 1 || jobs[0].Name != "budget.capacity" || jobs[0].Every != 30*time.Second || !jobs[0].PerProcess ||
		jobs[0].Run == nil || jobs[0].Drain != nil {
		t.Fatalf("Jobs() = %+v, want budget.capacity every 30 s in every process", jobs)
	}

	// alpha learns from a success, beta has its headers' limits, gamma is never tried.
	snap := testSnap()
	g := core.RouteVendor{Vendor: "gamma", VendorModel: "m-1"}
	res := poolRes(core.PoolSpec{Initial: 2}, alpha(), beta(), g)
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	withHeaders := func(ctx context.Context, t core.Target) core.Attempt {
		core.ReportRateLimit(ctx, core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5999, LimitTokens: 100000, RemainingTokens: 99000})
		return core.Attempt{Target: t, HTTPStatus: 200}
	}
	if err := p.Wrap(&fakeInner{sends: []string{"beta"}}).Do(context.Background(), snap, res, core.RouteHints{}, withHeaders, noAttempt); err != nil {
		t.Fatal(err)
	}

	if err := runJob(t, p); err != nil {
		t.Fatalf("round: %v", err)
	}
	rows := st.lastSave(t)
	if len(rows) != 3 {
		t.Fatalf("saved %+v, want one row per member", rows)
	}
	a, b, c := rows["alpha"], rows["beta"], rows["gamma"]
	if a.Credential != Fingerprint("http://alpha.test/v1", "sk-alpha") || a.VendorModel != "m-1" || a.Node != "n-self" ||
		a.Project != "demo" || a.Concurrency != 2.5 || a.LimitsSource != sourceLearned || a.InFlight != 0 {
		t.Errorf("alpha row = %+v, want L 2.5 learned, under alpha's credential", a)
	}
	if b.RPM != 6000 || b.TPM != 100000 || b.LimitsSource != sourceVendorHeader || b.Concurrency != 2.5 {
		t.Errorf("beta row = %+v, want rpm 6000 and tpm 100000 from vendor_header", b)
	}
	if c.Credential != Fingerprint("http://gamma.test/v1", "") || c.Concurrency != 2 || c.LimitsSource != sourceConfig {
		t.Errorf("gamma row = %+v, want its start, 2, from config", c)
	}

	// Close saves once, however often it is called.
	n := st.saveCount()
	p.Close(context.Background())
	p.Close(context.Background())
	if got := st.saveCount(); got != n+1 {
		t.Errorf("two Close calls saved %d times, want once", got-n)
	}
	if w := logs.count(); w != 0 {
		t.Errorf("%d warnings, want none", w)
	}
}

func TestCapacityNotBuilt(t *testing.T) {
	st, logs := &fakeStore{err: store.ErrNotBuilt, rows: []core.VendorCapacity{{Credential: Fingerprint("http://alpha.test/v1", "sk-alpha"),
		VendorModel: "m-1", Node: "n-old", Concurrency: 9}}}, &logCount{}
	p, _ := storePool(st, logs)
	if err := runJob(t, p); err != nil {
		t.Fatalf("round with nothing built = %v, want nil", err)
	}
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 3}, alpha(), beta())
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if l := limitNow(p, memberOf(p, snap, res, 0)); l != 3 {
		t.Errorf("L = %v with nothing built, want the pool's initial 3", l)
	}
	if err := runJob(t, p); err != nil {
		t.Fatalf("second round = %v, want nil", err)
	}
	p.Close(context.Background())
	if w := logs.count(); w != 0 {
		t.Errorf("%d warnings with nothing built, want none above Debug", w)
	}

	// Another store error is returned and saves nothing.
	st.set(func(s *fakeStore) { s.err = context.DeadlineExceeded })
	if err := runJob(t, p); err == nil {
		t.Error("round with a failing store = nil, want its error")
	}
}

func TestStartValues(t *testing.T) {
	cred := Fingerprint("http://alpha.test/v1", "sk-alpha")
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	row := func(node string, l float64, ago time.Duration) core.VendorCapacity {
		return core.VendorCapacity{Credential: cred, VendorModel: "m-1", Node: node, Concurrency: l, UpdatedAt: now.Add(-ago)}
	}
	for _, c := range []struct {
		name  string
		nodes []string
		rows  []core.VendorCapacity
		spec  core.PoolSpec
		limit int // alpha's limits.concurrency
		want  float64
	}{
		{"two live processes", []string{"n-self", "n-2", "n-3"}, []core.VendorCapacity{row("n-2", 6, 0), row("n-3", 9, 0), row("n-gone", 50, time.Hour)},
			core.PoolSpec{Initial: 2}, 0, 5},
		{"no live process: the newest row", []string{"n-self"}, []core.VendorCapacity{row("n-old", 3, time.Hour), row("n-newer", 7, 0)},
			core.PoolSpec{Initial: 2}, 0, 7},
		{"this process's own row is not another's", []string{"n-self"}, []core.VendorCapacity{row("n-self", 7, 0)},
			core.PoolSpec{Initial: 2}, 0, 7},
		{"nothing saved: initial", []string{"n-self"}, nil, core.PoolSpec{Initial: 2}, 0, 2},
		{"nothing saved, no initial: 4", nil, nil, core.PoolSpec{}, 0, 4},
		{"clamped to the ceiling", nil, []core.VendorCapacity{row("n-old", 300, 0)}, core.PoolSpec{}, 64, 64},
		{"clamped to min", nil, []core.VendorCapacity{row("n-old", 0.5, 0)}, core.PoolSpec{Min: 2}, 0, 2},
		{"initial clamped to the ceiling", nil, nil, core.PoolSpec{Initial: 10}, 6, 6},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := &fakeStore{rows: c.rows}
			for _, n := range c.nodes {
				st.nodes = append(st.nodes, core.NodeInfo{ID: n})
			}
			p, _ := storePool(st, &logCount{})
			if err := runJob(t, p); err != nil {
				t.Fatal(err)
			}
			a := alpha()
			a.Limits.Concurrency = c.limit
			snap, res := testSnap(), poolRes(c.spec, a, beta())
			if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
				t.Fatal(err)
			}
			if l := limitNow(p, memberOf(p, snap, res, 0)); !nearly(l, c.want) {
				t.Errorf("alpha starts at %v, want %v", l, c.want)
			}
		})
	}

	// The live count splits the headers' limits.
	st := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}, {ID: "n-2"}}}
	p, _ := storePool(st, &logCount{})
	if err := runJob(t, p); err != nil {
		t.Fatal(err)
	}
	snap, res := testSnap(), poolRes(core.PoolSpec{}, alpha(), beta())
	withHeaders := func(ctx context.Context, t core.Target) core.Attempt {
		core.ReportRateLimit(ctx, core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5999})
		return core.Attempt{Target: t, HTTPStatus: 200}
	}
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, withHeaders, noAttempt); err != nil {
		t.Fatal(err)
	}
	if s := memberOf(p, snap, res, 0).learner.State(); s.RPM != 3000 {
		t.Errorf("rpm = %d with two live processes, want 6000 / 2", s.RPM)
	}
}

func TestResetIsForgotten(t *testing.T) {
	st := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}}}
	p, _ := storePool(st, &logCount{})
	snap, res := testSnap(), poolRes(core.PoolSpec{Initial: 2}, alpha(), beta())
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	ma := memberOf(p, snap, res, 0)
	setMember(p, ma, 9, 0)

	// Round one saves L 9.
	if err := runJob(t, p); err != nil {
		t.Fatal(err)
	}
	if r := st.lastSave(t)["alpha"]; r.Concurrency != 9 {
		t.Fatalf("round one saved %+v, want L 9", r)
	}
	// Round two finds its row: L stays.
	st.set(func(s *fakeStore) { s.rows = append([]core.VendorCapacity(nil), s.saves[len(s.saves)-1]...) })
	if err := runJob(t, p); err != nil {
		t.Fatal(err)
	}
	if r := st.lastSave(t)["alpha"]; r.Concurrency != 9 {
		t.Fatalf("round two saved %+v, want L 9 still", r)
	}
	// A reset deleted alpha's rows: round three forgets L and saves the start value.
	st.set(func(s *fakeStore) {
		var kept []core.VendorCapacity
		for _, r := range s.rows {
			if r.Vendor != "alpha" {
				kept = append(kept, r)
			}
		}
		s.rows = kept
	})
	if err := runJob(t, p); err != nil {
		t.Fatal(err)
	}
	if l := limitNow(p, ma); l != 2 {
		t.Errorf("after the reset L = %v, want the start value 2", l)
	}
	rows := st.lastSave(t)
	if r := rows["alpha"]; r.Concurrency != 2 || r.LimitsSource != sourceConfig {
		t.Errorf("round three saved %+v, want 2 from config, not 9", r)
	}
	if r := rows["beta"]; r.Concurrency != 2 {
		t.Errorf("beta was not reset, yet saved %+v", r)
	}
}

func TestResetBeforeTheMemberIsMade(t *testing.T) {
	cred := Fingerprint("http://alpha.test/v1", "sk-alpha")
	saved := []core.VendorCapacity{{Credential: cred, VendorModel: "m-1", Node: "n-old", Concurrency: 9}}
	call := func(t *testing.T, p *Pool) {
		t.Helper()
		snap, res := testSnap(), poolRes(core.PoolSpec{Initial: 2}, alpha(), beta())
		if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Fatal(err)
		}
	}
	reset := func(s *fakeStore) { s.rows = nil } // bobr capacity reset deletes every process's rows
	for _, c := range []struct {
		name  string
		steps []func(t *testing.T, p *Pool, st *fakeStore)
	}{
		// Round one loads alpha's 9, the reset comes, round two runs, and only then does a call make alpha.
		{"reset before the first call", []func(*testing.T, *Pool, *fakeStore){
			func(_ *testing.T, _ *Pool, st *fakeStore) { st.set(reset) },
			func(t *testing.T, p *Pool, _ *fakeStore) { mustRound(t, p) },
			func(t *testing.T, p *Pool, _ *fakeStore) { call(t, p) },
		}},
		// Round one loads alpha's 9, a call makes alpha at 9, and the reset comes before alpha is saved.
		{"reset before the first save", []func(*testing.T, *Pool, *fakeStore){
			func(t *testing.T, p *Pool, _ *fakeStore) { call(t, p) },
			func(_ *testing.T, _ *Pool, st *fakeStore) { st.set(reset) },
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}}, rows: saved}
			p, _ := storePool(st, &logCount{})
			mustRound(t, p) // the seed: alpha starts at 9
			for _, step := range c.steps {
				step(t, p, st)
			}
			mustRound(t, p)
			snap, res := testSnap(), poolRes(core.PoolSpec{Initial: 2}, alpha(), beta())
			if l := limitNow(p, memberOf(p, snap, res, 0)); l != 2 {
				t.Errorf("after the reset alpha's L = %v, want its initial 2", l)
			}
			if r := st.lastSave(t)["alpha"]; r.Concurrency != 2 {
				t.Errorf("the round saved %+v, want 2, not the 9 loaded before the reset", r)
			}
		})
	}

	// With its rows kept, a member made from the seed keeps it.
	st := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}}, rows: saved}
	p, _ := storePool(st, &logCount{})
	mustRound(t, p)
	call(t, p)
	mustRound(t, p)
	if r := st.lastSave(t)["alpha"]; r.Concurrency != 9 {
		t.Errorf("with no reset the round saved %+v, want the seed 9", r)
	}
}

// A reset that another process saves over before this process's next round: the seed is rebuilt each
// round, so a member made later starts from the rows saved now, not from the load before the reset.
func TestSeedFollowsEachRound(t *testing.T) {
	cred := Fingerprint("http://alpha.test/v1", "sk-alpha")
	st := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}},
		rows: []core.VendorCapacity{{Credential: cred, VendorModel: "m-1", Node: "n-old", Concurrency: 9}}}
	p, _ := storePool(st, &logCount{})
	mustRound(t, p) // the seed: alpha would start at 9
	// An admin resets alpha, then process n-b serves it and saves its start value 2 before this round.
	st.set(func(s *fakeStore) {
		s.nodes = []core.NodeInfo{{ID: "n-self"}, {ID: "n-b"}}
		s.rows = []core.VendorCapacity{{Credential: cred, VendorModel: "m-1", Node: "n-b", Concurrency: 2}}
	})
	mustRound(t, p)
	snap, res := testSnap(), poolRes(core.PoolSpec{Initial: 2}, alpha(), beta())
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	// One other live process at 2: this one starts at its share, 2 / (1 + 1).
	if l := limitNow(p, memberOf(p, snap, res, 0)); l != 1 {
		t.Errorf("after the reset alpha starts at %v, want 1 from n-b's row, not the 9 loaded before it", l)
	}
	mustRound(t, p)
	if r := st.lastSave(t)["alpha"]; r.Concurrency != 1 {
		t.Errorf("the round saved %+v, want 1", r)
	}
}

// A lowered limits.concurrency holds the saved limit to the new ceiling, as it holds the calls.
func TestSaveHoldsLToALoweredCeiling(t *testing.T) {
	st := &fakeStore{nodes: []core.NodeInfo{{ID: "n-self"}}}
	p, _ := storePool(st, &logCount{})
	snap, a := testSnap(), alpha()
	a.Limits.Concurrency = 64
	setMember(p, memberOf(p, snap, poolRes(core.PoolSpec{}, a), 0), 60, 0)

	a.Limits.Concurrency = 8
	inner := &fakeInner{}
	if err := p.Wrap(inner).Do(context.Background(), snap, poolRes(core.PoolSpec{}, a), core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if c := inner.last().Model.Route[0].Vendors[0].Limits.Concurrency; c != 8 {
		t.Fatalf("concurrency = %d under the lowered ceiling, want 8", c)
	}
	mustRound(t, p)
	if r := st.lastSave(t)["alpha"]; r.Concurrency != 8 {
		t.Errorf("saved %+v, want L 60 held to the new ceiling 8", r)
	}
	// Raised again, the saved limit is L again. The store keeps the row saved last, so no reset.
	st.set(func(s *fakeStore) { s.rows = append([]core.VendorCapacity(nil), s.saves[len(s.saves)-1]...) })
	a.Limits.Concurrency = 64
	if err := p.Wrap(inner).Do(context.Background(), snap, poolRes(core.PoolSpec{}, a), core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	mustRound(t, p)
	if r := st.lastSave(t)["alpha"]; r.Concurrency != 60 {
		t.Errorf("saved %+v after the ceiling went back to 64, want L 60", r)
	}
}

func mustRound(t *testing.T, p *Pool) {
	t.Helper()
	if err := runJob(t, p); err != nil {
		t.Fatal(err)
	}
}

func TestIdleMembersAreForgotten(t *testing.T) {
	st := &fakeStore{}
	p, clk := storePool(st, &logCount{})
	snap, res := testSnap(), poolRes(core.PoolSpec{}, alpha(), beta())
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	clk.Advance(30 * time.Minute)
	if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	clk.Advance(31 * time.Minute)
	if err := runJob(t, p); err != nil {
		t.Fatal(err)
	}
	// Both were saved; beta, made 61 minutes ago and never tried, is then forgotten, alpha stays.
	if rows := st.lastSave(t); len(rows) != 2 {
		t.Errorf("saved %+v, want both members", rows)
	}
	var keys []string
	p.locked(func() {
		for _, m := range p.members {
			keys = append(keys, m.vendor)
		}
	})
	sort.Strings(keys)
	if len(keys) != 1 || keys[0] != "alpha" {
		t.Errorf("members after the round = %v, want alpha alone", keys)
	}
}
