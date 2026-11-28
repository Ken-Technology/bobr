// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// estimateStore serves project demo's models and answers UsageSums from a slice. Any other method panics.
type estimateStore struct {
	core.Store
	models  map[string]core.ModelSpec
	sums    []core.UsageSum
	queries []core.UsageQuery
}

func (f *estimateStore) LoadSnapshot(_ context.Context, project string) (*core.Snapshot, error) {
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
	}
	return &core.Snapshot{Project: project, Models: f.models}, nil
}

func (f *estimateStore) UsageSums(_ context.Context, q core.UsageQuery) ([]core.UsageSum, error) {
	f.queries = append(f.queries, q)
	return f.sums, nil
}

func routeOf(vendors ...string) []core.Tier {
	tier := core.Tier{}
	for _, v := range vendors {
		tier.Vendors = append(tier.Vendors, core.RouteVendor{Vendor: v, VendorModel: v + "-model"})
	}
	return []core.Tier{tier}
}

// newEstimateService builds a service whose project demo has swift-2 (input 2, output 8 on fake-a, then fake-b)
// and swift-3 (input 3, output 12 on fake-a), and whose ledger holds sums.
func newEstimateService(t *testing.T, sums ...core.UsageSum) (*Service, *estimateStore) {
	t.Helper()
	st := &estimateStore{sums: sums, models: map[string]core.ModelSpec{
		"swift-2": {Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 2, Output: 8}, Route: routeOf("fake-a", "fake-b")},
		"swift-3": {Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 3, Output: 12}, Route: routeOf("fake-a")},
		"swift-9": {Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 1}},
	}}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)),
		Client: &http.Client{}, Clock: fakeClock{now}})
	return s, st
}

// replySum is an operator sum of support.reply: calls calls of 12 input and 5 output tokens on vendor.
func replySum(vendor string, calls int64, first time.Time) core.UsageSum {
	return core.UsageSum{Operation: "support.reply", Vendor: vendor, Model: "swift-2", Payer: core.PayerOperator,
		Calls: calls, InputTokens: 12 * calls, OutputTokens: 5 * calls, First: first}
}

