// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// stateStore is a core.Store holding project demo's snapshot and its counted spend in memory. Any other
// call panics on the nil interface.
type stateStore struct {
	core.Store
	mu       sync.Mutex
	snap     *core.Snapshot
	spent    map[string]map[string]float64 // budget name to bucket to spent, for any def hash and window
	counting map[string]bool               // budget names whose recount has not finished
	listErr  error                         // ListProjects answers it
	stateErr error                         // BudgetState answers it
	seq      uint64                        // BudgetState answers it
	hook     func([]core.CallRow)
}

func (f *stateStore) SetCountHook(hook func([]core.CallRow)) { f.hook = hook }

func (f *stateStore) ListProjects(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []string{"demo"}, f.listErr
}

func (f *stateStore) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
	}
	return f.snap, nil
}

func (f *stateStore) BudgetState(ctx context.Context, project string, keys []core.BudgetKey) ([]core.BudgetCount, uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stateErr != nil {
		return nil, 0, f.stateErr
	}
	out := make([]core.BudgetCount, len(keys))
	for i, k := range keys {
		out[i] = core.BudgetCount{Key: k, Counting: f.counting[k.Budget], Buckets: maps.Clone(f.spent[k.Budget])}
		if out[i].Buckets == nil {
			out[i].Buckets = map[string]float64{}
		}
	}
	return out, f.seq, nil
}

// fakeClock is a clock a test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// recAlerter keeps what it is given.
type recAlerter struct {
	mu     sync.Mutex
	alerts []core.BudgetAlert
}

func (a *recAlerter) Queue(al core.BudgetAlert) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.alerts = append(a.alerts, al)
}

func (a *recAlerter) Take() []core.BudgetAlert {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.alerts
	a.alerts = nil
	return out
}

// testEnv is a Service on a stateStore, a registry over it, a fake clock and a recording alerter.
type testEnv struct {
	st     *stateStore
	reg    *registry.Memory
	clock  *fakeClock
	alerts *recAlerter
	s      *Service
}

// newEnv builds a test env at 12:00 UTC on 2026-03-11 with project demo holding vendors fake-a and
// fake-b, model small-1 routed [fake-a] [fake-b], and the budgets given as JSON specs by name.
func newEnv(t *testing.T, budgets map[string]string) *testEnv {
	t.Helper()
	e := &testEnv{st: &stateStore{spent: map[string]map[string]float64{}, counting: map[string]bool{}},
		clock: &fakeClock{t: time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)}, alerts: &recAlerter{}}
	e.reg = registry.New(e.st, time.Hour, slog.New(slog.DiscardHandler))
	e.setBudgets(t, budgets)
	e.s = New(Options{Store: e.st, Registry: e.reg, Clock: e.clock, Alerter: e.alerts, Node: "n1"})
	return e
}

// setBudgets replaces the project's budgets, filling their defaults as the store does.
func (e *testEnv) setBudgets(t *testing.T, budgets map[string]string) {
	t.Helper()
	specs := map[string]core.BudgetSpec{}
	for name, js := range budgets {
		var spec core.BudgetSpec
		if err := json.Unmarshal([]byte(js), &spec); err != nil {
			t.Fatalf("budget %s: %v", name, err)
		}
		specs[name] = spec.Defaults()
	}
	e.st.mu.Lock()
	last := int64(0)
	if e.st.snap != nil {
		last = e.st.snap.LastChangeID
	}
	e.st.snap = &core.Snapshot{Project: "demo", LastChangeID: last + 1,
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}, "fake-b": {Adapter: "anthropic", BaseURL: "http://127.0.0.1:9"}},
		Models:  map[string]core.ModelSpec{"small-1": {Types: []core.OperationType{core.TypeChat}, Route: testRoute()}},
		Budgets: specs}
	e.st.mu.Unlock()
	if err := e.reg.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
}

// testRoute is the two-tier route [fake-a] [fake-b].
func testRoute() []core.Tier {
	return []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1"}}},
	}
}

// spend sets what the store has counted for a budget's buckets, and refreshes the state.
func (e *testEnv) spend(t *testing.T, budget string, buckets map[string]float64) {
	t.Helper()
	e.st.mu.Lock()
	e.st.spent[budget] = buckets
	e.st.mu.Unlock()
	if err := e.s.refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
}

