// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evalgate

import (
	"math"
	"testing"
)

// TestMoreCasesCap: an estimate of exactly maxNeedMore more cases is kept and one past it is not; a reading with no gap
// gives no estimate but is not past the cap; an interval that is not a number, or is infinite, gives none.
func TestMoreCasesCap(t *testing.T) {
	for _, tc := range []struct {
		name   string
		n      int
		h, gap float64
		more   int
		ok     bool
	}{
		{"at the cap", 125000, 3, 1, maxNeedMore, true}, // 125000 * 9 - 125000
		{"past the cap", 125001, 3, 1, 0, false},        // 1000008
		{"no gap", 6, 0.2, 0, 0, true},
		{"not a number", 6, math.NaN(), 0.1, 0, false},
		{"infinite", 6, math.Inf(1), 0.1, 0, false},
	} {
		if more, ok := moreCases(tc.n, tc.h, tc.gap); more != tc.more || ok != tc.ok {
			t.Errorf("%s: moreCases(%d, %v, %v) = %d, %v; want %d, %v", tc.name, tc.n, tc.h, tc.gap, more, ok, tc.more, tc.ok)
		}
	}
}
