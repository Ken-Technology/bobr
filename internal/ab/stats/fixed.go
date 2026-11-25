// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import "math"

// Z is the standard normal quantile: Z(0.975) is 1.959964. Computed as sqrt(2)·math.Erfinv(2p - 1).
func Z(p float64) float64 {
	return math.Sqrt2 * math.Erfinv(2*p-1)
}

// FixedHalfWidth is z(1 - alpha/2)·sqrt(v): valid only when read once, at the planned size. Read it at every
// look and the chance of a false verdict grows with each look; the sequential half-width is the one that
// holds at every look.
func FixedHalfWidth(v, alpha float64) float64 {
	return Z(1-alpha/2) * math.Sqrt(v)
}
