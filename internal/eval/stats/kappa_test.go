// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math"
	"testing"
)

// tablePairs answers the (row, column) pairs of a count table: rows the people's choice, columns the judge's.
func tablePairs(table [][]int) [][2]int {
	var pairs [][2]int
	for i, row := range table {
		for j, n := range row {
			for range n {
				pairs = append(pairs, [2]int{i, j})
			}
		}
	}
	return pairs
}

func TestKappa(t *testing.T) {
	for _, c := range []struct {
		name     string
		table    [][]int
		weighted bool
		want     float64
	}{
		{"2x2", [][]int{{20, 5}, {10, 15}}, false, 0.4},
		{"2x2 weighted is the same", [][]int{{20, 5}, {10, 15}}, true, 0.4},
		{"3x3", [][]int{{10, 2, 0}, {3, 8, 1}, {0, 2, 4}}, false, 11.0 / 19},
		{"3x3 weighted", [][]int{{10, 2, 0}, {3, 8, 1}, {0, 2, 4}}, true, 39.0 / 59},
	} {
		got, ok := Kappa(tablePairs(c.table), len(c.table), c.weighted)
		if !ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: Kappa = %v, %v; want %v", c.name, got, ok, c.want)
		}
	}
}

func TestKappaUndefined(t *testing.T) {
	for _, c := range []struct {
		name  string
		pairs [][2]int
		k     int
	}{
		{"no pairs", nil, 2},
		{"every pair (0, 0)", [][2]int{{0, 0}, {0, 0}, {0, 0}}, 2},
		{"one choice", [][2]int{{0, 0}}, 1},
		{"an index of k", [][2]int{{0, 0}, {1, 2}}, 2},
		{"a negative index", [][2]int{{0, 0}, {-1, 1}}, 2},
	} {
		for _, weighted := range []bool{false, true} {
			if got, ok := Kappa(c.pairs, c.k, weighted); ok {
				t.Errorf("%s (weighted %v): Kappa = %v, ok; want not ok", c.name, weighted, got)
			}
		}
	}
}