func (e *testEnv) snap(t *testing.T) *core.Snapshot {
	t.Helper()
	snap, err := e.reg.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestViewUnreadable(t *testing.T) {
	e := newEnv(t, map[string]string{"b": `{"limit":10}`})
	spec := e.snap(t).Budgets["b"]

	// In the first 10 seconds a project never refreshed reads zero.
	if v, err := e.s.view("demo", "b", spec, "", e.clock.Now()); err != nil || v.Spent() != 0 || v.Limit != 10 {
		t.Fatalf("before any refresh: %+v %v, want zero", v, err)
	}
	e.clock.add(11 * time.Second)
	if _, err := e.s.view("demo", "b", spec, "", e.clock.Now()); !errors.Is(err, errUnreadable) {
		t.Fatalf("never refreshed after 10 s: %v, want errUnreadable", err)
	}

	e.spend(t, "b", map[string]float64{"": 4})
	v, err := e.s.view("demo", "b", spec, "", e.clock.Now())
	if err != nil || v.Counted != 4 || v.Spent() != 4 {
		t.Fatalf("after a refresh: %+v %v, want 4 counted", v, err)
	}
	if got := e.s.projects(); !slices.Equal(got, []string{"demo"}) {
		t.Errorf("projects %v, want [demo]", got)
	}
	if vs := e.s.views("demo", e.clock.Now()); len(vs) != 1 || vs[0].Bucket != "" || vs[0].Counted != 4 || vs[0].Budget != "b" {
		t.Errorf("views %+v, want b's one bucket at 4", vs)
	}

	// A failed refresh makes the state unreadable at once, and keeps the old numbers for later.
	e.st.mu.Lock()
	e.st.stateErr = errors.New("connection refused")
	e.st.mu.Unlock()
	if err := e.s.refresh(context.Background()); err == nil {
		t.Fatal("a failing refresh answered no error")
	}
	if _, err := e.s.view("demo", "b", spec, "", e.clock.Now()); !errors.Is(err, errUnreadable) {
		t.Fatalf("after a failed refresh: %v, want errUnreadable", err)
	}
	if vs := e.s.views("demo", e.clock.Now()); vs != nil {
		t.Errorf("views while unreadable: %+v, want none", vs)
	}
	e.st.mu.Lock()
	e.st.stateErr = nil
	e.st.mu.Unlock()
	e.spend(t, "b", map[string]float64{"": 4})

	// A success older than 10 seconds is unreadable too.
	e.clock.add(9 * time.Second)
	if _, err := e.s.view("demo", "b", spec, "", e.clock.Now()); err != nil {
		t.Fatalf("9 s after a refresh: %v", err)
	}
	e.clock.add(time.Second)
	if _, err := e.s.view("demo", "b", spec, "", e.clock.Now()); !errors.Is(err, errUnreadable) {
		t.Fatalf("10 s after a refresh: %v, want errUnreadable", err)
	}
	// So is every project when the projects cannot be listed.
	e.st.mu.Lock()
	e.st.listErr = errors.New("connection refused")
	e.st.mu.Unlock()
	if err := e.s.refresh(context.Background()); err == nil {
		t.Fatal("a refresh that cannot list the projects answered no error")
	}
	if _, err := e.s.view("demo", "b", spec, "", e.clock.Now()); !errors.Is(err, errUnreadable) {
		t.Fatalf("after a failed listing: %v, want errUnreadable", err)
	}
}

func TestViewWindowRollover(t *testing.T) {
	e := newEnv(t, map[string]string{"daily": `{"window":"day","limit":10}`})
	e.clock.add(11*time.Hour + 59*time.Minute + 55*time.Second) // 23:59:55 on 2026-03-11
	e.spend(t, "daily", map[string]float64{"": 7})
	spec := e.snap(t).Budgets["daily"]
	v, err := e.s.view("demo", "daily", spec, "", e.clock.Now())
	if err != nil || v.Counted != 7 || !v.WindowEnd.Equal(time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("before midnight: %+v %v, want 7 counted", v, err)
	}

	e.clock.add(6 * time.Second) // past the window end; the refresh is 6 s old
	v, err = e.s.view("demo", "daily", spec, "", e.clock.Now())
	if err != nil || v.Counted != 0 || !v.WindowStart.Equal(time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("past the window end: %+v %v, want the new window at 0", v, err)
	}
	// A row counted in the new window adds there at once.
	e.s.counted([]core.CallRow{{ID: "r1", CallID: "c1", Project: "demo", Vendor: "fake-a", Status: "ok", Trusted: true, CostUSD: 2, StartedAt: e.clock.Now()}})
	if v, err = e.s.view("demo", "daily", spec, "", e.clock.Now()); err != nil || v.Counted != 2 {
		t.Fatalf("a row in the new window: %+v %v, want 2", v, err)
	}

	// A budget whose count definition changed reads 0 until the next refresh.
	e.setBudgets(t, map[string]string{"daily": `{"window":"day","limit":10,"match":{"vendor":["fake-a"]}}`})
	if v, err := e.s.view("demo", "daily", e.snap(t).Budgets["daily"], "", e.clock.Now()); err != nil || v.Counted != 0 {
		t.Fatalf("a changed definition: %+v %v, want 0", v, err)
	}
}
