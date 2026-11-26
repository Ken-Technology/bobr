// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math"
	"testing"
)

// TestAlphaReference checks the published four-coder example of Krippendorff ("Computing
// Krippendorff's Alpha-Reliability", 2011): 12 units, one per column, blanks missing. It proves the
// metrics and the handling of missing values.
func TestAlphaReference(t *testing.T) {
	nan := math.NaN()
	units := [][]float64{
		{1, 1, nan, 1}, {2, 2, 3, 2}, {3, 3, 3, 3}, {3, 3, 3, 3}, {2, 2, 2, 2}, {1, 2, 3, 4},
		{4, 4, 4, 4}, {1, 1, 2, 1}, {2, 2, 2, 2}, {nan, 5, 5, 5}, {nan, nan, 1, 1}, {nan, 3, nan, nan},
	}
	for _, tc := range []struct {
		ordinal bool
		want    float64
	}{{false, 0.7434}, {true, 0.8154}} {
		got, ok := Alpha(units, tc.ordinal)
		if !ok || math.Abs(got-tc.want) > 0.0001 {
			t.Errorf("ordinal %v: alpha %v (ok %v), want %v", tc.ordinal, got, ok, tc.want)
		}
	}
}

func TestAlphaUndefined(t *testing.T) {
	nan := math.NaN()
	for name, units := range map[string][][]float64{
		"every value the same":    {{1, 1, 1}, {1, 1}, {1, nan, 1}},
		"no unit with two values": {{1, nan}, {nan, 2}, {3}},
		"no units":                nil,
	} {
		for _, ordinal := range []bool{false, true} {
			if got, ok := Alpha(units, ordinal); ok {
				t.Errorf("%s, ordinal %v: alpha %v with ok, want undefined", name, ordinal, got)
			}
		}
	}
}

// TestAlphaPanelCase is the panel test's answers in score_judge_test.go: three members over four items.
func TestAlphaPanelCase(t *testing.T) {
	got, ok := Alpha([][]float64{{1, 1, 0}, {1, 0, 0}, {1, 1, 1}, {1, 1, 0}}, false)
	if !ok || math.Abs(got-(-0.03125)) > 1e-9 {
		t.Fatalf("alpha %v (ok %v), want -0.03125", got, ok)
	}
}
