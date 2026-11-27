// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report_test

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The fixed mode, equivalence and the units still needed, through Compute on the acceptance demo's rows.

// sumCalls is demo.calls with each row's cost from cost (demoCost when nil). When sums is not nil, it adds each
// written unit to its arm's sums: one call per unit, so x is the row's cost and y is 1.
func (d demo) sumCalls(from, to, def, concise int, at time.Time, cost func(arm, unit string) float64, keep func(arm string) bool, sums map[string]core.MetricSums) {
	d.t.Helper()
	vs := []core.Variant{{Name: "default", Weight: def}, {Name: "concise", Weight: concise}}
	var rows []core.CallRow
	for i := from; i <= to; i++ {
		unit := fmt.Sprintf("u%04d", i)
		arm := registry.PickVariant("draft-concise", vs, unit).Name
		if keep != nil && !keep(arm) {
			continue
		}
		r := row(arm, unit, at.Add(time.Duration(i)*time.Microsecond))
		if cost != nil {
			r.CostUSD = cost(arm, unit)
		}
		rows = append(rows, r)
		if sums != nil {
			s, x := sums[arm], r.CostUSD
			s.N++
			s.SumX, s.SumY, s.SumXX, s.SumYY, s.SumXY = s.SumX+x, s.SumY+1, s.SumXX+x*x, s.SumYY+1, s.SumXY+x
			sums[arm] = s
		}
	}
	if n, err := d.srv.Store.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		d.t.Fatalf("insert %d rows: %d, %v", len(rows), n, err)
	}
}

// upTo keeps each arm's units until the arm has n[arm].
func upTo(n map[string]int) func(arm string) bool {
	kept := map[string]int{}
	return func(arm string) bool {
		if kept[arm] >= n[arm] {
			return false
		}
		kept[arm]++
		return true
	}
}

// swapped gives each arm the other arm's cost: concise is the expensive one.
func swapped(arm, unit string) float64 {
	if arm == "default" {
		return demoCost("concise", unit)
	}
	return demoCost("default", unit)
}

// reportWith is the current phase's report after edit changes the experiment's spec in the loaded snapshot, as
// if the spec had been written so.
func (d demo) reportWith(set *ab.MetricSet, edit func(*core.ExperimentSpec)) *core.Report {
	d.t.Helper()
	ctx := context.Background()
	snap, err := d.srv.Store.LoadSnapshot(ctx, "demo")
	if err != nil {
		d.t.Fatal(err)
	}
	sp := snap.Experiments["draft-concise"]
	edit(&sp)
	snap.Experiments["draft-concise"] = sp
	st := d.srv.Parts.Store
	r, err := report.Compute(ctx, report.Env{Store: st, Phases: phase.New(st), Metrics: set, Now: time.Now}, snap, "draft-concise", 0)
	if err != nil {
		d.t.Fatalf("compute: %v", err)
	}
	return r
}

// valuesMetric is a unit metric that answers fixed values; higher is better.
type valuesMetric struct {
	name   string
	values []ab.UnitValue
}

func (m valuesMetric) Name() string      { return m.name }
func (m valuesMetric) Better() string    { return core.BetterHigher }
func (m valuesMetric) Descriptive() bool { return false }
func (m valuesMetric) UnitValues(context.Context, core.Store, string, core.SumsQuery) (ab.UnitResult, error) {
	return ab.UnitResult{Values: m.values}, nil
}

// spread is n matured units of arm, the i-th with x = 1 + shift + 0.2·frac(i·0.618...) and y = 1: values
// with little noise, whose spread does not depend on shift. It returns them and their sums.
func spread(arm string, n int, shift float64) ([]ab.UnitValue, core.MetricSums) {
	var vs []ab.UnitValue
	var s core.MetricSums
	for i := range n {
		_, frac := math.Modf(float64(i) * 0.6180339887498949)
		x := 1 + shift + 0.2*frac
		vs = append(vs, ab.UnitValue{Unit: fmt.Sprintf("%s-%03d", arm, i), Variant: arm, X: x, Y: 1, Matured: true})
		s.N++
		s.SumX, s.SumY, s.SumXX, s.SumYY, s.SumXY = s.SumX+x, s.SumY+1, s.SumXX+x*x, s.SumYY+1, s.SumXY+x
	}
	return vs, s
}

