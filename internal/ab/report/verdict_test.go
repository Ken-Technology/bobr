// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

func f(v float64) *float64 { return &v }

// cmpOf is a comparison of variant with change d and the interval [low, high].
func cmpOf(variant, verdict string, d, low, high float64) core.Comparison {
	return core.Comparison{Variant: variant, Verdict: verdict, Change: f(d), Low: f(low), High: f(high), Alpha: 0.025}
}

// reportOf is a report whose split check is split and whose primary, cost_per_call, has these comparisons.
func reportOf(split string, comparisons ...core.Comparison) *core.Report {
	return &core.Report{SplitCheck: core.SplitCheck{Status: split}, Metrics: []core.MetricResult{
		{Metric: "cost_per_call", Better: core.BetterLower, Role: core.MetricDecides, Comparisons: comparisons},
		{Metric: "latency_ms", Better: core.BetterLower, Role: core.MetricDecides,
			Comparisons: []core.Comparison{cmpOf("a", core.VerdictWorse, 9, 8, 10)}},
	}}
}

func TestDecide(t *testing.T) {
	better := cmpOf("a", core.VerdictBetter, -0.002, -0.003, -0.001)
	broken := reportOf(core.SplitOK, better)
	broken.Guardrails = []core.GuardrailResult{{Metric: "latency_ms", MaxWorse: 5, Variant: "a", Bound: f(8), Broken: true}}
	noControl := reportOf(core.SplitOK)
	noControl.NoControl = true
	notBuilt := reportOf(core.SplitOK)
	notBuilt.Metrics[0] = core.MetricResult{Metric: "error_rate", Better: core.BetterNone, Role: core.MetricAdvisory, Note: "not built yet"}
	advisory := reportOf(core.SplitOK, better)
	advisory.Metrics[0].Role = core.MetricAdvisory
	higher := reportOf(core.SplitOK, cmpOf("a", core.VerdictBetter, 0.1, 0.05, 0.15), cmpOf("b", core.VerdictBetter, 0.2, 0.1, 0.3))
	higher.Metrics[0].Better = core.BetterHigher
	arms := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}

	for _, c := range []struct {
		name string
		r    *core.Report
		want core.Verdict
	}{
		{"leak beats a better primary", reportOf(core.SplitLeak, better),
			core.Verdict{Status: core.StatusUntrustworthy, Arms: arms("a", "better")}},
		{"mismatch beats a better primary", reportOf(core.SplitMismatch, better),
			core.Verdict{Status: core.StatusUntrustworthy, Arms: arms("a", "better")}},
		{"a broken guardrail", broken, core.Verdict{Status: core.StatusGuardrail, Decided: true, Arms: arms("a", "better")}},
		{"no control", noControl, core.Verdict{Status: core.StatusNoControl}},
		{"one better treatment wins", reportOf(core.SplitOK, better),
			core.Verdict{Status: core.StatusBetter, Winner: "a", Decided: true, Arms: arms("a", "better")}},
		{"of two better, the larger improvement", reportOf(core.SplitOK, better, cmpOf("b", core.VerdictBetter, -0.003, -0.004, -0.002)),
			core.Verdict{Status: core.StatusBetter, Winner: "b", Decided: true, Arms: arms("a", "better", "b", "better")}},
		{"higher is better: the larger rise", higher,
			core.Verdict{Status: core.StatusBetter, Winner: "b", Decided: true, Arms: arms("a", "better", "b", "better")}},
		{"worse and undecided", reportOf(core.SplitOK, cmpOf("a", core.VerdictWorse, 1, 0.5, 1.5), cmpOf("b", core.VerdictUndecided, 0, -1, 1)),
			core.Verdict{Status: core.StatusUndecided, Arms: arms("a", "worse", "b", "undecided")}},
		{"all worse", reportOf(core.SplitOK, cmpOf("a", core.VerdictWorse, 1, 0.5, 1.5), cmpOf("b", core.VerdictWorse, 2, 1, 3)),
			core.Verdict{Status: core.StatusWorse, Decided: true, Arms: arms("a", "worse", "b", "worse")}},
		// b is equivalent on cost_per_call, so not cheaper: no winner, yet every arm is decided.
		{"worse and equivalent, not cheaper", reportOf(core.SplitOK, cmpOf("a", core.VerdictWorse, 1, 0.5, 1.5), cmpOf("b", core.VerdictEquivalent, 0, -0.01, 0.01)),
			core.Verdict{Status: core.StatusEquivalent, Decided: true, Arms: arms("a", "worse", "b", "equivalent")}},
		{"equivalent and undecided", reportOf(core.SplitOK, cmpOf("a", core.VerdictEquivalent, 0, -0.01, 0.01), cmpOf("b", core.VerdictUndecided, 0, -1, 1)),
			core.Verdict{Status: core.StatusUndecided, Arms: arms("a", "equivalent", "b", "undecided")}},
		{"too few units still decides", reportOf(core.SplitTooFew, better),
			core.Verdict{Status: core.StatusBetter, Winner: "a", Decided: true, Arms: arms("a", "better")}},
		{"the primary is not built yet", notBuilt, core.Verdict{Status: core.StatusUndecided}},
		{"an advisory primary never decides", advisory, core.Verdict{Status: core.StatusUndecided}},
	} {
		got := Decide(c.r)
		if got.Status != c.want.Status || got.Winner != c.want.Winner || got.Decided != c.want.Decided || len(got.Arms) != len(c.want.Arms) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
			continue
		}
		for arm, v := range c.want.Arms {
			if got.Arms[arm] != v {
				t.Errorf("%s: arms %v, want %v", c.name, got.Arms, c.want.Arms)
			}
		}
	}
}

