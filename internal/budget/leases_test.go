// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// oneHold is an estimator that holds 1 for usd and calls, and 0 for tokens.
type oneHold struct{}

func (oneHold) Hold(in core.AdmitInput, metric core.BudgetMetric) float64 {
	if metric == core.BudgetTokens {
		return 0
	}
	return 1
}

func (oneHold) Observe(c core.TryCost) {}

func (oneHold) Seed(costs []core.TryCost) {}

// panicHold is an estimator whose Hold panics.
type panicHold struct{ oneHold }

func (panicHold) Hold(in core.AdmitInput, metric core.BudgetMetric) float64 { panic("hold boom") }

// leaseSpy is a store that counts Lease calls by budget, and can make each one sleep first, panic, or
// wait for block after it says so on entered.
type leaseSpy struct {
	core.Store
	mu      sync.Mutex
	calls   map[string]int
	sleep   time.Duration
	panics  bool
	entered chan struct{}
	block   chan struct{}
}

func (l *leaseSpy) Lease(ctx context.Context, req core.LeaseRequest) (core.LeaseGrant, error) {
	l.mu.Lock()
	l.calls[req.Budget]++
	sleep, panics, entered, block := l.sleep, l.panics, l.entered, l.block
	l.mu.Unlock()
	if panics {
		panic("lease boom")
	}
	if block != nil {
		entered <- struct{}{}
		<-block
	}
	time.Sleep(sleep) // a slow store that does not stop at the deadline
	return l.Store.Lease(ctx, req)
}

func (l *leaseSpy) leases(budget string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls[budget]
}

// leaseEnv is one store on a fresh database holding project demo, and a Service per node over it,
// each with a registry and a lease spy of its own.
type leaseEnv struct {
	st     *store.PG
	nodes  []*leaseNode
	budget map[string]core.BudgetSpec // as the snapshot holds them
}

type leaseNode struct {
	s      *Service
	spy    *leaseSpy
	alerts *recAlerter
}

