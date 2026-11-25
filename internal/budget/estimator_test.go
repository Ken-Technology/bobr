// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// near reports whether a and b are equal up to rounding.
func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// holdInput is an attempt of project p on operation op, model m and vendor, with the model priced 2 USD
// per million input tokens and 8 per million output tokens, 100 input tokens and 1,000 max tokens.
func holdInput(op, vendor string) core.AdmitInput {
	return core.AdmitInput{Project: "p", InputTokens: 100, MaxTokens: 1000,
		Resolved: &core.Resolved{Operation: op, ModelName: "m", Model: core.ModelSpec{Price: core.Price{Input: 2, Output: 8}}},
		Target:   core.Target{Vendor: vendor, Route: core.RouteVendor{Vendor: vendor}}}
}

// worst is holdInput's price-table hold: 100 input tokens at 2 plus 1,000 output tokens at 8, per million.
const worst = (100*2 + 1000*8) / 1e6

func observe(e Estimator, n int, op, vendor string, cost float64, tokens int64) {
	for range n {
		e.Observe(core.TryCost{Project: "p", Operation: op, Model: "m", Vendor: vendor, CostUSD: cost, Tokens: tokens})
	}
}

func TestRingP95(t *testing.T) {
	var r ring
	for v := 1; v <= 4; v++ {
		r.add(float64(v))
	}
	if v, ok := r.p95(); ok {
		t.Errorf("4 values: p95 %g, true; want false", v)
	}
	r = ring{}
	for v := 1; v <= 20; v++ {
		r.add(float64(v))
	}
	if v, ok := r.p95(); !ok || v != 19 {
		t.Errorf("1 to 20: p95 %g, %v; want 19, true", v, ok)
	}
	r = ring{}
	for v := 1; v <= 250; v++ {
		r.add(float64(v))
	}
	if r.n != sampleSize {
		t.Fatalf("after 250 adds the ring holds %d values, want %d", r.n, sampleSize)
	}
	for i, v := range r.vals {
		if v < 51 || v > 250 {
			t.Fatalf("after 250 adds the ring holds %g at %d, want only 51 to 250", v, i)
		}
	}
	if v, ok := r.p95(); !ok || v != 240 {
		t.Errorf("after 250 adds: p95 %g, %v; want 240, true", v, ok)
	}
}

func TestHoldLevels(t *testing.T) {
	e := NewEstimator()
	observe(e, 5, "op1", "v", 1, -1)
	if got := e.Hold(holdInput("op1", "v"), core.BudgetUSD); got != 1 {
		t.Errorf("op1 on v after 5 tries of 1: hold %g, want 1", got)
	}
	if got := e.Hold(holdInput("op2", "v"), core.BudgetUSD); got != 1 {
		t.Errorf("op2 on v, from (project, model, vendor): hold %g, want 1", got)
	}
	observe(e, 5, "op9", "v2", 2, -1)
	if got := e.Hold(holdInput("op2", "v2"), core.BudgetUSD); got != 2 {
		t.Errorf("op2 on v2, from (project, model, vendor) of op9's tries: hold %g, want 2", got)
	}
	// v3 has no tries: (project, model) holds the 10 tries of 1 and 2, whose p95 is 2.
	if got := e.Hold(holdInput("op2", "v3"), core.BudgetUSD); got != 2 {
		t.Errorf("op2 on v3, from (project, model): hold %g, want 2", got)
	}
	// Another project or model has no tries at any level.
	other := holdInput("op1", "v")
	other.Project = "q"
	if got := e.Hold(other, core.BudgetUSD); !near(got, worst) {
		t.Errorf("project q: hold %g, want the price table's %g", got, worst)
	}

	e = NewEstimator()
	observe(e, 4, "op1", "v", 1, 30)
	for _, in := range []core.AdmitInput{holdInput("op1", "v"), holdInput("op2", "v"), holdInput("op2", "v2")} {
		if got := e.Hold(in, core.BudgetUSD); !near(got, worst) {
			t.Errorf("%s on %s with 4 tries at every level: hold %g, want the price table's %g", in.Resolved.Operation, in.Target.Vendor, got, worst)
		}
		if got := e.Hold(in, core.BudgetTokens); got != 1100 {
			t.Errorf("%s on %s with 4 tries at every level: token hold %g, want 1100", in.Resolved.Operation, in.Target.Vendor, got)
		}
	}
}

