// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"
	"testing"
)

// ValidGrant knows tenant_keys and budget-limits:<a valid name>, and nothing else.
func TestValidGrant(t *testing.T) {
	for _, g := range []string{
		GrantTenantKeys,
		"budget-limits:ai-allowance",
		"budget-limits:" + strings.Repeat("a", 128),
		BudgetLimitsGrant("team.support_v2"),
	} {
		if !ValidGrant(g) {
			t.Errorf("ValidGrant(%q) = false, want true", g)
		}
	}
	for _, g := range []string{
		"",
		"budget-limits:",
		"budget-limits:Bad Name",
		"budget-limits:a,b",
		"budget-limits:" + strings.Repeat("a", 129),
		"budget-limits:-lead",
		"budget-limits",
		"bogus",
		"tenant_keys,budget-limits:a",
	} {
		if ValidGrant(g) {
			t.Errorf("ValidGrant(%q) = true, want false", g)
		}
	}
	if g := BudgetLimitsGrant("ai-allowance"); g != "budget-limits:ai-allowance" {
		t.Errorf("BudgetLimitsGrant = %q", g)
	}
}
