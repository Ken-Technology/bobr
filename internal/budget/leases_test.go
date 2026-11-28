// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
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

// fixedHold is an estimator that holds its value for every metric.
type fixedHold float64

func (h fixedHold) Hold(in core.AdmitInput, metric core.BudgetMetric) float64 { return float64(h) }

func (fixedHold) Observe(c core.TryCost) {}

func (fixedHold) Seed(costs []core.TryCost) {}

// panicHold is an estimator whose Hold panics.
type panicHold struct{ oneHold }

func (panicHold) Hold(in core.AdmitInput, metric core.BudgetMetric) float64 { panic("hold boom") }

// leaseSpy is a store that counts Lease calls by budget, and can make each one sleep first, panic,
// answer err, or wait for block after it says so on entered.
type leaseSpy struct {
	core.Store
	mu      sync.Mutex
	calls   map[string]int
	sleep   time.Duration
	panics  bool
	err     error
	entered chan struct{}
	block   chan struct{}
}

func (l *leaseSpy) Lease(ctx context.Context, req core.LeaseRequest) (core.LeaseGrant, error) {
	l.mu.Lock()
	l.calls[req.Budget]++
	sleep, panics, err, entered, block := l.sleep, l.panics, l.err, l.entered, l.block
	l.mu.Unlock()
	if panics {
		panic("lease boom")
	}
	if err != nil {
		return core.LeaseGrant{}, err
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
		// A real renewal on a loaded runner can take more than the 200 ms a renewal waits in production.
		n.s.adm.renew = 5 * time.Second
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

// onFakeB moves an attempt to vendor fake-b.
func onFakeB(in core.AdmitInput) core.AdmitInput {
	in.Target.Vendor = "fake-b"
	in.Target.Route = core.RouteVendor{Vendor: "fake-b", VendorModel: "small-1"}
	return in
}

// key is the bucket "" of the named budget in its current window.
func (e *leaseEnv) key(name string) bucketKey {
	return e.keyOf(name, "")
}

// keyOf is the named bucket of the named budget in its current window.
func (e *leaseEnv) keyOf(name, bucket string) bucketKey {
	spec := e.budget[name]
	start, _ := spec.WindowAt(time.Now().UTC())
	return bucketKey{budget: name, hash: spec.CountHash(), bucket: bucket, window: start}
}

// stored reads the node's lease row on the named budget's bucket "": amount, and whether it is live.
func (e *leaseEnv) stored(t *testing.T, name, node string) (amount float64, live bool) {
	t.Helper()
	k := e.key(name)
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT amount::float8, expires_at > now() FROM budget_leases
		WHERE project = 'demo' AND budget = $1 AND def_hash = $2 AND window_start = $3 AND bucket = '' AND node = $4`,
		name, k.hash, k.window, node).Scan(&amount, &live); err != nil {
		t.Fatal(err)
	}
	return amount, live
}

// holdRenewal starts a budget.leases round on the node and answers once its renewal waits in the
// store. release lets the renewal through; done answers the round's error. Lease calls after the
// renewal's do not wait.
func (n *leaseNode) holdRenewal(t *testing.T) (release func(), done chan error) {
	t.Helper()
	n.spy.mu.Lock()
	n.spy.entered, n.spy.block = make(chan struct{}), make(chan struct{})
	n.spy.mu.Unlock()
	done = make(chan error, 1)
	go func() { done <- n.s.adm.round(context.Background()) }()
	<-n.spy.entered
	n.spy.mu.Lock()
	block := n.spy.block
	n.spy.entered, n.spy.block = nil, nil
	n.spy.mu.Unlock()
	return func() { close(block) }, done
}

// waitJoiners waits until want attempts wait on the grant running on the node's lease of the named
// budget's bucket "".
func (n *leaseNode) waitJoiners(t *testing.T, e *leaseEnv, name string, want int) {
	t.Helper()
	lt := n.s.adm.leases
	deadline := time.Now().Add(5 * time.Second)
	for {
		lt.mu.Lock()
		got := 0
		if l := lt.m[leaseKey{"demo", e.key(name)}]; l != nil {
			got = l.joiners
		}
		lt.mu.Unlock()
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d attempts wait on the running grant of %s, want %d", got, name, want)
		}
		time.Sleep(time.Millisecond)
	}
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
		// A store slower than the attempt's wait. The wait is short here so the test runs fast; it acts the
		// same at grantWait.
		n.s.adm.wait = 200 * time.Millisecond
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

// TestGrantWaitsOutRecount: a recount holds the project's budgets lock alone while it reads the window's
// ledger, and a grant waits for the lock. A new budget's first recount often runs just as its first calls
// come, and on a busy database, or over a long window, it holds the lock longer than a moment while the
// store works: an attempt with the production wait waits it out and is admitted.
func TestGrantWaitsOutRecount(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`}, oneHold{}, "n1")
	n := e.nodes[0]
	n.s.adm.wait = grantWait
	ctx := context.Background()
	// The lock store.Recount takes, held for a second, as by a recount that runs that long.
	tx, err := e.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.budgets'), hashtext('demo'))`); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	const recount = time.Second
	began := time.Now()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		time.Sleep(recount)
		_ = tx.Rollback(ctx)
	}()
	defer func() { <-ended }()
	adm := n.s.Admitter().Admit(ctx, e.input(t, "c1"))
	took := time.Since(began)
	if adm.Refused != nil || adm.Settle == nil {
		t.Fatalf("refused after %v while a recount held the budgets lock for %v: %+v; want admitted once it ended",
			took.Round(time.Millisecond), recount, adm.Refused)
	}
	if took < recount {
		t.Fatalf("admitted after %v, before the recount released the budgets lock at %v", took, recount)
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
	// c1 used its wait on its first attempt; its fallback may not wait, and finds the bucket spent.
	wantRefused(t, n.s.Admitter().Admit(context.Background(), onFakeB(e.input(t, "c1"))), "metered-cap", "budget metered-cap is spent")
	wantRefused(t, n.s.Admitter().Admit(context.Background(), e.input(t, "c2")), "metered-cap", "budget metered-cap is spent")
}

