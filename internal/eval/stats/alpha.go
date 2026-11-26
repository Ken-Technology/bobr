// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math"
	"slices"
)

// Alpha answers Krippendorff's alpha over units (one slice of coders' values per unit; NaN is a missing value), nominal or ordinal; ok is false when it is undefined. Built by evals task 06.
//
// It is computed by the coincidence matrix: every ordered pair of two values of one unit with m values
// adds 1/(m-1) to the cell of those two values. Alpha is 1 - Do/De, Do the observed disagreement over
// the matrix and De the one expected from the values' totals, each weighted by the squared distance of
// the metric: nominal, 0 for the same value and 1 for any other; ordinal, the count of values from one
// to the other, both included, less half of the two ends' own counts, squared.
func Alpha(units [][]float64, ordinal bool) (alpha float64, ok bool) {
	// The pairable values: NaN dropped, and units with fewer than two values left out.
	var kept [][]float64
	for _, u := range units {
		var vs []float64
		for _, v := range u {
			if !math.IsNaN(v) {
				vs = append(vs, v)
			}
		}
		if len(vs) >= 2 {
			kept = append(kept, vs)
		}
	}
	if len(kept) == 0 {
		return 0, false
	}

	// The distinct values, ascending, and each one's index.
	var values []float64
	for _, vs := range kept {
		values = append(values, vs...)
	}
	slices.Sort(values)
	values = slices.Compact(values)
	index := make(map[float64]int, len(values))
	for i, v := range values {
		index[v] = i
	}
	nv := len(values)

	// The coincidence matrix o, and n_c, the sum of each row.
	o := make([][]float64, nv)
	for i := range o {
		o[i] = make([]float64, nv)
	}
	for _, vs := range kept {
		w := 1 / float64(len(vs)-1)
		for i, a := range vs {
			for j, b := range vs {
				if i != j {
					o[index[a]][index[b]] += w
				}
			}
		}
	}
	nc := make([]float64, nv)
	var n float64
	for c := range o {
		for k := range o[c] {
			nc[c] += o[c][k]
		}
		n += nc[c]
	}

	d2 := func(c, k int) float64 {
		if c == k {
			return 0
		}
		if !ordinal {
			return 1
		}
		lo, hi := min(c, k), max(c, k)
		var sum float64
		for g := lo; g <= hi; g++ {
			sum += nc[g]
		}
		d := sum - (nc[c]+nc[k])/2
		return d * d
	}

	var do, de float64
	for c := range nv {
		for k := range nv {
			d := d2(c, k)
			do += o[c][k] * d
			de += nc[c] * nc[k] * d
		}
	}
	de /= n - 1
	if de == 0 {
		return 0, false
	}
	return 1 - do/de, true
}
