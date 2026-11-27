// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The intervals and verdicts by mode: the fixed mode's interval and planned size, equivalence, and the units
// still needed.

// costPerCall is the metric that tells whether an equivalent arm is cheaper.
const costPerCall = "cost_per_call"

// fixedMode reports whether sp, defaults applied, reads fixed intervals.
func fixedMode(sp core.ExperimentSpec) bool {
	return sp.WithDefaults().Mode == core.ExperimentModeFixed
}

// halfWidth is the two-sided half-width of an interval in this experiment's mode: in fixed mode the fixed
// one, valid only when read once at the planned size; else the sequential one, valid at every look.
// Guardrails do not read it: they keep the sequential one-sided bound in both modes, because the job checks
// them every few minutes, so they must hold at every look.
func halfWidth(sp core.ExperimentSpec, v float64, n int64, alpha, nStar float64) float64 {
	if fixedMode(sp) {
		return stats.FixedHalfWidth(v, alpha)
	}
	return stats.SeqHalfWidth(v, n, alpha, nStar)
}

// judge sets c.Verdict for one comparison on metric m, whose good direction is better (good side of
// 0: below it for lower, above it for higher). The first rule that matches wins:
//
//  1. A descriptive metric, or a comparison with no interval: undecided.
//  2. Fixed mode before the planned size (minUnits, the smaller arm's units, below planned_units), or
//     fixed mode with no planned_units: undecided. The fixed interval is valid only when read once, at
//     that size. judge answers the note that says so, "fixed mode reads once, at <planned_units> units
//     per arm" or "fixed mode needs planned_units", and report.go puts it on the metric.
//  3. The whole interval [c.Low, c.High] on the good side of 0 (strictly): better. On the bad side: worse.
//  4. With mde set, the whole relative interval inside [-mde, +mde]: equivalent.
//  5. Else undecided and, when d is not 0, the units per arm it would need: c.UnitsNeeded, or
//     c.UnitsNeededOver10x when 10 times the current count is not enough. The answer is always above the
//     current count: with an odd total, stats.UnitsNeeded starts from d.N/2 per arm, half a unit under the
//     report's count, where the sequential half-width past n* is a little smaller than the report's. It
//     can then answer that count for an interval that holds 0.
//
// It answers a note only under rule 2, else "".
func judge(sp core.ExperimentSpec, m ab.Metric, better string, d stats.Diff, c *core.Comparison, minUnits int64, alpha, nStar float64) (note string) {
	c.Verdict = core.VerdictUndecided
	if m == nil || m.Descriptive() || c.Low == nil || c.High == nil {
		return ""
	}
	fixed := fixedMode(sp)
	switch {
	case fixed && sp.PlannedUnits <= 0:
		return "fixed mode needs planned_units"
	case fixed && minUnits < int64(sp.PlannedUnits):
		return fmt.Sprintf("fixed mode reads once, at %d units per arm", sp.PlannedUnits)
	}
	low, high := *c.Low, *c.High
	switch {
	case better == core.BetterLower && high < 0, better == core.BetterHigher && low > 0:
		c.Verdict = core.VerdictBetter
		return ""
	case better == core.BetterLower && low > 0, better == core.BetterHigher && high < 0:
		c.Verdict = core.VerdictWorse
		return ""
	}
	if sp.MDE > 0 && d.HasR && c.RelativeLow != nil && c.RelativeHigh != nil && stats.Equivalent(*c.RelativeLow, *c.RelativeHigh, sp.MDE) {
		c.Verdict = core.VerdictEquivalent
		return ""
	}
	if d.D != 0 {
		units, over := stats.UnitsNeeded(d.D, d.V, d.N/2, alpha, nStar, fixed)
		switch {
		case over:
			c.UnitsNeededOver10x = true
		case units > 0:
			units = max(units, d.N/2+1)
			c.UnitsNeeded = &units
		}
	}
	return ""
}