func TestBurstOnOneNode(t *testing.T) {
	// Fail open too: a try that loses its draw to the burst is granted again, never let through unheld.
	for _, fail := range []string{"", `,"fail":"open"`} {
		e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":100,"hard":true` + fail + `}`}, oneHold{}, "n1")
		n := e.nodes[0]
		const calls = 20
		refused := make(chan *core.VendorError, calls)
		start := make(chan struct{})
		for i := range calls {
			in := e.input(t, fmt.Sprintf("c%d", i))
			go func() {
				<-start
				refused <- n.s.Admitter().Admit(context.Background(), in).Refused
			}()
		}
		close(start)
		for range calls {
			if r := <-refused; r != nil {
				t.Errorf("fail %q: a try of a burst of %d against a limit of 100 was refused: %+v", fail, calls, r)
			}
		}
		amount, live := e.stored(t, "metered-cap", "n1")
		unused, _ := n.unused(e, "metered-cap")
		_, pending := n.s.exp.amount("demo", e.key("metered-cap"), time.Now().UTC())
		if !live || pending != calls || amount != unused+pending {
			t.Fatalf("fail %q: n1's row holds %v (live %v), n1 holds %v unused and %v pending, want %d pending and a row that covers them",
				fail, amount, live, unused, pending, calls)
		}
	}
}

