// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The split check: the anytime-valid test of Lindon and Malek, "Anytime-valid inference for multinomial count
// data", NeurIPS 2022. It takes the place of GrowthBook's check_srm (github.com/growthbook/growthbook,
// packages/stats at commit 624063e, MIT; see NOTICE), a chi-squared test that is valid at one look only.
// Here the evidence is a Bayes factor: by Ville's inequality, the chance that it ever reaches 1,000 over a
// whole phase when the split is right is at most 1 in 1,000, however often anyone checks.

// splitPrior is the prior's concentration: a_j = splitPrior · p_j.
const splitPrior = 100

// The split check's limits.
const (
	splitMinUnits = 100  // below it, too_few
	splitMismatch = 1000 // a Bayes factor at or above it is a mismatch
)

// SplitEvidence is the Bayes factor for unit counts n against shares p (each above 0, summing to 1),
// with the prior a_j = 100·p_j: log BF = log B(a + n) - log B(a) - Σ n_j·ln p_j, where
// log B(a) = Σ lgamma(a_j) - lgamma(Σ a_j). Computed in logs (math.Lgamma), then exp.
//
// Past log BF 709.78, exp overflows to +Inf, which JSON cannot carry: the evidence is then the largest
// float64, which still reads mismatch.
func SplitEvidence(n []int64, p []float64) float64 {
	var logBF, sumA, sumAN float64
	for j := range n {
		a := splitPrior * p[j]
		an := a + float64(n[j])
		logBF += lgamma(an) - lgamma(a) - float64(n[j])*math.Log(p[j])
		sumA += a
		sumAN += an
	}
	logBF += lgamma(sumA) - lgamma(sumAN)
	return min(math.Exp(logBF), math.MaxFloat64)
}

// lgamma is ln Γ(x) for x > 0.
func lgamma(x float64) float64 {
	v, _ := math.Lgamma(x)
	return v
}

// SplitStatus: too_few under 100 units; leak when leakUnits > 0 or crossovers above 1% of units;
// mismatch when bf >= 1000; else ok. In that order.
func SplitStatus(units, leakUnits, crossovers int64, bf float64) string {
	switch {
	case units < splitMinUnits:
		return core.SplitTooFew
	case leakUnits > 0 || crossovers*100 > units:
		return core.SplitLeak
	case bf >= splitMismatch:
		return core.SplitMismatch
	}
	return core.SplitOK
}
