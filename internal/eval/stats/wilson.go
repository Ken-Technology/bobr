// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import "math"

// wilsonZ is the normal quantile of a two-sided 95% interval.
const wilsonZ = 1.959964

// Wilson answers the 95% Wilson score interval of k successes in n trials (z = 1.959964). n of 0 or
// below answers (0, 1). The rule follows TensorZero's stats.rs (Apache-2.0): with p = k/n,
// d = 1 + z²/n, the centre (p + z²/(2n)) / d and the half width z·sqrt(p(1-p)/n + z²/(4n²)) / d,
// the ends clamped to [0, 1].
func Wilson(k, n int) (lo, hi float64) {
	if n <= 0 {
		return 0, 1
	}
	nf := float64(n)
	p := float64(k) / nf
	z2 := wilsonZ * wilsonZ
	d := 1 + z2/nf
	c := (p + z2/(2*nf)) / d
	h := wilsonZ * math.Sqrt(p*(1-p)/nf+z2/(4*nf*nf)) / d
	lo, hi = math.Max(0, c-h), math.Min(1, c+h)
	// The ends are exactly 0 with no success and 1 with no failure; rounding must not move them.
	if k <= 0 {
		lo = 0
	}
	if k >= n {
		hi = 1
	}
	return lo, hi
}
