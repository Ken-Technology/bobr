// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import "math"

// Kappa answers Cohen's kappa over pairs of (people's choice, judge's choice) indexes among k choices,
// linear-weighted when weighted; ok is false when it is undefined. With p[i][j] the share of pairs with
// people's index i and judge's index j, row shares r[i], column shares c[j] and weights w[i][j]
// (1 - |i - j| / (k - 1) when weighted; 1 on the diagonal and 0 off it when not), po = Σ w p,
// pe = Σ w r c and kappa = (po - pe) / (1 - pe). It follows Cohen's kappa in Langfuse's
// statistics-utils.ts (MIT). ok is false with no pairs, k under 2, an index out of range, or 1 - pe
// of 0 (within 1e-12), as when every pair is the same choice.
func Kappa(pairs [][2]int, k int, weighted bool) (kappa float64, ok bool) {
	n := len(pairs)
	if n == 0 || k < 2 {
		return 0, false
	}
	counts := make([][]float64, k)
	for i := range counts {
		counts[i] = make([]float64, k)
	}
	rows, cols := make([]float64, k), make([]float64, k)
	for _, pr := range pairs {
		i, j := pr[0], pr[1]
		if i < 0 || i >= k || j < 0 || j >= k {
			return 0, false
		}
		counts[i][j]++
		rows[i]++
		cols[j]++
	}
	nf := float64(n)
	var po, pe float64
	for i := range k {
		for j := range k {
			w := 0.0
			switch {
			case i == j:
				w = 1
			case weighted:
				w = 1 - math.Abs(float64(i-j))/float64(k-1)
			}
			po += w * counts[i][j] / nf
			pe += w * (rows[i] / nf) * (cols[j] / nf)
		}
	}
	if math.Abs(1-pe) < 1e-12 {
		return 0, false
	}
	return (po - pe) / (1 - pe), true
}
