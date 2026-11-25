// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"fmt"
	"math"
)

// The planner (spec section 11): how many units per arm a 50/50 test needs to find a relative change, and how
// many days that takes. With sigma2 the variance of one unit's contribution, two arms of n units each give a
// difference with variance 2·sigma2/n.

// The plan's modes. A fixed interval holds only when read once at the planned size; a sequential one holds
// however often anyone reads it, and costs about 3 times the units.
const (
	PlanFixed      = "fixed"
	PlanSequential = "sequential"
)

// planMaxUnits is where PlanUnits gives up: past it no test of this operation finds the change.
const planMaxUnits = 1_000_000_000

// PlanZ is the standard normal quantile: math.Sqrt2 * math.Erfinv(2p - 1).
func PlanZ(p float64) float64 {
	return math.Sqrt2 * math.Erfinv(2*p-1)
}

// PlanUnits is the smallest units per arm n >= 2 at which a 50/50 test finds a change of delta, for a
// per-unit variance sigma2. mode is "fixed" or "sequential" (tuning n* = 5,000). With se = sqrt(2·sigma2/n),
// fixed needs delta >= (z(1 - alpha/2) + z(power))·se, and sequential delta >= h(V = se², N = 2n) + z(power)·se,
// with h the two-sided sequential half-width. It doubles n until the condition holds, then bisects. An error
// when n would pass 1,000,000,000, and for an unknown mode or an input out of range.
func PlanUnits(mode string, delta, sigma2, alpha, power float64) (int, error) {
	switch {
	case !(delta > 0) || math.IsInf(delta, 0):
		return 0, fmt.Errorf("the change to find must be above 0, got %g", delta)
	case !(sigma2 >= 0) || math.IsInf(sigma2, 0):
		return 0, fmt.Errorf("the per-unit variance must be 0 or more, got %g", sigma2)
	case !(alpha > 0 && alpha < 1):
		return 0, fmt.Errorf("alpha must be above 0 and below 1, got %g", alpha)
	case !(power > 0 && power < 1):
		return 0, fmt.Errorf("power must be above 0 and below 1, got %g", power)
	}
	zPower := PlanZ(power)
	var finds func(n int) bool
	switch mode {
	case PlanFixed:
		z := PlanZ(1-alpha/2) + zPower
		finds = func(n int) bool { return delta >= z*math.Sqrt(2*sigma2/float64(n)) }
	case PlanSequential:
		finds = func(n int) bool {
			v := 2 * sigma2 / float64(n)
			return delta >= SeqHalfWidth(v, int64(2*n), alpha, defaultNStar)+zPower*math.Sqrt(v)
		}
	default:
		return 0, fmt.Errorf("mode must be fixed or sequential, got %q", mode)
	}

	// Double until n finds delta; lo stays the last n that does not.
	lo, hi := 0, 2
	for !finds(hi) {
		if hi >= planMaxUnits {
			return 0, fmt.Errorf("finding a change of %g with a per-unit variance of %g needs more than %d units per arm",
				delta, sigma2, planMaxUnits)
		}
		lo, hi = hi, min(2*hi, planMaxUnits)
	}
	if lo == 0 {
		return hi, nil // 2 already finds it
	}
	// Bisect: lo does not find delta, hi does.
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if finds(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi, nil
}

// PlanDays is ceil(2n / (unitsPerDay * share)), with unitsPerDay below 1 counted as 1. share is in (0, 1].
// A quotient within 1e-9 above a whole number counts as that number: floating point, not a day.
func PlanDays(n int, unitsPerDay, share float64) int {
	return int(math.Ceil(2*float64(n)/(math.Max(unitsPerDay, 1)*share) - 1e-9))
}
