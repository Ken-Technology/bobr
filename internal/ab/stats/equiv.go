// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

// Equivalent reports whether the whole relative interval [low, high] lies inside [-mde, +mde].
// mde 0 means not set: never equivalent. The edges count as inside.
func Equivalent(low, high, mde float64) bool {
	return mde > 0 && low >= -mde && high <= mde
}
