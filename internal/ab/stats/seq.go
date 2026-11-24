// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import "math"

// The asymptotic confidence sequences of Waudby-Smith, Arnold, Wu, Howard and Ramdas, "Time-uniform central
// limit theory and asymptotic confidence sequences", Annals of Statistics 2024 (equations 9 and 134), as
// GrowthBook ports them in sequential_interval_halfwidth and sequential_interval_halfwidth_one_sided
// (github.com/growthbook/growthbook, packages/stats at commit 624063e, MIT) and TensorZero in
// asymptotic_confidence_sequences.rs (github.com/tensorzero/tensorzero, Apache-2.0); see NOTICE.
//
// V is the variance of the estimate (already over n), N the units behind it: sqrt(V·N) is the spread of
// one unit. An interval d ± h holds at every look at once, so anyone may read the report as often as they like.

// defaultNStar is the tuning size when the experiment plans no size.
const defaultNStar = 5000

// Rho is the tuning: sqrt((-2 ln a + ln(-2 ln a + 1)) / nStar).
func Rho(alpha, nStar float64) float64 {
	l := -2 * math.Log(alpha)
	return math.Sqrt((l + math.Log(l+1)) / nStar)
}

// SeqHalfWidth is the two-sided half-width: h = sqrt(V·N) · sqrt(2(Nρ²+1) · ln(sqrt(Nρ²+1)/a) / (Nρ)²).
// The interval d ± h holds at every moment with probability 1 - a. With n < 1 it is +Inf: no interval.
func SeqHalfWidth(v float64, n int64, alpha, nStar float64) float64 {
	if n < 1 {
		return math.Inf(1)
	}
	rho, N := Rho(alpha, nStar), float64(n)
	t := N*rho*rho + 1
	return math.Sqrt(v*N) * math.Sqrt(2*t*math.Log(math.Sqrt(t)/alpha)/((N*rho)*(N*rho)))
}

// SeqHalfWidthOneSided is the one-sided half-width: h = sqrt(V·N) · sqrt(2(Nρ²+1)/(Nρ)² · ln(1 + sqrt(Nρ²+1)/(2a))).
// As in GrowthBook, ρ here is Rho(2a, nStar): its sequential_rho with two_sided=False tunes at twice alpha.
// With n < 1 it is +Inf: no bound.
func SeqHalfWidthOneSided(v float64, n int64, alpha, nStar float64) float64 {
	if n < 1 {
		return math.Inf(1)
	}
	rho, N := Rho(2*alpha, nStar), float64(n)
	t := N*rho*rho + 1
	return math.Sqrt(v*N) * math.Sqrt(2*t/((N*rho)*(N*rho))*math.Log(1+math.Sqrt(t)/(2*alpha)))
}

// NStar is the tuning size: plannedUnits × arms when plannedUnits > 0, else 5,000.
func NStar(plannedUnits, arms int) float64 {
	if plannedUnits > 0 && arms > 0 {
		return float64(plannedUnits) * float64(arms)
	}
	return defaultNStar
}