func runEstimate(t *testing.T, s *Service, q core.EstimateQuery) core.Estimate {
	t.Helper()
	if q.Project == "" {
		q.Project = "demo"
	}
	e, err := s.Estimator.Estimate(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func nearEstimate(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestEstimateMove(t *testing.T) {
	s, st := newEstimateService(t, replySum("fake-a", 20, now.Add(-3*time.Hour)))
	if _, ok := s.Estimator.(estimator); !ok {
		t.Fatalf("Estimator is %T, want estimator", s.Estimator)
	}
	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3", Family: "swift"})
	if e.DeltaMonthlyUSD == nil || !nearEstimate(*e.DeltaMonthlyUSD, 0.0192) || e.DeltaPercent == nil || !nearEstimate(*e.DeltaPercent, 50) {
		t.Fatalf("delta %v, percent %v; want 0.0192 and 50 (%+v)", e.DeltaMonthlyUSD, e.DeltaPercent, e)
	}
	if !nearEstimate(e.OldMonthlyUSD, 0.0384) || !nearEstimate(e.NewMonthlyUSD, 0.0576) {
		t.Errorf("old %v, new %v; want 0.0384 and 0.0576", e.OldMonthlyUSD, e.NewMonthlyUSD)
	}
	if e.From != "swift-2" || e.To != "swift-3" || e.Calls != 20 || e.Days != 1 || e.Operations != 1 || e.TenantCalls != 0 ||
		e.Basis != "20 calls over 1 day on 1 operation" || e.Unknown != "" || len(e.Notes) != 0 {
		t.Errorf("estimate %+v", e)
	}
	want := []core.UsageQuery{{Project: "demo", Model: "swift-2", Family: "swift", Since: now.Add(-30 * 24 * time.Hour), Until: now}}
	if !reflect.DeepEqual(st.queries, want) {
		t.Errorf("UsageSums queries %+v, want %+v", st.queries, want)
	}
}

func TestEstimateScalesWindow(t *testing.T) {
	s, _ := newEstimateService(t, replySum("fake-a", 20, now.Add(-3*24*time.Hour)))
	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"})
	if e.Days != 3 || !nearEstimate(e.OldMonthlyUSD, 0.0128) || !nearEstimate(e.NewMonthlyUSD, 0.0192) || !nearEstimate(*e.DeltaMonthlyUSD, 0.0064) ||
		e.Basis != "20 calls over 3 days on 1 operation" {
		t.Errorf("3 days: %+v", e)
	}

	s, _ = newEstimateService(t, replySum("fake-a", 20, now.Add(-40*24*time.Hour)))
	e = runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"})
	if e.Days != 30 || !nearEstimate(e.OldMonthlyUSD, 0.00128) || !nearEstimate(*e.DeltaMonthlyUSD, 0.00064) {
		t.Errorf("40 days: %+v", e)
	}

	// Part of a day counts as a whole day.
	s, _ = newEstimateService(t, replySum("fake-a", 20, now.Add(-25*time.Hour)))
	if e = runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"}); e.Days != 2 {
		t.Errorf("25 hours: days %d, want 2", e.Days)
	}
}

func TestEstimateTenantLeftOut(t *testing.T) {
	tenant := replySum("fake-a", 7, now.Add(-5*24*time.Hour))
	tenant.Payer = core.PayerTenant
	s, _ := newEstimateService(t, replySum("fake-a", 20, now.Add(-3*time.Hour)), tenant)
	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"})
	if !nearEstimate(*e.DeltaMonthlyUSD, 0.0192) || !nearEstimate(*e.DeltaPercent, 50) || e.Calls != 20 || e.Days != 1 || e.TenantCalls != 7 ||
		e.Basis != "20 calls over 1 day on 1 operation; 7 tenant-paid calls left out" {
		t.Errorf("estimate %+v", e)
	}

	one := tenant
	one.Calls = 1
	s, _ = newEstimateService(t, replySum("fake-a", 1, now.Add(-3*time.Hour)), one)
	if e = runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"}); e.Basis != "1 call over 1 day on 1 operation; 1 tenant-paid call left out" {
		t.Errorf("basis %q", e.Basis)
	}
}

func TestEstimateOtherVendor(t *testing.T) {
	onB := replySum("fake-b", 10, now.Add(-3*time.Hour))
	onB.Operation = "support.triage"
	s, st := newEstimateService(t, replySum("fake-a", 20, now.Add(-3*time.Hour)), onB)
	// fake-b has its own price on swift-2, which its old cost uses.
	from := st.models["swift-2"]
	from.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a"}, {Vendor: "fake-b", Price: &core.Price{Input: 1, Output: 4}}}}}
	st.models["swift-2"] = from

	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"})
	// fake-a: 0.00128 -> 0.00192 a day; fake-b: 120 in and 50 out, 0.00032 at its own price -> 0.00096 at fake-a's new one.
	if !nearEstimate(e.OldMonthlyUSD, 30*(0.00128+0.00032)) || !nearEstimate(e.NewMonthlyUSD, 30*(0.00192+0.00096)) {
		t.Errorf("old %v, new %v", e.OldMonthlyUSD, e.NewMonthlyUSD)
	}
	if e.Calls != 30 || e.Operations != 2 || e.Basis != "30 calls over 1 day on 2 operations" {
		t.Errorf("estimate %+v", e)
	}
	want := []string{"fake-b does not serve swift-3; its calls are priced at fake-a's price"}
	if !reflect.DeepEqual(e.Notes, want) {
		t.Errorf("notes %q, want %q", e.Notes, want)
	}
}

func TestEstimateNoCalls(t *testing.T) {
	s, _ := newEstimateService(t)
	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"})
	if e.Unknown != "monthly change unknown: no calls in 30 days" || e.DeltaMonthlyUSD != nil || e.DeltaPercent != nil ||
		e.Calls != 0 || e.Days != 30 || e.From != "swift-2" || e.To != "swift-3" {
		t.Errorf("estimate %+v", e)
	}

	tenant := replySum("fake-a", 7, now.Add(-3*time.Hour))
	tenant.Payer = core.PayerTenant
	s, _ = newEstimateService(t, tenant)
	e = runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3"})
	if e.Unknown != "monthly change unknown: no calls in 30 days" || e.DeltaMonthlyUSD != nil || e.TenantCalls != 7 {
		t.Errorf("only tenant calls: %+v", e)
	}
}

func TestEstimateSpecsOverride(t *testing.T) {
	s, _ := newEstimateService(t, replySum("fake-a", 20, now.Add(-3*time.Hour)))
	to := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 4, Output: 12}, Route: routeOf("fake-a")}
	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-3", ToSpec: &to})
	// 240 input and 100 output tokens a day: 0.00216 a day at input 4.
	if !nearEstimate(e.NewMonthlyUSD, 0.0648) || !nearEstimate(*e.DeltaMonthlyUSD, 0.0264) {
		t.Errorf("estimate %+v", e)
	}

	// A spec stands in for a model the snapshot does not have.
	from := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 2, Output: 8}, Route: routeOf("fake-a")}
	e = runEstimate(t, s, core.EstimateQuery{From: "swift-1", To: "swift-4", FromSpec: &from, ToSpec: &to})
	if e.From != "swift-1" || e.To != "swift-4" || !nearEstimate(*e.DeltaMonthlyUSD, 0.0264) {
		t.Errorf("both specs: %+v", e)
	}
}

