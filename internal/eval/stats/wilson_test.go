// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"math"
	"testing"
)

func TestWilson(t *testing.T) {
	lo, hi := Wilson(31, 33)
	if math.Abs(lo-0.8039) > 1e-4 || math.Abs(hi-0.9832) > 1e-4 {
		t.Errorf("Wilson(31, 33) = [%.4f, %.4f], want [0.8039, 0.9832]", lo, hi)
	}
	for _, k := range []int{0, 10} {
		lo, hi := Wilson(k, 10)
		if lo < 0 || hi > 1 || lo > hi {
			t.Errorf("Wilson(%d, 10) = [%v, %v], want an interval inside [0, 1]", k, lo, hi)
		}
		if k == 0 && lo != 0 {
			t.Errorf("Wilson(0, 10) starts at %v, want 0 inside", lo)
		}
		if k == 10 && hi != 1 {
			t.Errorf("Wilson(10, 10) ends at %v, want 1 inside", hi)
		}
	}
	if lo, hi := Wilson(0, 0); lo != 0 || hi != 1 {
		t.Errorf("Wilson(0, 0) = (%v, %v), want (0, 1)", lo, hi)
	}
}