func TestRetryOnDrainedLease(t *testing.T) {
	for _, c := range []struct {
		fail  string
		admit bool
	}{{"", false}, {`,"fail":"open"`, true}} {
		e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":100,"hard":true` + c.fail + `}`}, oneHold{}, "n1")
		n := e.nodes[0]
		// c1 uses its wait on a grant of 6, and other calls draw the 5 left.
		for _, id := range []string{"c1", "c2", "c3", "c4", "c5", "c6"} {
			if adm := n.s.Admitter().Admit(context.Background(), e.input(t, id)); adm.Refused != nil {
				t.Fatalf("%s refused: %+v", id, adm.Refused)
			}
		}
		if unused, _ := n.unused(e, "metered-cap"); unused != 0 || n.spy.leases("metered-cap") != 1 {
			t.Fatalf("unused %v after %d grants, want one grant of 6, drawn to 0", unused, n.spy.leases("metered-cap"))
		}

		// c1's fallback may not wait. Its lease is live but drained by other calls, with 94 of 100 left:
		// the state is unreadable until a grant, never spent.
		adm := n.s.Admitter().Admit(context.Background(), onFakeB(e.input(t, "c1")))
		if c.admit {
			if adm.Refused != nil || adm.Settle == nil {
				t.Fatalf("fail open: a retry on a drained lease: %+v (refused %+v), want admitted", adm, adm.Refused)
			}
		} else {
			wantRefused(t, adm, "metered-cap", "budget state is unavailable")
			if adm.Refused.RetryAfter != 5*time.Second {
				t.Fatalf("a retry on a drained lease: retry after %v, want 5 s", adm.Refused.RetryAfter)
			}
		}

		// The lease is granted in the background, so the next call draws without waiting.
		deadline := time.Now().Add(5 * time.Second)
		for {
			lt := n.s.adm.leases
			lt.mu.Lock()
			warm := lt.m[leaseKey{"demo", e.key("metered-cap")}].covers(1, time.Now().UTC())
			lt.mu.Unlock()
			if warm {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the drained lease was not granted in the background")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c7")); adm.Refused != nil {
			t.Fatalf("the next call after the background grant: refused %+v", adm.Refused)
		}
		if got := n.spy.leases("metered-cap"); got != 2 {
			t.Fatalf("%d grants, want 2: c1's and the background one", got)
		}
	}
}

func TestGrantBlocksDraws(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":10,"hard":true}`}, oneHold{}, "n1")
	n := e.nodes[0]
	if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1")); adm.Refused != nil {
		t.Fatalf("refused: %+v", adm.Refused)
	}
	if got, _ := n.unused(e, "metered-cap"); got != 2 {
		t.Fatalf("unused %v after one try, want 2: a hold of 1 plus a slice of 2, less the try", got)
	}
	// Another node holds the rest of the limit.
	k := e.key("metered-cap")
	if _, err := e.st.Pool().Exec(context.Background(), `
		INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, amount, unused, in_flight, expires_at)
		VALUES ('demo', 'metered-cap', $1, $2, '', 'n9', 7, 7, 0, now() + interval '1 hour')`, k.hash, k.window); err != nil {
		t.Fatal(err)
	}

	// A renewal shrinks n1's lease to one slice (0.5) while two tries arrive: they may not draw the 2
	// left from the old grant, which the new row no longer covers.
	release, done := n.holdRenewal(t)
	admitted := make(chan bool, 2)
	for _, id := range []string{"c2", "c3"} {
		in := e.input(t, id)
		go func() { admitted <- n.s.Admitter().Admit(context.Background(), in).Refused == nil }()
	}
	n.waitJoiners(t, e, "metered-cap", 2) // the tries reach the lease while the renewal waits
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-admitted
	<-admitted

	amount, live := e.stored(t, "metered-cap", "n1")
	unused, _ := n.unused(e, "metered-cap")
	_, pending := n.s.exp.amount("demo", k, time.Now().UTC())
	if !live || amount != unused+pending {
		t.Fatalf("n1's row holds %v (live %v), n1 holds %v unused and %v pending: the row must cover what n1 holds", amount, live, unused, pending)
	}
	if amount+7 > 10 {
		t.Fatalf("n1's row %v and the other node's 7 reserve more than the limit of 10", amount)
	}
}

func TestJoinedRenewalGrantsHold(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":100,"hard":true}`}, oneHold{}, "n1")
	e.spend(t, "metered-cap", 98)
	n := e.nodes[0]
	if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1")); adm.Refused != nil {
		t.Fatalf("refused: %+v", adm.Refused)
	}
	// The renewal asks for no hold, so it grants 0.5 of the 1 left; a try of 1 that waits on it grants
	// again for its own hold and gets the 1.
	release, done := n.holdRenewal(t)
	admitted := make(chan core.Admission, 1)
	go func() { admitted <- n.s.Admitter().Admit(context.Background(), e.input(t, "c2")) }()
	n.waitJoiners(t, e, "metered-cap", 1) // the try joins the renewal
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if adm := <-admitted; adm.Refused != nil {
		t.Fatalf("a try that joined a renewal was refused with room left: %+v", adm.Refused)
	}
	if got := n.spy.leases("metered-cap"); got != 3 {
		t.Fatalf("%d grants, want 3: the first try's, the renewal and the joined try's own", got)
	}
}