// newLeaseEnv builds project demo with vendors fake-a and fake-b, model small-1 routed [fake-a]
// [fake-b], group support, operation support.metered and the budgets given as JSON by name, and one
// Service per node id, each with the estimator est.
func newLeaseEnv(t *testing.T, budgets map[string]string, est Estimator, nodes ...string) *leaseEnv {
	t.Helper()
	ctx := context.Background()
	e := &leaseEnv{st: testdb.Store(t)}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := e.st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	type obj struct {
		kind       core.Kind
		name, spec string
	}
	objs := []obj{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.metered", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
	}
	for name, spec := range budgets {
		objs = append(objs, obj{core.KindBudget, name, spec})
	}
	for _, o := range objs {
		in := core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := e.st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	log := slog.New(slog.DiscardHandler)
	for _, node := range nodes {
		spy := &leaseSpy{Store: e.st, calls: map[string]int{}}
		reg := registry.New(spy, time.Hour, log)
		if err := reg.Refresh(ctx, "demo"); err != nil {
			t.Fatal(err)
		}
		n := &leaseNode{spy: spy, alerts: &recAlerter{}}
		n.s = New(Options{Store: spy, Registry: reg, Log: log, Node: node, Estimator: est, Alerter: n.alerts})
		if err := n.s.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		e.nodes = append(e.nodes, n)
		snap, err := reg.Snapshot("demo")
		if err != nil {
			t.Fatal(err)
		}
		e.budget = snap.Budgets
	}
	return e
}

// input is one attempt of a call of support.metered on fake-a.
func (e *leaseEnv) input(t *testing.T, callID string) core.AdmitInput {
	t.Helper()
	snap, err := e.nodes[0].s.reg.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	r := &core.Resolved{Operation: "support.metered", Group: "support", Variant: "default", ModelName: "small-1", Model: snap.Models["small-1"]}
	return core.AdmitInput{CallID: callID, Project: "demo", Resolved: r,
		Target: core.Target{Project: "demo", Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Route: core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1"}}}
}

// key is the bucket "" of the named budget in its current window.
func (e *leaseEnv) key(name string) bucketKey {
	spec := e.budget[name]
	start, _ := spec.WindowAt(time.Now().UTC())
	return bucketKey{budget: name, hash: spec.CountHash(), bucket: "", window: start}
}

// spend sets the named budget's counted spend on bucket "" in the database, and refreshes every node.
func (e *leaseEnv) spend(t *testing.T, name string, spent float64) {
	t.Helper()
	ctx := context.Background()
	k := e.key(name)
	if _, err := e.st.Pool().Exec(ctx, `
		INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent) VALUES ('demo', $1, $2, $3, '', $4)
		ON CONFLICT (project, budget, def_hash, window_start, bucket) DO UPDATE SET spent = EXCLUDED.spent`, name, k.hash, k.window, spent); err != nil {
		t.Fatal(err)
	}
	for _, n := range e.nodes {
		if err := n.s.refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// unused answers the node's lease on the named budget's bucket "": its unused amount, and whether it exists.
func (n *leaseNode) unused(e *leaseEnv, name string) (float64, bool) {
	lt := n.s.adm.leases
	lt.mu.Lock()
	defer lt.mu.Unlock()
	l := lt.m[leaseKey{"demo", e.key(name)}]
	if l == nil {
		return 0, false
	}
	return l.unused, true
}

// wantRefused fails unless adm is refused by budget with a message holding msg.
func wantRefused(t *testing.T, adm core.Admission, budget, msg string) {
	t.Helper()
	if adm.Refused == nil || adm.Refused.Kind != core.ErrBudget || !strings.Contains(adm.Refused.Message, msg) {
		t.Fatalf("admission %+v (refused %+v), want refused with %q", adm, adm.Refused, msg)
	}
	if adm.Budget == nil || adm.Budget.Action != core.BudgetBlocked || adm.Budget.Budget != budget {
		t.Fatalf("mark %+v, want blocked by %s", adm.Budget, budget)
	}
	if adm.Settle != nil {
		t.Fatal("a refused attempt has a Settle")
	}
}

func TestHardLimitAcrossProcesses(t *testing.T) {
	// The grants of 8 attempts at once queue on one database row; this test is about exactness, so it
	// lets them wait. TestGrantTimeout holds the 200 ms.
	old := grantWait
	grantWait = 30 * time.Second
	t.Cleanup(func() { grantWait = old })
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`}, oneHold{}, "n1", "n2")

	admissions := make(chan core.Admission, 8)
	start := make(chan struct{})
	for i := range 8 {
		n := e.nodes[i%2]
		in := e.input(t, "c"+string(rune('1'+i)))
		go func() {
			<-start
			admissions <- n.s.Admitter().Admit(context.Background(), in)
		}()
	}
	for _, n := range e.nodes { // a fresh state read, however long the setup took
		if err := n.s.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	close(start)
	admitted := 0
	_, monthEnd := e.budget["metered-cap"].WindowAt(time.Now().UTC())
	for range 8 {
		adm := <-admissions
		if adm.Refused == nil {
			admitted++
			if adm.Settle == nil {
				t.Error("an admitted attempt has no Settle")
			}
			continue
		}
		wantRefused(t, adm, "metered-cap", "budget metered-cap is spent")
		if adm.Refused.Message != "budget metered-cap is spent" {
			t.Errorf("message %q", adm.Refused.Message)
		}
		if reach := time.Now().Add(adm.Refused.RetryAfter); reach.Before(monthEnd.Add(-time.Minute)) || reach.After(monthEnd.Add(time.Minute)) {
			t.Errorf("retry after %v reaches %v, want the end of the month %v", adm.Refused.RetryAfter, reach, monthEnd)
		}
		if m := adm.Budget; m.ResetsAt == nil || !m.ResetsAt.Equal(monthEnd) || m.Used != 1 || m.Remaining != 0 {
			t.Errorf("mark %+v, want used 1, remaining 0, resets at %v", m, monthEnd)
		}
	}
	if admitted != 3 {
		t.Fatalf("%d of 8 attempts admitted against a hard limit of 3, want exactly 3", admitted)
	}
	blocked := 0
	for _, n := range e.nodes {
		for _, a := range n.alerts.Take() {
			if a.Kind == core.BudgetAlertBlocked && a.Budget == "metered-cap" {
				blocked++
			}
		}
	}
	if blocked == 0 || blocked > 2 {
		t.Errorf("%d blocked alerts, want one per node that refused", blocked)
	}
}

func TestAllOrNothing(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{
		"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`,
		"vendor-cap":  `{"match":{"vendor":["fake-a"]},"limit":1,"hard":true}`,
	}, oneHold{}, "n1")
	n := e.nodes[0]
	if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1")); adm.Refused != nil {
		t.Fatalf("the first attempt was refused: %+v", adm.Refused)
	}
	before, ok := n.unused(e, "metered-cap")
	if !ok || before != 2 {
		t.Fatalf("metered-cap's lease after one try: %v %v, want 2 unused", before, ok)
	}
	adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c2"))
	wantRefused(t, adm, "vendor-cap", "budget vendor-cap is spent")
	if after, _ := n.unused(e, "metered-cap"); after != before {
		t.Fatalf("metered-cap's lease went from %v to %v unused on a refused attempt, want it given back", before, after)
	}
	if got := n.spy.leases("metered-cap"); got != 1 {
		t.Errorf("metered-cap was granted %d times, want once: the refused attempt granted only the short lease", got)
	}
}

func TestSliceShrinks(t *testing.T) {
	for _, c := range []struct {
		remaining, hold, limit float64
		live                   int
		want                   float64
	}{
		{100, 1, 100, 2, 5},  // the 5% cap
		{4, 1, 100, 2, 2},    // the low bound, two holds
		{40, 1, 1000, 1, 10}, // a quarter of what is left
		{-5, 0, 100, 1, 0},   // nothing left
	} {
		if got := slice(c.remaining, c.hold, c.limit, c.live); got != c.want {
			t.Errorf("slice(%v, %v, %v, %v) = %v, want %v", c.remaining, c.hold, c.limit, c.live, got, c.want)
		}
	}
}

func TestGrantTimeout(t *testing.T) {
	for _, c := range []struct {
		fail  string
		admit bool
	}{{"", false}, {`,"fail":"closed"`, false}, {`,"fail":"open"`, true}} {
		e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true` + c.fail + `}`}, oneHold{}, "n1")
		n := e.nodes[0]
		n.spy.sleep = 300 * time.Millisecond
		began := time.Now()
		adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1"))
		if took := time.Since(began); took > 250*time.Millisecond {
			t.Errorf("fail %q: Admit took %v on a slow grant, want at most 250 ms", c.fail, took)
		}
		if c.admit {
			if adm.Refused != nil || adm.Settle == nil {
				t.Errorf("fail open: %+v, want admitted", adm)
			}
			continue
		}
		wantRefused(t, adm, "metered-cap", "budget state is unavailable")
		if adm.Refused.Message != "budget state is unavailable" || adm.Refused.RetryAfter != 5*time.Second {
			t.Errorf("fail %q: refused %+v, want budget state is unavailable, retry after 5 s", c.fail, adm.Refused)
		}
	}
}

func TestWaitOncePerCall(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`}, oneHold{}, "n1")
	e.spend(t, "metered-cap", 3)
	n := e.nodes[0]
	wantRefused(t, n.s.Admitter().Admit(context.Background(), e.input(t, "c1")), "metered-cap", "budget metered-cap is spent")
	if got := n.spy.leases("metered-cap"); got != 1 {
		t.Fatalf("%d grants for the first attempt, want 1", got)
	}
	wantRefused(t, n.s.Admitter().Admit(context.Background(), e.input(t, "c1")), "metered-cap", "budget metered-cap is spent")
	if got := n.spy.leases("metered-cap"); got != 1 {
		t.Fatalf("%d grants after a second attempt of the same call, want still 1", got)
	}
	// Another call may wait once of its own.
	wantRefused(t, n.s.Admitter().Admit(context.Background(), e.input(t, "c2")), "metered-cap", "budget metered-cap is spent")
	if got := n.spy.leases("metered-cap"); got != 2 {
		t.Fatalf("%d grants after another call, want 2", got)
	}
}