// valuesOf is a metric named name whose concise arm is default's values shifted by shift, and the comparison of
// concise against default that the report should compute from them.
func valuesOf(t *testing.T, name string, n int, shift float64) (valuesMetric, stats.Diff) {
	t.Helper()
	def, ds := spread("default", n, 0)
	con, cs := spread("concise", n, shift)
	d, ok := stats.Compare(stats.RatioFromSums(cs), stats.RatioFromSums(ds))
	if !ok {
		t.Fatalf("%s: no comparison", name)
	}
	return valuesMetric{name: name, values: append(def, con...)}, d
}

// comparison is metric m's comparison of concise against default.
func comparison(t *testing.T, r *core.Report, metric string) core.Comparison {
	t.Helper()
	m := metricOf(t, r, metric)
	if len(m.Comparisons) != 1 || m.Comparisons[0].Variant != "concise" {
		t.Fatalf("%s comparisons = %+v, want concise alone", metric, m.Comparisons)
	}
	return m.Comparisons[0]
}

func TestFixedModeWaitsForPlannedSize(t *testing.T) {
	spec := `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"mode":"fixed","planned_units":1000}`
	d := newDemo(t, spec)
	start := d.start(spec, 50, 50)
	sums := map[string]core.MetricSums{}

	// 950 and 900 units: concise is clearly cheaper, but the smaller arm is below the planned 1,000.
	d.sumCalls(1, 3000, 50, 50, start.CreatedAt, nil, upTo(map[string]int{"default": 950, "concise": 900}), sums)
	r := d.report(metrics.Default, 0)
	wantUnits(t, r, 950, 900)
	if r.Mode != core.ExperimentModeFixed {
		t.Fatalf("mode %s, want fixed", r.Mode)
	}
	for _, m := range r.Metrics {
		for _, c := range m.Comparisons {
			if c.Verdict != core.VerdictUndecided || c.UnitsNeeded != nil || c.UnitsNeededOver10x {
				t.Errorf("%s %s before the planned size: %+v, want undecided with no units needed", m.Metric, c.Variant, c)
			}
		}
	}
	if c := comparison(t, r, "cost_per_call"); c.High == nil || *c.High >= 0 {
		t.Fatalf("cost_per_call = %+v, want a fixed interval below 0", c)
	}
	if v := r.Verdict; v.Status != core.StatusUndecided || v.Decided || v.Winner != "" || v.Arms["concise"] != core.VerdictUndecided {
		t.Fatalf("verdict before the planned size = %+v, want undecided", v)
	}
	// Each metric that waits says why; a descriptive one does not wait.
	for metric, want := range map[string]string{"cost_per_call": "fixed mode reads once, at 1000 units per arm",
		"error_rate": "fixed mode reads once, at 1000 units per arm", "calls_per_unit": ""} {
		if m := metricOf(t, r, metric); m.Note != want {
			t.Errorf("%s note before the planned size %q, want %q", metric, m.Note, want)
		}
	}

	// 100 more in each arm: 1,050 and 1,000. The smaller arm reaches the planned size.
	d.sumCalls(3001, 6000, 50, 50, start.CreatedAt, nil, upTo(map[string]int{"default": 100, "concise": 100}), sums)
	r = d.report(metrics.Default, 0)
	wantUnits(t, r, 1050, 1000)
	c := comparison(t, r, "cost_per_call")
	if c.Verdict != core.VerdictBetter || c.Alpha != 0.05 {
		t.Fatalf("cost_per_call at the planned size = %+v, want better at alpha 0.05", c)
	}
	if v := r.Verdict; v.Status != core.StatusBetter || !v.Decided || v.Winner != "concise" {
		t.Fatalf("verdict at the planned size = %+v, want better, winner concise", v)
	}
	if m := metricOf(t, r, "cost_per_call"); m.Note != "" {
		t.Errorf("cost_per_call note at the planned size %q, want none", m.Note)
	}

	// The interval is d ± 1.96·sqrt(V), with d and V from the rows written.
	want, ok := stats.Compare(stats.RatioFromSums(sums["concise"]), stats.RatioFromSums(sums["default"]))
	if !ok {
		t.Fatal("no comparison from the rows written")
	}
	h := (*c.High - *c.Low) / 2
	if mid := (*c.High + *c.Low) / 2; math.Abs(*c.Change-want.D) > 1e-6*math.Abs(want.D) || math.Abs(mid-*c.Change) > 1e-9*math.Abs(want.D) {
		t.Errorf("change %v, middle %v; want %v", *c.Change, mid, want.D)
	}
	if z := h / math.Sqrt(want.V); math.Abs(z-stats.Z(0.975)) > 1e-6 || math.Abs(z-1.96) > 1e-4 {
		t.Errorf("half-width %v is %v·sqrt(V), want 1.959964·sqrt(V)", h, z)
	}
	if seq := stats.SeqHalfWidth(want.V, want.N, 0.05, stats.NStar(1000, 2)); !(h < seq) {
		t.Errorf("fixed half-width %v is not under the sequential one %v", h, seq)
	}
	// Each arm's interval is fixed too.
	a := armOf(t, metricOf(t, r, "cost_per_call"), "concise")
	if ar := stats.RatioFromSums(sums["concise"]); math.Abs((*a.High-*a.Low)/2-stats.FixedHalfWidth(ar.Var, 0.05)) > 1e-6*(*a.High-*a.Low) {
		t.Errorf("concise's interval [%v, %v], want %v ± %v", *a.Low, *a.High, ar.Mean, stats.FixedHalfWidth(ar.Var, 0.05))
	}

	// Fixed mode with no planned size never decides.
	r = d.reportWith(metrics.Default, func(sp *core.ExperimentSpec) { sp.PlannedUnits = 0 })
	if c := comparison(t, r, "cost_per_call"); c.Verdict != core.VerdictUndecided || r.Verdict.Status != core.StatusUndecided || r.Verdict.Decided {
		t.Errorf("fixed mode with no planned_units: %+v, verdict %+v; want undecided", c, r.Verdict)
	}
	if m := metricOf(t, r, "cost_per_call"); m.Note != "fixed mode needs planned_units" {
		t.Errorf("cost_per_call note with no planned_units %q, want %q", m.Note, "fixed mode needs planned_units")
	}
}

