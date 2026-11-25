// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The intervals and verdicts by mode. Task 04 adds the fixed mode, equivalence and the units still needed here,
// with no edit to report.go.

// halfWidth is the two-sided half-width of an interval in this experiment's mode. Until task 04,
// every mode reads sequential.
func halfWidth(sp core.ExperimentSpec, v float64, n int64, alpha, nStar float64) float64 {
	return stats.SeqHalfWidth(v, n, alpha, nStar)
}

// judge sets c.Verdict for one comparison on metric m, whose good direction is better (good side of
// 0: below it for lower, above it for higher): better when the whole interval [c.Low, c.High] is on
// the good side of 0 (strictly), worse when it is on the bad side, else undecided. A descriptive
// metric is always undecided. Task 04 adds the fixed mode's planned size, equivalence and
// c.UnitsNeeded here.
func judge(sp core.ExperimentSpec, m ab.Metric, better string, d stats.Diff, c *core.Comparison, minUnits int64, alpha, nStar float64) {
	c.Verdict = core.VerdictUndecided
	if m == nil || m.Descriptive() || c.Low == nil || c.High == nil {
		return
	}
	low, high := *c.Low, *c.High
	switch {
	case better == core.BetterLower && high < 0, better == core.BetterHigher && low > 0:
		c.Verdict = core.VerdictBetter
	case better == core.BetterLower && low > 0, better == core.BetterHigher && high < 0:
		c.Verdict = core.VerdictWorse
	}
}

// Decide is the experiment's verdict for a report, from the primary metric of each treatment arm,
// in this order: untrustworthy when the split check is mismatch or leak; guardrail when any guardrail
// is broken; no_control when the report has no control; then the primary metric's verdicts.
//
// The primary metric is the first of r.Metrics, as Compute lists it. One that is not built yet, or that
// cannot decide (its role is advisory or descriptive), leaves the verdict undecided. Of the treatments
// better on it, the winner is the one with the largest improvement, ties by name; when every treatment is
// worse, the verdict is worse. Task 04 adds equivalent.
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
	allWorse, best := true, 0.0
	for _, c := range primary.Comparisons {
		if c.Verdict != core.VerdictWorse {
			allWorse = false
		}
		if c.Verdict != core.VerdictBetter || c.Change == nil {
			continue
		}
		if i := improvement(c); v.Winner == "" || i > best || i == best && c.Variant < v.Winner {
			v.Winner, best = c.Variant, i
		}
	}
	switch {
	case v.Winner != "":
		v.Status, v.Decided = core.StatusBetter, true
	case allWorse:
		v.Status, v.Decided = core.StatusWorse, true
	}
	return v
}