func TestSoftBudgetNoLease(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-soft": `{"match":{"operation":["support.metered"]},"limit":3}`}, oneHold{}, "n1")
	e.spend(t, "metered-soft", 5)
	n := e.nodes[0]
	for _, id := range []string{"c1", "c2"} {
		if adm := n.s.Admitter().Admit(context.Background(), e.input(t, id)); adm.Refused != nil || adm.Settle == nil {
			t.Fatalf("a soft budget's attempt: %+v, want admitted", adm)
		}
	}
	if got := n.spy.leases("metered-soft"); got != 0 {
		t.Fatalf("a soft budget made %d Lease calls, want none", got)
	}
}

func TestSwitchedCallNotHeld(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{
		"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`,
		"vendor-cap":  `{"match":{"vendor":["fake-a"]},"limit":3,"hard":true}`,
	}, oneHold{}, "n1")
	e.spend(t, "metered-cap", 3)
	e.spend(t, "vendor-cap", 3)
	n := e.nodes[0]

	in := e.input(t, "c1")
	in.Resolved.BudgetSwitch = &core.BudgetSwitch{From: "small-0", To: "small-1", Budgets: []string{"metered-cap", "vendor-cap"}}
	adm := n.s.Admitter().Admit(context.Background(), in)
	if adm.Refused != nil || adm.Settle == nil {
		t.Fatalf("a call switched for both spent budgets: %+v, want admitted", adm)
	}
	if a, b := n.spy.leases("metered-cap"), n.spy.leases("vendor-cap"); a != 0 || b != 0 {
		t.Fatalf("Lease calls %d and %d for budgets the call was switched for, want none", a, b)
	}
	for _, name := range []string{"metered-cap", "vendor-cap"} {
		if _, inFlight := n.s.exp.amount("demo", e.key(name), time.Now().UTC()); inFlight != 1 {
			t.Errorf("%s has %v in flight, want the switched call's 1", name, inFlight)
		}
	}

	in = e.input(t, "c2")
	in.Resolved.BudgetSwitch = &core.BudgetSwitch{From: "small-0", To: "small-1", Budgets: []string{"metered-cap"}}
	wantRefused(t, n.s.Admitter().Admit(context.Background(), in), "vendor-cap", "budget vendor-cap is spent")
	if a := n.spy.leases("metered-cap"); a != 0 {
		t.Fatalf("%d Lease calls for the budget the call was switched for, want none", a)
	}
}