func TestFallbackAfterWait(t *testing.T) {
	for _, c := range []struct {
		fail  string
		admit bool
	}{{"", false}, {`,"fail":"open"`, true}} {
		e := newLeaseEnv(t, map[string]string{"per-vendor": `{"match":{"operation":["support.metered"]},"split_by":["vendor"],"limit":3,"hard":true` + c.fail + `}`}, oneHold{}, "n1", "n2")
		a, b := e.nodes[0], e.nodes[1]
		// n2 leases all of vendor=fake-a.
		if adm := b.s.Admitter().Admit(context.Background(), e.input(t, "b1")); adm.Refused != nil {
			t.Fatalf("n2 refused: %+v", adm.Refused)
		}

		// n1's call: fake-a uses the call's one wait and is spent; fake-b, where nothing is spent, is a
		// lease the attempt may not wait on, so its state is unreadable, never spent.
		wantRefused(t, a.s.Admitter().Admit(context.Background(), e.input(t, "c1")), "per-vendor", "budget per-vendor is spent for bucket vendor=fake-a")
		adm := a.s.Admitter().Admit(context.Background(), onFakeB(e.input(t, "c1")))
		if c.admit {
			if adm.Refused != nil || adm.Settle == nil {
				t.Fatalf("fail open: fake-b after fake-a: %+v (refused %+v), want admitted", adm, adm.Refused)
			}
		} else {
			wantRefused(t, adm, "per-vendor", "budget state is unavailable")
			if adm.Refused.RetryAfter != 5*time.Second {
				t.Fatalf("fake-b refused with retry after %v, want 5 s", adm.Refused.RetryAfter)
			}
		}

		// The fake-b lease is granted in the background, so the next call's fallback finds it.
		kb := e.keyOf("per-vendor", "vendor=fake-b")
		deadline := time.Now().Add(5 * time.Second)
		for {
			a.s.adm.leases.mu.Lock()
			l := a.s.adm.leases.m[leaseKey{"demo", kb}]
			warm := l != nil && l.granting == nil && l.covers(1, time.Now().UTC())
			a.s.adm.leases.mu.Unlock()
			if warm {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the fake-b lease was not granted in the background")
			}
			time.Sleep(10 * time.Millisecond)
		}
		wantRefused(t, a.s.Admitter().Admit(context.Background(), e.input(t, "c2")), "per-vendor", "budget per-vendor is spent for bucket vendor=fake-a")
		if adm := a.s.Admitter().Admit(context.Background(), onFakeB(e.input(t, "c2"))); adm.Refused != nil || adm.Settle == nil {
			t.Fatalf("the next call's fallback to fake-b: %+v (refused %+v), want admitted", adm, adm.Refused)
		}
	}
}