func TestHoldWorstCase(t *testing.T) {
	e := NewEstimator()
	for _, c := range []struct {
		name string
		edit func(in *core.AdmitInput)
		want float64
	}{
		{"max tokens 1000", func(in *core.AdmitInput) {}, (100*2 + 1000*8) / 1e6},
		{"the model's max_output_tokens 500", func(in *core.AdmitInput) {
			in.MaxTokens = 0
			in.Resolved.Model.Capabilities.MaxOutputTokens = 500
		}, (100*2 + 500*8) / 1e6},
		{"the route entry's max_output_tokens 300 over the model's", func(in *core.AdmitInput) {
			in.MaxTokens = 0
			in.Resolved.Model.Capabilities.MaxOutputTokens = 500
			in.Target.Route.Capabilities = &core.Capabilities{MaxOutputTokens: 300}
		}, (100*2 + 300*8) / 1e6},
		{"a route entry's capabilities with no max_output_tokens", func(in *core.AdmitInput) {
			in.MaxTokens = 0
			in.Resolved.Model.Capabilities.MaxOutputTokens = 500
			in.Target.Route.Capabilities = &core.Capabilities{Tools: true}
		}, (100*2 + 500*8) / 1e6},
		{"no max: 4096", func(in *core.AdmitInput) { in.MaxTokens = 0 }, (100*2 + 4096*8) / 1e6},
		{"the route entry's price over the model's", func(in *core.AdmitInput) {
			in.Target.Route.Price = &core.Price{Input: 2, Output: 16}
		}, (100*2 + 1000*16) / 1e6},
		{"a unit price", func(in *core.AdmitInput) { in.Resolved.Model.Price = core.Price{PerUnit: 0.01, UnitKind: "image"} }, 0.01},
		{"a unit price on the route entry", func(in *core.AdmitInput) {
			in.Target.Route.Price = &core.Price{PerUnit: 0.02, UnitKind: "image"}
		}, 0.02},
		{"no price", func(in *core.AdmitInput) { in.Resolved.Model.Price = core.Price{} }, 0},
	} {
		in := holdInput("op1", "v")
		c.edit(&in)
		if got := e.Hold(in, core.BudgetUSD); !near(got, c.want) {
			t.Errorf("%s: hold %g, want %g", c.name, got, c.want)
		}
	}
	// With no resolved config there is nothing to price.
	in := holdInput("op1", "v")
	in.Resolved = nil
	for _, m := range []core.BudgetMetric{core.BudgetUSD, core.BudgetTokens} {
		if got := e.Hold(in, m); got != 0 {
			t.Errorf("no resolved config, %s: hold %g, want 0", m, got)
		}
	}
}

func TestHoldTokens(t *testing.T) {
	e := NewEstimator()
	in := holdInput("op1", "v")
	in.MaxTokens = 50
	if got := e.Hold(in, core.BudgetTokens); got != 150 {
		t.Errorf("no samples: token hold %g, want 150", got)
	}
	observe(e, 5, "op1", "v", 1, 30)
	if got := e.Hold(in, core.BudgetTokens); got != 30 {
		t.Errorf("after 5 tries of 30 tokens: token hold %g, want 30", got)
	}

	// A try settled on the call path knows only its dollars.
	e = NewEstimator()
	observe(e, 5, "op1", "v", 3, -1)
	if got := e.Hold(in, core.BudgetTokens); got != 150 {
		t.Errorf("after 5 tries with unknown tokens: token hold %g, want the price table's 150", got)
	}
	if got := e.Hold(in, core.BudgetUSD); got != 3 {
		t.Errorf("after 5 tries of 3 with unknown tokens: hold %g, want 3", got)
	}
}

func TestHoldCalls(t *testing.T) {
	e := NewEstimator()
	in := holdInput("op1", "v")
	if got := e.Hold(in, core.BudgetCalls); got != 1 {
		t.Errorf("no samples: calls hold %g, want 1", got)
	}
	observe(e, 5, "op1", "v", 7, 70)
	if got := e.Hold(in, core.BudgetCalls); got != 1 {
		t.Errorf("after 5 tries: calls hold %g, want 1", got)
	}
	in.Resolved = nil
	if got := e.Hold(in, core.BudgetCalls); got != 1 {
		t.Errorf("no resolved config: calls hold %g, want 1", got)
	}
}

func TestSeedReplaces(t *testing.T) {
	e := NewEstimator()
	in := holdInput("op1", "v")
	observe(e, 5, "op1", "v", 1, 10)
	var seed []core.TryCost
	for range 5 {
		seed = append(seed, core.TryCost{Project: "p", Operation: "op1", Model: "m", Vendor: "v", CostUSD: 3, Tokens: 40})
	}
	e.Seed(seed)
	if got := e.Hold(in, core.BudgetUSD); got != 3 {
		t.Errorf("after the seed: hold %g, want 3", got)
	}
	if got := e.Hold(in, core.BudgetTokens); got != 40 {
		t.Errorf("after the seed: token hold %g, want 40", got)
	}

	// The seed is oldest first, so each ring keeps the newest tries.
	seed = nil
	for i := 1; i <= 250; i++ {
		seed = append(seed, core.TryCost{Project: "p", Operation: "op1", Model: "m", Vendor: "v", CostUSD: float64(i), Tokens: -1})
	}
	e.Seed(seed)
	if got := e.Hold(in, core.BudgetUSD); got != 240 {
		t.Errorf("after a seed of 1 to 250: hold %g, want 240, the p95 of the newest 200", got)
	}
	if got := e.Hold(in, core.BudgetTokens); got != 1100 {
		t.Errorf("after a seed with unknown tokens: token hold %g, want the price table's 1100", got)
	}

	e.Seed(nil)
	if got := e.Hold(in, core.BudgetUSD); !near(got, worst) {
		t.Errorf("after an empty seed: hold %g, want the price table's %g", got, worst)
	}
}