func TestPanicFailsClosed(t *testing.T) {
	for _, c := range []struct {
		fail  string
		admit bool
	}{{"", false}, {`,"fail":"open"`, true}} {
		budgets := map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true` + c.fail + `}`}

		// A store whose Lease panics.
		e := newLeaseEnv(t, budgets, oneHold{}, "n1")
		n := e.nodes[0]
		n.spy.panics = true
		adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1"))
		if c.admit {
			if adm.Refused != nil || adm.Settle == nil {
				t.Errorf("fail open, Lease panics: %+v, want admitted", adm)
			}
		} else {
			wantRefused(t, adm, "metered-cap", "budget state is unavailable")
		}

		// A panic in Admit itself.
		e = newLeaseEnv(t, budgets, panicHold{}, "n1")
		adm = e.nodes[0].s.Admitter().Admit(context.Background(), e.input(t, "c1"))
		if c.admit {
			if adm.Refused != nil || adm.Budget != nil {
				t.Errorf("fail open, Admit panics: %+v, want the zero Admission", adm)
			}
		} else {
			wantRefused(t, adm, "metered-cap", "budget state is unavailable")
			if adm.Refused.RetryAfter != 5*time.Second {
				t.Errorf("retry after %v, want 5 s", adm.Refused.RetryAfter)
			}
		}
	}
}

func TestRenewalJob(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":100,"hard":true}`}, oneHold{}, "n1")
	n := e.nodes[0]
	if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1")); adm.Refused != nil {
		t.Fatalf("refused: %+v", adm.Refused)
	}
	var job func(context.Context) error
	for _, j := range n.s.Jobs() {
		if j.Name == "budget.leases" {
			if j.Every != 10*time.Second || !j.PerProcess {
				t.Errorf("budget.leases every %v, per process %v; want 10 s in every process", j.Every, j.PerProcess)
			}
			job = func(ctx context.Context) error { return j.Run(ctx, nil) }
		}
	}
	if job == nil {
		t.Fatal("no budget.leases job")
	}
	row := func() (unused float64, expires time.Time) {
		t.Helper()
		k := e.key("metered-cap")
		if err := e.st.Pool().QueryRow(context.Background(), `SELECT unused::float8, expires_at FROM budget_leases
			WHERE project = 'demo' AND budget = 'metered-cap' AND def_hash = $1 AND window_start = $2 AND bucket = '' AND node = 'n1'`,
			k.hash, k.window).Scan(&unused, &expires); err != nil {
			t.Fatal(err)
		}
		return unused, expires
	}
	_, before := row()
	time.Sleep(10 * time.Millisecond)
	if err := job(context.Background()); err != nil {
		t.Fatal(err)
	}
	unused, after := row()
	if !after.After(before) || unused <= 0 {
		t.Fatalf("after a renewal: unused %v, expires %v (was %v); want a later expiry and something unused", unused, after, before)
	}

	e.spend(t, "metered-cap", 100)
	if err := job(context.Background()); err != nil {
		t.Fatal(err)
	}
	if unused, _ := row(); unused != 0 {
		t.Fatalf("a renewal of a spent bucket left %v unused in the database, want 0", unused)
	}
	if local, _ := n.unused(e, "metered-cap"); local != 0 {
		t.Fatalf("a renewal of a spent bucket left %v unused in the lease, want 0", local)
	}
	wantRefused(t, n.s.Admitter().Admit(context.Background(), e.input(t, "c2")), "metered-cap", "budget metered-cap is spent")
}