// Decide is the experiment's verdict for a report, from the primary metric of each treatment arm,
// in this order: untrustworthy when the split check is mismatch or leak; guardrail when any guardrail
// is broken; no_control when the report has no control; then the primary metric's verdicts.
//
// The primary metric is the first of r.Metrics, as Compute lists it. One that is not built yet, or that
// cannot decide (its role is advisory or descriptive), leaves the verdict undecided. A treatment is a
// winner when it is better on the primary, or equivalent on it and cheaper: its cost_per_call comparison
// is better (the whole interval below 0). A better winner beats an equivalent one; then the larger
// improvement on the primary wins, ties by name.
//
// The status: better when the winner is better; equivalent when the winner is equivalent (and so cheaper).
// With no winner, when every treatment is decided (worse or equivalent, none of them cheaper), the status is
// the best of them: equivalent when any treatment is equivalent, else worse. Else undecided. Decided is true
// for better, worse, equivalent and guardrail.
func Decide(r *core.Report) core.Verdict {
	v := core.Verdict{Status: core.StatusUndecided}
	var primary *core.MetricResult
	if len(r.Metrics) > 0 {
		primary = &r.Metrics[0]
	}
	deciding := primary != nil && primary.Note != noteNotBuilt && primary.Role == core.MetricDecides && len(primary.Comparisons) > 0
	if deciding {
		v.Arms = map[string]string{}
		for _, c := range primary.Comparisons {
			v.Arms[c.Variant] = c.Verdict
		}
	}

	switch {
	case r.SplitCheck.Status == core.SplitMismatch || r.SplitCheck.Status == core.SplitLeak:
		v.Status = core.StatusUntrustworthy
		return v
	case slices.ContainsFunc(r.Guardrails, func(g core.GuardrailResult) bool { return g.Broken }):
		v.Status, v.Decided = core.StatusGuardrail, true
		return v
	case r.NoControl:
		v.Status = core.StatusNoControl
		return v
	case !deciding:
		return v
	}

	// improvement is how far c's change goes in the good direction.
	improvement := func(c core.Comparison) float64 {
		if primary.Better == core.BetterLower {
			return -*c.Change
		}
		return *c.Change
	}
	// cheaper reports whether variant's cost_per_call comparison is better.
	cheaper := func(variant string) bool {
		for _, m := range r.Metrics {
			if m.Metric != costPerCall {
				continue
			}
			i := slices.IndexFunc(m.Comparisons, func(c core.Comparison) bool { return c.Variant == variant })
			return i >= 0 && m.Comparisons[i].Verdict == core.VerdictBetter
		}
		return false
	}
	// rank orders the winners: 2 for better, 1 for equivalent and cheaper, 0 for no winner.
	rank := func(c core.Comparison) int {
		switch {
		case c.Change == nil:
			return 0
		case c.Verdict == core.VerdictBetter:
			return 2
		case c.Verdict == core.VerdictEquivalent && cheaper(c.Variant):
			return 1
		}
		return 0
	}
	// settled is true while every treatment is worse or equivalent: decided, and a winner only when
	// equivalent and cheaper. anyEquivalent is true when one of them is equivalent.
	settled, anyEquivalent := true, false
	winRank, best := 0, 0.0
	for _, c := range primary.Comparisons {
		settled = settled && (c.Verdict == core.VerdictWorse || c.Verdict == core.VerdictEquivalent)
		anyEquivalent = anyEquivalent || c.Verdict == core.VerdictEquivalent
		k := rank(c)
		if k == 0 {
			continue
		}
		i := improvement(c)
		if v.Winner == "" || k > winRank || k == winRank && (i > best || i == best && c.Variant < v.Winner) {
			v.Winner, winRank, best = c.Variant, k, i
		}
	}
	switch {
	case winRank == 2:
		v.Status, v.Decided = core.StatusBetter, true
	case winRank == 1, settled && anyEquivalent:
		v.Status, v.Decided = core.StatusEquivalent, true
	case settled:
		v.Status, v.Decided = core.StatusWorse, true
	}
	return v
}