func TestUnreadableAfterWait(t *testing.T) {
	for _, c := range []struct {
		fail  string
		admit bool
	}{{"", false}, {`,"fail":"open"`, true}} {
		for _, store := range []string{"slow", "failing"} {
			e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true` + c.fail + `}`}, oneHold{}, "n1")
			n := e.nodes[0]
			if store == "slow" {
				// Slower than the attempt's wait, kept short so the test runs fast.
				n.s.adm.wait = 200 * time.Millisecond
				n.spy.sleep = 500 * time.Millisecond
			} else {
				// An outage the store reports is unreadable state at once, with no wait for grantWait.
				n.s.adm.wait = grantWait
				n.spy.err = errors.New("connection refused")
			}
			// The second attempt of the call may not wait; its lease was never granted, so the state is
			// unreadable, as it was for the first.
			for attempt := 1; attempt <= 2; attempt++ {
				began := time.Now()
				adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1"))
				if took := time.Since(began); store == "failing" && took > time.Second {
					t.Fatalf("fail %q, failing store, attempt %d: Admit took %v, want an answer at once", c.fail, attempt, took)
				}
				if c.admit {
					if adm.Refused != nil || adm.Settle == nil {
						t.Fatalf("fail open, %s store, attempt %d: %+v (refused %+v), want admitted", store, attempt, adm, adm.Refused)
					}
					continue
				}
				wantRefused(t, adm, "metered-cap", "budget state is unavailable")
				if adm.Refused.Message != "budget state is unavailable" || adm.Refused.RetryAfter != 5*time.Second {
					t.Fatalf("fail closed, %s store, attempt %d: refused %+v, want budget state is unavailable, retry after 5 s", store, attempt, adm.Refused)
				}
			}
		}
	}
}

func TestRenewWhileInFlight(t *testing.T) {
	for _, settled := range []bool{false, true} {
		e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`}, oneHold{}, "n1", "n2")
		n1, n2 := e.nodes[0], e.nodes[1]
		adm := n1.s.Admitter().Admit(context.Background(), e.input(t, "c1"))
		if adm.Refused != nil {
			t.Fatalf("refused: %+v", adm.Refused)
		}
		idle := 35 * time.Second
		if settled {
			// Settled, its row not counted yet: the hold stays in the money in flight.
			adm.Settle(1)
			idle = 65 * time.Second
		}
		// n1 drew last long ago, and its row has expired.
		lt := n1.s.adm.leases
		lt.mu.Lock()
		lt.m[leaseKey{"demo", e.key("metered-cap")}].used = time.Now().UTC().Add(-idle)
		lt.mu.Unlock()
		if _, err := e.st.Pool().Exec(context.Background(), `UPDATE budget_leases SET expires_at = now() - interval '1 second' WHERE node = 'n1'`); err != nil {
			t.Fatal(err)
		}
		if err := n1.s.adm.round(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, live := e.stored(t, "metered-cap", "n1"); !live {
			t.Fatalf("settled %v: n1's lease was not renewed while its try is not counted", settled)
		}
		admitted := 1
		for _, id := range []string{"c2", "c3", "c4"} {
			if n2.s.Admitter().Admit(context.Background(), e.input(t, id)).Refused == nil {
				admitted++
			}
		}
		if admitted > 3 {
			t.Fatalf("settled %v: %d tries held against a hard limit of 3", settled, admitted)
		}
	}
}