func TestGrantKeepsDrawsDuringIt(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":100,"hard":true}`}, oneHold{}, "n1")
	n := e.nodes[0]
	if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1")); adm.Refused != nil {
		t.Fatalf("refused: %+v", adm.Refused)
	}
	if got, _ := n.unused(e, "metered-cap"); got != 5 {
		t.Fatalf("unused %v after one try, want 5: a hold of 1 plus a slice of 5, less the try", got)
	}

	// A renewal reads this process's pending tries (1), then waits in the store while a second try draws.
	n.spy.mu.Lock()
	n.spy.entered, n.spy.block = make(chan struct{}), make(chan struct{})
	n.spy.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- n.s.adm.round(context.Background()) }()
	<-n.spy.entered
	n.spy.mu.Lock()
	block := n.spy.block
	n.spy.entered, n.spy.block = nil, nil
	n.spy.mu.Unlock()
	if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c2")); adm.Refused != nil {
		t.Fatalf("the second try was refused: %+v", adm.Refused)
	}
	close(block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// The renewal granted 5 and stored amount 6 (5 unused, 1 pending); the second try came out of the 5.
	var amount float64
	k := e.key("metered-cap")
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT amount::float8 FROM budget_leases
		WHERE budget = 'metered-cap' AND def_hash = $1 AND window_start = $2 AND node = 'n1'`, k.hash, k.window).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	unused, _ := n.unused(e, "metered-cap")
	if _, pending := n.s.exp.amount("demo", k, time.Now().UTC()); amount != 6 || unused != 4 || unused+pending != amount {
		t.Fatalf("stored amount %v, unused %v, pending %v: want 6, 4 and 2, so the row covers what this process holds", amount, unused, pending)
	}
}

func TestBucketCapAdmit(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{
		"tenant-cap":  `{"split_by":["tenant"],"limit":10,"hard":true}`,
		"tenant-soft": `{"split_by":["tenant"],"limit":10}`,
	}, oneHold{}, "n1")
	n := e.nodes[0]
	in := e.input(t, "c1")
	in.Tenant = "t-1"
	if adm := n.s.Admitter().Admit(context.Background(), in); adm.Refused != nil {
		t.Fatalf("refused below the cap: %+v", adm.Refused)
	}
	n.alerts.Take()

	// Both budgets reach the cap: an existing bucket goes on, a new one is refused by the hard budget,
	// and the soft one alerts once.
	lt := n.s.adm.leases
	start, _ := e.budget["tenant-cap"].WindowAt(time.Now().UTC())
	lt.mu.Lock()
	for _, name := range []string{"tenant-cap", "tenant-soft"} {
		lt.buckets[budgetWindow{"demo", name, e.budget[name].CountHash(), start}] = core.MaxBudgetBuckets
	}
	lt.mu.Unlock()
	in.CallID = "c2"
	if adm := n.s.Admitter().Admit(context.Background(), in); adm.Refused != nil {
		t.Fatalf("an existing bucket at the cap was refused: %+v", adm.Refused)
	}
	for _, id := range []string{"c3", "c4"} {
		in.CallID, in.Tenant = id, "t-new"
		wantRefused(t, n.s.Admitter().Admit(context.Background(), in), "tenant-cap", "budget tenant-cap has too many buckets in this window")
	}
	kinds := map[string]int{}
	for _, a := range n.alerts.Take() {
		kinds[a.Budget+" "+string(a.Kind)]++
	}
	if kinds["tenant-cap unbucketed"] != 1 || kinds["tenant-soft unbucketed"] != 1 || len(kinds) != 2 {
		t.Fatalf("alerts %v, want one unbucketed alert per budget", kinds)
	}

	// The soft budget alone lets a new bucket through.
	soft := newLeaseEnv(t, map[string]string{"tenant-soft": `{"split_by":["tenant"],"limit":10}`}, oneHold{}, "n1")
	sn := soft.nodes[0]
	sn.s.adm.leases.buckets[budgetWindow{"demo", "tenant-soft", soft.budget["tenant-soft"].CountHash(), start}] = core.MaxBudgetBuckets
	sin := soft.input(t, "c1")
	sin.Tenant = "t-new"
	if adm := sn.s.Admitter().Admit(context.Background(), sin); adm.Refused != nil || adm.Settle == nil {
		t.Fatalf("a soft budget at its cap: %+v, want admitted", adm)
	}
}