// estimateEnv is a Service with the default estimator on a real store at 12:00 UTC on 2026-03-11, with
// project demo holding vendor fake-a, model small-1 priced 2 and 8 USD per million input and output
// tokens, operation support.reply and soft budget b on that operation.
func estimateEnv(t *testing.T) (*Service, *store.PG, *fakeClock) {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"price":{"input":2,"output":8},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
		{core.KindBudget, "b", `{"limit":100,"match":{"operation":["support.reply"]}}`},
	} {
		in := core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	clock := &fakeClock{t: time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)}
	reg := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	return New(Options{Store: st, Registry: reg, Clock: clock, Node: "n1"}), st, clock
}

func TestAdmitHoldsEstimate(t *testing.T) {
	ctx := context.Background()
	s, _, clock := estimateEnv(t)
	snap, err := s.reg.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := snap.Budgets["b"]
	if !ok || spec.Hard {
		t.Fatalf("budget b: %+v, %v; want a soft budget", spec, ok)
	}
	start, _ := spec.WindowAt(clock.Now())
	key := bucketKey{budget: "b", hash: s.hashesOf(snap)["b"], window: start}
	inFlight := func() float64 {
		_, in := s.exp.amount("demo", key, clock.Now())
		return in
	}
	r := &core.Resolved{Operation: "support.reply", Group: "support", Variant: "default", ModelName: "small-1", Model: snap.Models["small-1"]}
	in := func(id string, holdFor time.Duration) core.AdmitInput {
		return core.AdmitInput{CallID: id, Project: "demo", Resolved: r, Target: core.Target{Vendor: "fake-a", Route: core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1"}},
			InputTokens: 100, MaxTokens: 1000, HoldFor: holdFor}
	}

	// With no tries known, the first attempt holds the price table's worst case.
	adm := s.Admitter().Admit(ctx, in("c1", time.Minute))
	if adm.Settle == nil {
		t.Fatal("Admit on a budget's operation answered no Settle")
	}
	if got := inFlight(); !near(got, worst) {
		t.Fatalf("first attempt: %g in flight, want the price table's %g", got, worst)
	}
	adm.Settle(1)
	for _, id := range []string{"c2", "c3", "c4", "c5"} {
		s.Admitter().Admit(ctx, in(id, time.Minute)).Settle(1)
	}
	// The five settled flights end when their minute is up; the next attempt holds the p95 of their costs.
	clock.add(2 * time.Minute)
	s.Admitter().Admit(ctx, in("c6", 0))
	if got := inFlight(); got != 1 {
		t.Errorf("after 5 tries of 1 USD: %g in flight, want 1, not the price table's %g", got, worst)
	}
}

func TestEstimatorJob(t *testing.T) {
	ctx := context.Background()
	s, st, clock := estimateEnv(t)
	var job func(context.Context) error
	for _, j := range s.Jobs() {
		if j.Name == "budget.estimator" {
			if j.Every != 24*time.Hour || !j.PerProcess {
				t.Errorf("budget.estimator: every %v, per process %v; want 24h, true", j.Every, j.PerProcess)
			}
			job = func(ctx context.Context) error { return j.Run(ctx, nil) }
		}
	}
	if job == nil {
		t.Fatal("no budget.estimator job")
	}

	row := func(cost float64, at time.Time) core.CallRow {
		id := core.NewID()
		return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
			Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "ok",
			Usage: core.Usage{InputTokens: 20, OutputTokens: 10}, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
	}
	now := clock.Now()
	var rows []core.CallRow
	for i := range 6 {
		rows = append(rows, row(2, now.Add(-time.Duration(i+1)*time.Hour)))
	}
	// Neither counts: with either, the p95 of 7 tries would be 100.
	untrusted := row(100, now.Add(-time.Hour))
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	refused := row(100, now.Add(-time.Hour))
	refused.Status, refused.ErrorKind = "error", core.ErrBudget
	rows = append(rows, untrusted, refused)
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}

	in := holdInput("support.reply", "fake-a")
	in.Project, in.Resolved.ModelName = "demo", "small-1"
	if got := s.est.Hold(in, core.BudgetUSD); !near(got, worst) {
		t.Fatalf("before the job: hold %g, want the price table's %g", got, worst)
	}
	if err := job(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.est.Hold(in, core.BudgetUSD); got != 2 {
		t.Errorf("after the job: hold %g, want 2", got)
	}
	if got := s.est.Hold(in, core.BudgetTokens); got != 30 {
		t.Errorf("after the job: token hold %g, want 30", got)
	}
}