func TestEquivalentWhileCheaper(t *testing.T) {
	spec := `{"operation":"support.draft","primary":{"metric":"outcome:reply"},"mde":0.05}`
	reply, _ := valuesOf(t, "outcome:reply", 500, 0) // the same values in both arms
	set := &ab.MetricSet{}
	set.Register(metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls))
	set.Register(reply)

	// The demo's costs: concise is cheaper.
	d := newDemo(t, spec)
	start := d.start(spec, 50, 50)
	d.sumCalls(1, 400, 50, 50, start.CreatedAt, nil, nil, nil)
	r := d.report(set, 0)
	if c := comparison(t, r, "cost_per_call"); c.Verdict != core.VerdictBetter {
		t.Fatalf("cost_per_call = %+v, want concise better (cheaper)", c)
	}
	c := comparison(t, r, "outcome:reply")
	if c.Verdict != core.VerdictEquivalent || c.RelativeLow == nil || *c.RelativeLow < -0.05 || *c.RelativeHigh > 0.05 {
		t.Fatalf("outcome:reply = %+v, want equivalent with the relative interval inside ±5%%", c)
	}
	t.Logf("outcome:reply relative interval [%s, %s]", digits(c.RelativeLow, 4), digits(c.RelativeHigh, 4))
	if v := r.Verdict; v.Status != core.StatusEquivalent || !v.Decided || v.Winner != "concise" || v.Arms["concise"] != core.VerdictEquivalent {
		t.Fatalf("equivalent and cheaper: verdict %+v, want equivalent, decided, winner concise", v)
	}

	// Without mde the same numbers are undecided, and d is 0, so no units are needed.
	r = d.reportWith(set, func(sp *core.ExperimentSpec) { sp.MDE = 0 })
	if c := comparison(t, r, "outcome:reply"); c.Verdict != core.VerdictUndecided || c.UnitsNeeded != nil || c.UnitsNeededOver10x {
		t.Errorf("without mde: %+v, want undecided with no units needed", c)
	}
	if v := r.Verdict; v.Status != core.StatusUndecided || v.Decided || v.Winner != "" {
		t.Errorf("without mde: verdict %+v, want undecided", v)
	}

	// The costs swapped: concise is equivalent but not cheaper, so there is no winner, yet the test is decided.
	d = newDemo(t, spec)
	start = d.start(spec, 50, 50)
	d.sumCalls(1, 400, 50, 50, start.CreatedAt, swapped, nil, nil)
	r = d.report(set, 0)
	if c := comparison(t, r, "cost_per_call"); c.Verdict != core.VerdictWorse {
		t.Fatalf("cost_per_call with the costs swapped = %+v, want worse", c)
	}
	if v := r.Verdict; v.Status != core.StatusEquivalent || !v.Decided || v.Winner != "" || v.Arms["concise"] != core.VerdictEquivalent {
		t.Fatalf("equivalent, not cheaper: verdict %+v, want equivalent, decided, no winner", v)
	}
}

