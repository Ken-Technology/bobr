// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// planCost is the metric the plan tests read.
var planCost = core.MetricPair{Name: "cost_per_call", Num: core.UnitColCost, Den: core.UnitColCalls}

// planDay is yesterday at 09:00 UTC: inside the 14-day window, and one calendar day for 200 rows a second apart.
func planDay() time.Time {
	return time.Now().UTC().Truncate(24 * time.Hour).Add(-15 * time.Hour)
}

// planInput reads support.draft over the 14 days before now.
func planInput() core.ABPlanInput {
	return core.ABPlanInput{Operation: "support.draft", Metric: "cost_per_call", Since: time.Now().Add(-14 * 24 * time.Hour)}
}

// planRow is one call of one attempt that the planner reads: a trusted gateway row of support.draft, ok, with
// no experiment.
func planRow(variant, unit string, at time.Time, cost float64) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.draft",
		Group: "support", Variant: variant, Type: core.TypeChat, Model: "ab-big", Vendor: "fake-a", VendorModel: "a-big",
		Status: "ok", CostUSD: cost, CostSource: core.CostPriceTable, LatencyMS: 300, CacheStatus: core.CacheOff,
		UnitKey: unit, Trusted: true, Source: "gateway"}
}

// planAcceptanceRows are acceptance step 2's 200 calls of default, one per unit u9001 to u9200, a second apart
// from at. Each costs (400 × 3 + (150 + h mod 100) × 15) / 1e6 USD, h the first 4 bytes of SHA-256("Draft for
// uNNNN") as a big-endian integer.
func planAcceptanceRows(at time.Time) []core.CallRow {
	var rows []core.CallRow
	for n := 9001; n <= 9200; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("Draft for u%04d", n)))
		h := binary.BigEndian.Uint32(sum[:4])
		cost := (400*3 + float64(150+h%100)*15) / 1e6
		rows = append(rows, planRow("default", fmt.Sprintf("u%04d", n), at.Add(time.Duration(n-9001)*time.Second), cost))
	}
	return rows
}

func planBaseline(t *testing.T, st *store.PG, in core.ABPlanInput) (core.MetricSums, int) {
	t.Helper()
	s, days, err := st.PlanBaseline(context.Background(), "demo", in, planCost)
	if err != nil {
		t.Fatal(err)
	}
	return s, days
}

// TestPlanBaselineRows: the acceptance rows give 200 units on one day and the baseline 0.0041976; rows that
// are not trusted gateway rows of the operation in the window never count.
func TestPlanBaselineRows(t *testing.T) {
	st := testdb.Store(t)
	insertRows(t, st, planAcceptanceRows(planDay())...)
	s, days := planBaseline(t, st, planInput())
	if s.N != 200 || s.SumY != 200 || s.SumYY != 200 || days != 1 {
		t.Fatalf("sums %+v, %d days; want 200 units of one call each, on 1 day", s, days)
	}
	if m := s.SumX / s.SumY; math.Abs(m-0.0041976) > 5e-8 {
		t.Errorf("baseline %.10f, want 0.0041976", m)
	}

	never := func(change func(r *core.CallRow)) core.CallRow {
		r := planRow("default", "u9999", planDay().Add(time.Hour), 0.5)
		change(&r)
		return r
	}
	insertRows(t, st,
		never(func(r *core.CallRow) { r.Trusted = false }),
		never(func(r *core.CallRow) { r.Source = "ingest" }),
		never(func(r *core.CallRow) { r.Source = "eval" }),
		never(func(r *core.CallRow) { r.Run = "r1" }),
		never(func(r *core.CallRow) { r.VariantForced = true }),
		never(func(r *core.CallRow) { r.Operation = "support.reply" }),
		never(func(r *core.CallRow) { r.StartedAt = time.Now().Add(-15 * 24 * time.Hour) }),
		never(func(r *core.CallRow) { r.Project = "other" }),
	)
	if after, afterDays := planBaseline(t, st, planInput()); !nearSums(after, s) || afterDays != days {
		t.Errorf("rows that never count changed the baseline: %+v, %d days; was %+v, %d", after, afterDays, s, days)
	}
}

// TestPlanBaselineAnyExperiment: rows of an experiment and rows of none both count.
func TestPlanBaselineAnyExperiment(t *testing.T) {
	st := testdb.Store(t)
	a := planRow("default", "u1", planDay(), 0.001)
	b := planRow("default", "u2", planDay(), 0.003)
	b.Experiment = "exp1"
	insertRows(t, st, a, b)
	if s, _ := planBaseline(t, st, planInput()); s.N != 2 || math.Abs(s.SumX-0.004) > 1e-15 {
		t.Errorf("sums %+v, want both units: 2, cost 0.004", s)
	}
}

// TestPlanBaselineVariant: with a variant, only its rows count; without one, every variant's do.
func TestPlanBaselineVariant(t *testing.T) {
	st := testdb.Store(t)
	insertRows(t, st, planRow("default", "u1", planDay(), 0.001), planRow("default", "u2", planDay(), 0.002),
		planRow("concise", "u3", planDay(), 0.004))
	in := planInput()
	if s, _ := planBaseline(t, st, in); s.N != 3 || math.Abs(s.SumX-0.007) > 1e-15 {
		t.Errorf("every variant: %+v, want 3 units, cost 0.007", s)
	}
	in.Variant = "default"
	if s, _ := planBaseline(t, st, in); s.N != 2 || math.Abs(s.SumX-0.003) > 1e-15 {
		t.Errorf("variant default: %+v, want 2 units, cost 0.003", s)
	}
}