// TestJudge: better and worse need the whole interval on one side of 0, strictly; a descriptive metric and a
// comparison with no interval are undecided.
func TestJudge(t *testing.T) {
	sp := core.ExperimentSpec{}.WithDefaults()
	cost := metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls)
	desc := metrics.DescriptiveCall("calls_per_unit", core.UnitColCalls, core.UnitColOne)
	for _, c := range []struct {
		better    string
		low, high float64
		want      string
	}{
		{core.BetterLower, -2, -1, core.VerdictBetter},
		{core.BetterLower, 1, 2, core.VerdictWorse},
		{core.BetterLower, -1, 0, core.VerdictUndecided},
		{core.BetterLower, 0, 1, core.VerdictUndecided},
		{core.BetterHigher, 1, 2, core.VerdictBetter},
		{core.BetterHigher, -2, -1, core.VerdictWorse},
		{core.BetterHigher, -1, 1, core.VerdictUndecided},
		{core.BetterNone, -2, -1, core.VerdictUndecided},
	} {
		cm := core.Comparison{Low: f(c.low), High: f(c.high)}
		judge(sp, cost, c.better, stats.Diff{}, &cm, 100, 0.05, 5000)
		if cm.Verdict != c.want {
			t.Errorf("better %s, [%v, %v]: %s, want %s", c.better, c.low, c.high, cm.Verdict, c.want)
		}
	}
	cm := core.Comparison{Low: f(-2), High: f(-1)}
	if judge(sp, desc, core.BetterLower, stats.Diff{}, &cm, 100, 0.05, 5000); cm.Verdict != core.VerdictUndecided {
		t.Errorf("a descriptive metric: %s, want undecided", cm.Verdict)
	}
	cm = core.Comparison{}
	if judge(sp, cost, core.BetterLower, stats.Diff{}, &cm, 100, 0.05, 5000); cm.Verdict != core.VerdictUndecided {
		t.Errorf("no interval: %s, want undecided", cm.Verdict)
	}
	if h := halfWidth(sp, 1, 1000, 0.05, 5000); h != stats.SeqHalfWidth(1, 1000, 0.05, 5000) {
		t.Errorf("halfWidth in sequential mode = %v", h)
	}
}

// TestJudgeUnitsNeededOddTotal: with 20,001 units in all, the report's interval (at N 20,001) holds 0, while the
// half-width stats.UnitsNeeded checks at 10,000 per arm (N 20,000) is already under d: past n*, the sequential
// half-width at a fixed variance grows with N. The units needed are still more than the arms have.
func TestJudgeUnitsNeededOddTotal(t *testing.T) {
	sp := core.ExperimentSpec{}.WithDefaults()
	cost := metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls)
	const n, v, alpha, nStar = 20001, 1.0, 0.05, 5000.0
	hw, under := stats.SeqHalfWidth(v, n, alpha, nStar), stats.SeqHalfWidth(v, n-1, alpha, nStar)
	d := (hw + under) / 2
	if !(under < d && d < hw) {
		t.Fatalf("no d between %v and %v", under, hw)
	}
	if units, _ := stats.UnitsNeeded(d, v, n/2, alpha, nStar, false); units != n/2 {
		t.Fatalf("stats.UnitsNeeded = %d, want %d: the test needs that case", units, n/2)
	}
	cm := core.Comparison{Change: f(d), Low: f(d - hw), High: f(d + hw)}
	judge(sp, cost, core.BetterLower, stats.Diff{D: d, V: v, N: n}, &cm, n/2, alpha, nStar)
	if cm.Verdict != core.VerdictUndecided || cm.UnitsNeeded == nil || *cm.UnitsNeeded != n/2+1 {
		got := "none"
		if cm.UnitsNeeded != nil {
			got = fmt.Sprint(*cm.UnitsNeeded)
		}
		t.Errorf("verdict %s, units needed %s; want undecided, needing %d per arm", cm.Verdict, got, n/2+1)
	}
}

// TestJudgeFixedNote: judge answers fixed mode's note when that rule holds the verdict back, and only then.
func TestJudgeFixedNote(t *testing.T) {
	cost := metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls)
	desc := metrics.DescriptiveCall("calls_per_unit", core.UnitColCalls, core.UnitColOne)
	fixed := func(planned int) core.ExperimentSpec {
		return core.ExperimentSpec{Mode: core.ExperimentModeFixed, PlannedUnits: planned}.WithDefaults()
	}
	for _, c := range []struct {
		name     string
		sp       core.ExperimentSpec
		m        ab.Metric
		minUnits int64
		want     string
		verdict  string
	}{
		{"before the planned size", fixed(1000), cost, 999, "fixed mode reads once, at 1000 units per arm", core.VerdictUndecided},
		{"no planned size", fixed(0), cost, 5000, "fixed mode needs planned_units", core.VerdictUndecided},
		{"at the planned size", fixed(1000), cost, 1000, "", core.VerdictBetter},
		{"sequential", core.ExperimentSpec{}.WithDefaults(), cost, 10, "", core.VerdictBetter},
		{"a descriptive metric", fixed(1000), desc, 10, "", core.VerdictUndecided},
	} {
		cm := core.Comparison{Low: f(-2), High: f(-1)}
		if note := judge(c.sp, c.m, core.BetterLower, stats.Diff{}, &cm, c.minUnits, 0.05, 5000); note != c.want || cm.Verdict != c.verdict {
			t.Errorf("%s: note %q, verdict %s; want %q, %s", c.name, note, cm.Verdict, c.want, c.verdict)
		}
	}
}