// TestDecideEquivalent: the winner rules among several treatments.
func TestDecideEquivalent(t *testing.T) {
	fp := func(v float64) *float64 { return &v }
	cm := func(variant, verdict string, change float64) core.Comparison {
		return core.Comparison{Variant: variant, Verdict: verdict, Change: fp(change), Low: fp(change - 1), High: fp(change + 1)}
	}
	// of is a report whose primary (higher is better) has primary, and whose cost_per_call has cost.
	of := func(primary, cost []core.Comparison) *core.Report {
		return &core.Report{SplitCheck: core.SplitCheck{Status: core.SplitOK}, Metrics: []core.MetricResult{
			{Metric: "outcome:reply", Better: core.BetterHigher, Role: core.MetricDecides, Comparisons: primary},
			{Metric: "cost_per_call", Better: core.BetterLower, Role: core.MetricDecides, Comparisons: cost},
		}}
	}
	const eq, better, worse, und = core.VerdictEquivalent, core.VerdictBetter, core.VerdictWorse, core.VerdictUndecided
	for _, c := range []struct {
		name        string
		r           *core.Report
		status, win string
		decided     bool
	}{
		{"better beats a cheaper equivalent with a larger change",
			of([]core.Comparison{cm("a", better, 0.01), cm("b", eq, 0.02)}, []core.Comparison{cm("a", worse, 1), cm("b", better, -1)}),
			core.StatusBetter, "a", true},
		{"of two cheaper equivalents, the larger improvement",
			of([]core.Comparison{cm("a", eq, 0.01), cm("b", eq, 0.02)}, []core.Comparison{cm("a", better, -1), cm("b", better, -1)}),
			core.StatusEquivalent, "b", true},
		{"a cheaper equivalent wins beside an undecided arm",
			of([]core.Comparison{cm("a", eq, 0), cm("b", und, 0.5)}, []core.Comparison{cm("a", better, -1), cm("b", better, -1)}),
			core.StatusEquivalent, "a", true},
		{"every arm equivalent, none cheaper",
			of([]core.Comparison{cm("a", eq, 0), cm("b", eq, 0)}, []core.Comparison{cm("a", und, -1), cm("b", worse, 1)}),
			core.StatusEquivalent, "", true},
		{"an equivalent not cheaper beside a worse arm: every arm decided, no winner",
			of([]core.Comparison{cm("a", eq, 0), cm("b", worse, -1)}, []core.Comparison{cm("a", und, 0), cm("b", better, -1)}),
			core.StatusEquivalent, "", true},
		{"no cost_per_call: not cheaper",
			&core.Report{Metrics: []core.MetricResult{{Metric: "outcome:reply", Better: core.BetterHigher, Role: core.MetricDecides,
				Comparisons: []core.Comparison{cm("a", eq, 0), cm("b", und, 0)}}}},
			core.StatusUndecided, "", false},
	} {
		v := report.Decide(c.r)
		if v.Status != c.status || v.Winner != c.win || v.Decided != c.decided {
			t.Errorf("%s: %+v, want status %s, winner %q, decided %v", c.name, v, c.status, c.win, c.decided)
		}
	}
}

