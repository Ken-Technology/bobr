// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// The same values and seed answer the same interval every time; another seed answers another.
func TestBootstrapDeterministic(t *testing.T) {
	xs := make([]float64, 30)
	for i := range xs {
		xs[i] = float64((i*7)%10) / 10
	}
	lo1, hi1 := Bootstrap(xs, 2000, 42)
	lo2, hi2 := Bootstrap(xs, 2000, 42)
	if lo1 != lo2 || hi1 != hi2 {
		t.Fatalf("seed 42 answered [%v, %v] then [%v, %v]", lo1, hi1, lo2, hi2)
	}
	if lo1 >= hi1 {
		t.Fatalf("seed 42 answered [%v, %v], want lo below hi", lo1, hi1)
	}
	lo3, hi3 := Bootstrap(xs, 2000, 43)
	if lo3 == lo1 && hi3 == hi1 {
		t.Fatalf("seeds 42 and 43 both answered [%v, %v]", lo1, hi1)
	}
}

// The interval of 0.1 to 1.0 holds their mean and stays inside the values.
func TestBootstrapCovers(t *testing.T) {
	xs := make([]float64, 10)
	for i := range xs {
		xs[i] = float64(i+1) / 10
	}
	lo, hi := Bootstrap(xs, 2000, 7)
	if !(lo < 0.55 && 0.55 < hi) || lo < 0.1 || hi > 1.0 {
		t.Fatalf("Bootstrap(0.1..1.0) = [%v, %v], want an interval inside [0.1, 1] around 0.55", lo, hi)
	}
}

func TestBootstrapEdges(t *testing.T) {
	if lo, hi := Bootstrap(nil, 2000, 1); lo != 0 || hi != 0 {
		t.Errorf("Bootstrap(empty) = (%v, %v), want (0, 0)", lo, hi)
	}
	if lo, hi := Bootstrap([]float64{0.4}, 2000, 1); lo != 0.4 || hi != 0.4 {
		t.Errorf("Bootstrap(0.4) = (%v, %v), want (0.4, 0.4)", lo, hi)
	}
	same := []float64{0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1}
	if lo, hi := Bootstrap(same, 2000, 1); lo != 0.1 || hi != 0.1 {
		t.Errorf("Bootstrap(seven 0.1) = (%v, %v), want (0.1, 0.1)", lo, hi)
	}
}

// The interval is the sorted resample means at floor(0.025*r) and ceil(0.975*r)-1, drawn from a PCG seeded
// with (seed, 0x626f6272). The test rebuilds the means step by step and pins one interval, so a moved index,
// another stream or a Go release that changes PCG fails here.
func TestBootstrapIndices(t *testing.T) {
	xs := make([]float64, 30) // distinct values, so neighboring means differ and an index off by one shows
	for i := range xs {
		xs[i] = math.Sqrt(float64(i + 1))
	}
	for _, tc := range []struct{ resamples, loAt, hiAt int }{{2000, 50, 1949}, {1000, 25, 974}, {100, 2, 97}, {7, 0, 6}} {
		rng := rand.New(rand.NewPCG(9, 0x626f6272))
		means := make([]float64, tc.resamples)
		for i := range means {
			var sum float64
			for range len(xs) {
				sum += xs[rng.IntN(len(xs))]
			}
			means[i] = sum / float64(len(xs))
		}
		slices.Sort(means)
		if tc.loAt > 0 && (means[tc.loAt-1] == means[tc.loAt] || means[tc.loAt] == means[tc.loAt+1] ||
			means[tc.hiAt-1] == means[tc.hiAt] || means[tc.hiAt] == means[tc.hiAt+1]) {
			t.Fatalf("%d resamples: the means next to the interval's ends are equal, so the test cannot see an index off by one", tc.resamples)
		}
		if lo, hi := Bootstrap(xs, tc.resamples, 9); lo != means[tc.loAt] || hi != means[tc.hiAt] {
			t.Errorf("%d resamples: Bootstrap = [%v, %v], want means[%d] and means[%d], [%v, %v]",
				tc.resamples, lo, hi, tc.loAt, tc.hiAt, means[tc.loAt], means[tc.hiAt])
		}
	}
	if lo, hi := Bootstrap(xs, 2000, 9); lo != 3.278032732114241 || hi != 4.175778813399772 {
		t.Errorf("Bootstrap(sqrt 1..30, 2000, 9) = [%v, %v], want [3.278032732114241, 4.175778813399772]", lo, hi)
	}
}
