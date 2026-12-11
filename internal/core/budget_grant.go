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

// GrantRateLimitsPrefix starts the grant that lets a key below admin set one rate limit's bucket_limits.
const GrantRateLimitsPrefix = "rate-limits:"

// RateLimitsGrant is the grant for one rate limit: "rate-limits:" + name.
func RateLimitsGrant(name string) string {
	return GrantRateLimitsPrefix + name
}

// ValidGrant reports whether g is a grant bobr knows: GrantTenantKeys, or GrantBudgetLimitsPrefix or
// GrantRateLimitsPrefix followed by a ValidName.
func ValidGrant(g string) bool {
	if g == GrantTenantKeys {
		return true
	}
	if budget, ok := strings.CutPrefix(g, GrantBudgetLimitsPrefix); ok {
		return ValidName(budget)
	}
	name, ok := strings.CutPrefix(g, GrantRateLimitsPrefix)
	return ok && ValidName(name)
}