func TestUnitsNeeded(t *testing.T) {
	spec := `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"metrics":["outcome:near","outcome:far","outcome:same"]}`
	const n = 500 // units per arm of each outcome
	near, nearD := valuesOf(t, "outcome:near", n, 0.005)
	far, _ := valuesOf(t, "outcome:far", n, 0.0005)
	same, _ := valuesOf(t, "outcome:same", n, 0)
	set := &ab.MetricSet{}
	set.Register(metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls))
	for _, m := range []valuesMetric{near, far, same} {
		set.Register(m)
	}
	d := newDemo(t, spec)
	start := d.start(spec, 50, 50)
	d.sumCalls(1, 400, 50, 50, start.CreatedAt, nil, nil, nil)

	r := d.report(set, 0)
	c := comparison(t, r, "outcome:near")
	want, over := stats.UnitsNeeded(nearD.D, nearD.V, nearD.N/2, 0.05, 5000, false)
	if c.Verdict != core.VerdictUndecided || over || c.UnitsNeeded == nil || *c.UnitsNeeded != want || want <= n || c.UnitsNeededOver10x {
		t.Fatalf("outcome:near = %+v (units needed %s), want undecided needing %d > %d units per arm", c, intOf(c.UnitsNeeded), want, n)
	}
	t.Logf("outcome:near: change %s [%s, %s], units needed %d per arm (now %d)", digits(c.Change, 4), digits(c.Low, 4), digits(c.High, 4), want, n)
	if c := comparison(t, r, "outcome:far"); c.Verdict != core.VerdictUndecided || !c.UnitsNeededOver10x || c.UnitsNeeded != nil {
		t.Errorf("outcome:far = %+v, want undecided, over 10x, no number", c)
	}
	if c := comparison(t, r, "outcome:same"); c.Verdict != core.VerdictUndecided || *c.Change != 0 || c.UnitsNeeded != nil || c.UnitsNeededOver10x {
		t.Errorf("outcome:same = %+v, want d 0 with neither", c)
	}
	if c := comparison(t, r, "cost_per_call"); c.Verdict != core.VerdictBetter || c.UnitsNeeded != nil || c.UnitsNeededOver10x {
		t.Errorf("cost_per_call = %+v, want better with no units needed", c)
	}

	// In fixed mode past the planned size, the units needed come from the fixed half-width.
	r = d.reportWith(set, func(sp *core.ExperimentSpec) { sp.Mode, sp.PlannedUnits = core.ExperimentModeFixed, 10 })
	want, _ = stats.UnitsNeeded(nearD.D, nearD.V, nearD.N/2, 0.05, stats.NStar(10, 2), true)
	if c := comparison(t, r, "outcome:near"); c.Verdict != core.VerdictUndecided || c.UnitsNeeded == nil || *c.UnitsNeeded != want || want <= n {
		t.Errorf("outcome:near in fixed mode = %+v (units needed %s), want undecided needing %d", c, intOf(c.UnitsNeeded), want)
	}
	// Before the planned size, fixed mode is undecided with no units needed.
	r = d.reportWith(set, func(sp *core.ExperimentSpec) { sp.Mode, sp.PlannedUnits = core.ExperimentModeFixed, 100000 })
	if c := comparison(t, r, "outcome:near"); c.Verdict != core.VerdictUndecided || c.UnitsNeeded != nil || c.UnitsNeededOver10x {
		t.Errorf("outcome:near before the planned size = %+v, want undecided with no units needed", c)
	}
}

func intOf(v *int64) string {
	if v == nil {
		return "nil"
	}
	return fmt.Sprint(*v)
}