func TestRetryOnFullLease(t *testing.T) {
	// Fail open too: a spent bucket is not unreadable state, so it never lets a try through unheld.
	for _, fail := range []string{"", `,"fail":"open"`} {
		e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true` + fail + `}`}, oneHold{}, "n1")
		n := e.nodes[0]
		// One grant of 3 takes all the room of the limit of 3, and three calls draw it.
		for _, id := range []string{"c1", "c2", "c3"} {
			if adm := n.s.Admitter().Admit(context.Background(), e.input(t, id)); adm.Refused != nil {
				t.Fatalf("fail %q: %s refused: %+v", fail, id, adm.Refused)
			}
		}
		// c1's fallback may not wait, and the grant left the bucket nothing: spent, with no grant on the
		// call path.
		wantRefused(t, n.s.Admitter().Admit(context.Background(), onFakeB(e.input(t, "c1"))), "metered-cap", "budget metered-cap is spent")
		if got := n.spy.leases("metered-cap"); got != 1 {
			t.Fatalf("fail %q: %d grants, want 1", fail, got)
		}
	}
}

func TestNonFiniteHold(t *testing.T) {
	for _, hold := range []float64{math.NaN(), math.Inf(1), -1} {
		e := newLeaseEnv(t, map[string]string{
			"metered-cap":  `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`,
			"metered-soft": `{"match":{"operation":["support.metered"]},"limit":3}`,
		}, fixedHold(hold), "n1")
		n := e.nodes[0]
		if adm := n.s.Admitter().Admit(context.Background(), e.input(t, "c1")); adm.Refused != nil {
			t.Fatalf("hold %v: refused %+v", hold, adm.Refused)
		}
		for _, name := range []string{"metered-cap", "metered-soft"} {
			if _, inFlight := n.s.exp.amount("demo", e.key(name), time.Now().UTC()); inFlight != 0 {
				t.Errorf("hold %v: %s has %v in flight, want 0", hold, name, inFlight)
			}
		}
	}
}

func TestBucketCapLease(t *testing.T) {
	e := newLeaseEnv(t, map[string]string{"metered-cap": `{"match":{"operation":["support.metered"]},"limit":3,"hard":true}`}, oneHold{}, "n1")
	n := e.nodes[0]
	n.spy.err = core.Errorf(core.ErrConflict, "budget metered-cap has 2 buckets in this window")
	for attempt := 1; attempt <= 2; attempt++ {
		wantRefused(t, n.s.Admitter().Admit(context.Background(), e.input(t, "c1")), "metered-cap", "budget metered-cap has too many buckets in this window")
	}
	if got := n.spy.leases("metered-cap"); got != 1 {
		t.Fatalf("%d grants, want 1: the second attempt of the call does not wait", got)
	}
	kinds := map[core.BudgetAlertKind]int{}
	for _, a := range n.alerts.Take() {
		kinds[a.Kind]++
	}
	if kinds[core.BudgetAlertUnbucketed] != 1 || len(kinds) != 1 {
		t.Fatalf("alerts %v, want one unbucketed alert", kinds)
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

// A tenant over 128 characters, or one with a comma, names no bucket. A hard budget refuses its attempts,
// as past its bucket cap, with no time to retry and one unbucketed alert; a soft budget lets them go with
// no money in flight and alerts once.
func TestUnbucketedAdmit(t *testing.T) {
	tenants := []string{strings.Repeat("a", 129), "a,b"}
	e := newLeaseEnv(t, map[string]string{
		"tenant-cap":  `{"split_by":["tenant"],"limit":1,"hard":true}`,
		"tenant-soft": `{"split_by":["tenant"],"limit":1}`,
	}, oneHold{}, "n1")
	n := e.nodes[0]
	for i, tenant := range tenants {
		in := e.input(t, fmt.Sprintf("c%d", i))
		in.Tenant = tenant
		adm := n.s.Admitter().Admit(context.Background(), in)
		wantRefused(t, adm, "tenant-cap", "budget tenant-cap cannot name a bucket for this call")
		if adm.Refused.RetryAfter != 0 || adm.Budget.Bucket != "" || adm.Budget.Used != 0 || adm.Budget.Remaining != 0 {
			t.Errorf("tenant %.10q: refusal %+v mark %+v, want no retry, no bucket and no numbers", tenant, adm.Refused, adm.Budget)
		}
	}
	if got := n.spy.leases("tenant-cap"); got != 0 {
		t.Errorf("%d grants, want none", got)
	}
	kinds := map[string]int{}
	for _, a := range n.alerts.Take() {
		kinds[a.Budget+" "+string(a.Kind)]++
	}
	if kinds["tenant-cap unbucketed"] != 1 || kinds["tenant-soft unbucketed"] != 1 || len(kinds) != 2 {
		t.Fatalf("alerts %v, want one unbucketed alert per budget", kinds)
	}

	soft := newLeaseEnv(t, map[string]string{"tenant-soft": `{"split_by":["tenant"],"limit":1}`}, oneHold{}, "n1")
	sn := soft.nodes[0]
	for i, tenant := range tenants {
		in := soft.input(t, fmt.Sprintf("c%d", i))
		in.Tenant = tenant
		if adm := sn.s.Admitter().Admit(context.Background(), in); adm.Refused != nil || adm.Settle != nil || adm.Budget != nil {
			t.Fatalf("tenant %.10q on a soft budget: %+v, want admitted with no money in flight", tenant, adm)
		}
	}
	if alerts := sn.alerts.Take(); len(alerts) != 1 || alerts[0].Kind != core.BudgetAlertUnbucketed || alerts[0].Budget != "tenant-soft" {
		t.Fatalf("alerts %+v, want one unbucketed alert", alerts)
	}
}
