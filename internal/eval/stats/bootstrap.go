// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math/rand/v2"
	"slices"
)

// bootstrapStream is the PCG stream of every bootstrap: "bobr" in ASCII.
const bootstrapStream = 0x626f6272

// Bootstrap answers the 95% percentile interval of the mean of xs: it draws resamples resamples of
// len(xs) values with replacement from a PCG seeded with (seed, 0x626f6272), sorts their means and
// answers the means at floor(0.025*resamples) and ceil(0.975*resamples)-1 (50 and 1949 for 2,000).
// The same xs and seed answer the same interval on every machine. Empty xs answers (0, 0), which a
// caller treats as absent; values that are all equal answer that value twice. resamples below 1
// counts as 1.
func Bootstrap(xs []float64, resamples int, seed uint64) (lo, hi float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	if slices.Min(xs) == slices.Max(xs) {
		return xs[0], xs[0]
	}
	resamples = max(resamples, 1)
	rng := rand.New(rand.NewPCG(seed, bootstrapStream))
	n := len(xs)
	means := make([]float64, resamples)
	for i := range means {
		var sum float64
		for range n {
			sum += xs[rng.IntN(n)]
		}
		means[i] = sum / float64(n)
	}
	slices.Sort(means)
	// The indices in whole numbers, so no rounding moves them: floor(25r/1000) and ceil(975r/1000)-1.
	loAt := 25 * resamples / 1000
	hiAt := (975*resamples+999)/1000 - 1
	return means[min(loAt, resamples-1)], means[max(hiAt, 0)]
}