func TestEstimateModelProblems(t *testing.T) {
	s, _ := newEstimateService(t, replySum("fake-a", 20, now.Add(-3*time.Hour)))
	for _, q := range []core.EstimateQuery{{From: "nope", To: "swift-3"}, {From: "swift-2", To: "nope"}} {
		q.Project = "demo"
		_, err := s.Estimator.Estimate(context.Background(), q)
		if !errors.Is(err, core.ErrNotFound) || err.Error() != "model nope does not exist" {
			t.Errorf("Estimate(%s -> %s) = %v, want model nope does not exist", q.From, q.To, err)
		}
	}
	e := runEstimate(t, s, core.EstimateQuery{From: "swift-2", To: "swift-9"})
	if e.Unknown != "monthly change unknown: swift-9 has no route" || e.DeltaMonthlyUSD != nil || e.Days != 30 {
		t.Errorf("no route: %+v", e)
	}
}

// A call served through a bridge bills its chat tokens; its units (OCR pages) are only the record, so the
// estimate, read from the ledger, prices its tokens and never its units.
func TestEstimateLeavesOutBridgedUnits(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	bridged := core.Usage{InputTokens: 1000, Units: 5, UnitKind: core.UnitPage, Facts: map[string]string{core.FactBridge: "ocr/v1"}}
	if _, err := e.st.InsertCalls(context.Background(), []core.CallRow{
		measureRow("swift-2", now.Add(-time.Hour), 0, core.Usage{InputTokens: 1000, Units: 2, UnitKind: core.UnitPage}),
		measureRow("swift-2", now.Add(-time.Hour), 0, bridged),
	}); err != nil {
		t.Fatal(err)
	}
	spec := func(perUnit float64) *core.ModelSpec {
		return &core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Route: routeOf("fake-a"),
			Price: core.Price{Input: 1, PerUnit: perUnit, UnitKind: core.UnitPage}}
	}
	est := runEstimate(t, e.s, core.EstimateQuery{From: "swift-2", To: "swift-3", FromSpec: spec(0.001), ToSpec: spec(0.002)})
	// One day: 2,000 tokens at 1 per million and the plain call's 2 pages, scaled to 30 days.
	if est.Calls != 2 || est.Days != 1 || !nearEstimate(est.OldMonthlyUSD, 0.12) || !nearEstimate(est.NewMonthlyUSD, 0.18) {
		t.Fatalf("estimate %+v, want 2 calls over 1 day, old 0.12 and new 0.18", est)
	}
}
