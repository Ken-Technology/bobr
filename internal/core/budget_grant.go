// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "strings"

// GrantBudgetLimitsPrefix starts the grant that lets a key below admin set one budget's bucket_limits.
const GrantBudgetLimitsPrefix = "budget-limits:"

// BudgetLimitsGrant is the grant for one budget: "budget-limits:" + budget.
func BudgetLimitsGrant(budget string) string {
	return GrantBudgetLimitsPrefix + budget
}

// ValidGrant reports whether g is a grant bobr knows: GrantTenantKeys, or GrantBudgetLimitsPrefix
// followed by a ValidName.
func ValidGrant(g string) bool {
	if g == GrantTenantKeys {
		return true
	}
	budget, ok := strings.CutPrefix(g, GrantBudgetLimitsPrefix)
	return ok && ValidName(budget)
}
