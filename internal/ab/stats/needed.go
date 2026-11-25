// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import "math"

// UnitsNeeded is the units per arm at which the half-width would fall under abs(d) at the current
// variance: with n units per arm now (n = N/2), the variance at n' units per arm is V·n/n' and N' = 2n'.
// The search doubles n' from n until the half-width is under abs(d), then bisects to the smallest
// whole n'. It answers over10x true (and 0) when 10 times the current count is not enough, and
// (0, false) when d is 0 or n is 0. fixed picks FixedHalfWidth, else SeqHalfWidth.
//
// The variance scales from both arms as if they were the same size: V is the sum of the two arms'
// variances, each over its own count, and both are taken to shrink alike as each arm grows to n'. With
// arms of unequal size the answer is an estimate, not a promise. Both half-widths fall as n' grows, so
// the bisection is sound. An answer of n means the half-width at n per arm is already under abs(d).
func UnitsNeeded(d, v float64, n int64, alpha, nStar float64, fixed bool) (units int64, over10x bool) {
	if d == 0 || n <= 0 {
		return 0, false
	}
	target := math.Abs(d)
	enough := func(m int64) bool {
		vm := v * float64(n) / float64(m)
		if fixed {
			return FixedHalfWidth(vm, alpha) < target
		}
		return SeqHalfWidth(vm, 2*m, alpha, nStar) < target
	}
	limit := 10 * n
	if !enough(limit) {
		return 0, true
	}
	if enough(n) {
		return n, false
	}
	// lo is never enough, hi always is.
	lo, hi := n, min(2*n, limit)
	for !enough(hi) {
		lo, hi = hi, min(2*hi, limit)
	}
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if enough(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi, false
}
