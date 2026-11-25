// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package stats holds the statistics of the A/B report: a ratio's estimate and variance from per-unit sums,
// the sequential intervals, and the split check's Bayes factor. Every function is pure: no I/O, no clock.
//
// This file ports the delta method for a ratio of means from GrowthBook's variance_of_ratios
// (github.com/growthbook/growthbook, packages/stats at commit 624063e, MIT; see NOTICE), after Deng,
// Knoblich and Lu, "Applying the Delta Method in Metric Analytics", KDD 2018.
package stats

import "github.com/Ken-Technology/bobr/internal/core"

// Ratio is one arm's ratio estimate from per-unit sums.
type Ratio struct {
	N       int64
	Mean    float64 // m = ΣX / ΣY; valid only when HasMean
	Var     float64 // Var(m); valid only when OK
	HasMean bool    // ΣY > 0
	OK      bool    // HasMean and N >= 2: an interval exists
}

// RatioFromSums: x̄ = ΣX/n, ȳ = ΣY/n, s_x² = (ΣXX - n·x̄²)/(n-1), s_y² likewise, s_xy = (ΣXY - n·x̄·ȳ)/(n-1),
// m = ΣX/ΣY, Var(m) = (s_x² - 2·m·s_xy + m²·s_y²) / (n·ȳ²), clamped at 0 against rounding.
// With n < 2 or ΣY = 0 there is no interval, never a zero-width one (GrowthBook returns 0 here).
func RatioFromSums(s core.MetricSums) Ratio {
	r := Ratio{N: s.N}
	if s.N < 1 || !(s.SumY > 0) {
		return r
	}
	r.Mean, r.HasMean = s.SumX/s.SumY, true
	if s.N < 2 {
		return r
	}
	n := float64(s.N)
	xbar, ybar := s.SumX/n, s.SumY/n
	sxx := (s.SumXX - n*xbar*xbar) / (n - 1)
	syy := (s.SumYY - n*ybar*ybar) / (n - 1)
	sxy := (s.SumXY - n*xbar*ybar) / (n - 1)
	m := r.Mean
	r.Var = max(0, (sxx-2*m*sxy+m*m*syy)/(n*ybar*ybar))
	r.OK = true
	return r
}

// Diff is a treatment against the control.
type Diff struct {
	D, V  float64 // d = m_t - m_c, V = Var(m_t) + Var(m_c)
	R, VR float64 // r = m_t/m_c - 1, Var(r) = Var(m_t)/m_c² + m_t²·Var(m_c)/m_c⁴
	HasR  bool    // m_c != 0
	N     int64   // n_t + n_c
}

// Compare answers false when either arm has no interval.
func Compare(t, c Ratio) (Diff, bool) {
	if !t.OK || !c.OK {
		return Diff{}, false
	}
	d := Diff{D: t.Mean - c.Mean, V: t.Var + c.Var, N: t.N + c.N}
	if c.Mean != 0 {
		c2 := c.Mean * c.Mean
		d.R = t.Mean/c.Mean - 1
		d.VR = t.Var/c2 + t.Mean*t.Mean*c.Var/(c2*c2)
		d.HasR = true
	}
	return d, true
}