// TestPlanBaselineUnits: a unit with two calls is one unit, a call with no unit key is a unit of its own, a call
// with two attempts is one call, and the input's unit picks the key.
func TestPlanBaselineUnits(t *testing.T) {
	st := testdb.Store(t)
	a1 := planRow("default", "u1", planDay(), 0.001)
	a2 := planRow("concise", "u1", planDay().Add(time.Second), 0.002) // u1 in two variants is still one unit
	n1 := planRow("default", "", planDay(), 0.004)
	n2 := planRow("default", "", planDay(), 0.008)
	f1 := planRow("default", "u2", planDay(), 0.010)
	f1.Status = "error"
	f2 := planRow("default", "u2", planDay().Add(time.Second), 0.020)
	f2.ID, f2.CallID, f2.Attempt, f2.FellBack = core.NewID(), f1.CallID, 2, true
	for _, r := range []*core.CallRow{&a1, &a2, &n1} {
		r.Tenant = "ta"
	}
	n2.Tenant, f1.Tenant, f2.Tenant = "tb", "tb", "tb"
	insertRows(t, st, a1, a2, n1, n2, f1, f2)

	// By unit: u1 (2 calls, 0.003), u2 (1 call of two attempts, 0.030), and each keyless call.
	s, _ := planBaseline(t, st, planInput())
	want := core.MetricSums{N: 4, SumX: 0.003 + 0.030 + 0.004 + 0.008, SumY: 2 + 1 + 1 + 1,
		SumXX: 0.003*0.003 + 0.030*0.030 + 0.004*0.004 + 0.008*0.008, SumYY: 4 + 1 + 1 + 1,
		SumXY: 0.003*2 + 0.030 + 0.004 + 0.008}
	if !nearSums(s, want) {
		t.Errorf("by unit: %+v, want %+v", s, want)
	}

	// By tenant: ta (3 calls, 0.007) and tb (2 calls, 0.038).
	in := planInput()
	in.Unit = core.UnitTenant
	s, _ = planBaseline(t, st, in)
	want = core.MetricSums{N: 2, SumX: 0.045, SumY: 5, SumXX: 0.007*0.007 + 0.038*0.038, SumYY: 9 + 4, SumXY: 0.007*3 + 0.038*2}
	if !nearSums(s, want) {
		t.Errorf("by tenant: %+v, want %+v", s, want)
	}

	// By call: five calls, each its own unit.
	in.Unit = core.UnitCall
	if s, _ = planBaseline(t, st, in); s.N != 5 || s.SumY != 5 {
		t.Errorf("by call: %+v, want 5 units of one call", s)
	}

	// An unknown unit or column answers invalid before any query: a cancelled context would fail a query.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	in.Unit = "household"
	if _, _, err := st.PlanBaseline(cancelled, "demo", in, planCost); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit: %v, want invalid", err)
	}
	bad := core.MetricPair{Name: "bad", Num: "cost; DROP TABLE calls", Den: core.UnitColCalls}
	if _, _, err := st.PlanBaseline(cancelled, "demo", planInput(), bad); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit column: %v, want invalid", err)
	}
}

// TestPlanBaselineDays: rows on two calendar days (UTC) are 2 days with data; no rows are 0.
func TestPlanBaselineDays(t *testing.T) {
	st := testdb.Store(t)
	if s, days := planBaseline(t, st, planInput()); s.N != 0 || days != 0 {
		t.Errorf("no rows: %+v, %d days; want none", s, days)
	}
	day := planDay().Truncate(24 * time.Hour)
	insertRows(t, st, planRow("default", "u1", day.Add(-time.Second), 0.001), planRow("default", "u2", day, 0.001),
		planRow("default", "u3", day.Add(23*time.Hour), 0.001))
	if _, days := planBaseline(t, st, planInput()); days != 2 {
		t.Errorf("%d days, want 2", days)
	}
}

// TestPlanBaselineMatchesArmSums: on one experiment and one variant, the planner's sums are the report's, for
// every metric the sums tests read.
func TestPlanBaselineMatchesArmSums(t *testing.T) {
	st := testdb.Store(t)
	insertRows(t, st, sumsBase()...)
	arms := armSums(t, st, sumsQuery(core.UnitUnit))
	for _, variant := range []string{"default", "concise"} {
		for _, m := range sumsMetrics {
			in := core.ABPlanInput{Operation: "support.draft", Variant: variant, Metric: m.Name, Since: sumsStart}
			got, days, err := st.PlanBaseline(context.Background(), "demo", in, m)
			if err != nil {
				t.Fatal(err)
			}
			if want := arms[variant].Metrics[m.Name]; !nearSums(got, want) || days != 1 {
				t.Errorf("%s %s: %+v, %d days; want %+v, 1 day", variant, m.Name, got, days, want)
			}
		}
	}
}

// nearSums compares sums to a relative 1e-12.
func nearSums(got, want core.MetricSums) bool {
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-12*math.Max(math.Abs(b), 1e-300) }
	return got.N == want.N && near(got.SumX, want.SumX) && near(got.SumY, want.SumY) && near(got.SumXX, want.SumXX) &&
		near(got.SumYY, want.SumYY) && near(got.SumXY, want.SumXY)
}
