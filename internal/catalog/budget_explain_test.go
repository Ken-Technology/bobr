// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import "testing"

func TestBudgetNumber(t *testing.T) {
	for f, want := range map[float64]string{
		0: "0", 4: "4", 0.8: "0.8", 0.00013199999999999998: "0.000132", 12345678.123456789: "12345678.123456789",
		-1.1e-8: "-0.000000011", -1e-12: "0", 1e-12: "0", 999.5: "999.5",
	} {
		if got := budgetNumber(f); got != want {
			t.Errorf("budgetNumber(%v) = %q, want %q", f, got, want)
		}
	}
}
