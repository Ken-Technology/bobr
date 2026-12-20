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

// GrantPromptsPrefix starts the grant that lets a key below admin write the prompts one entry covers, locked ones
// included: new versions and label moves, never a delete, a prune, a revert or a forced push.
const GrantPromptsPrefix = "prompts:"

// PromptsGrant is the grant for the prompts entry covers: "prompts:" + entry, where entry is a prompt name or a
// prefix ending in "/" (ValidPromptEntry).
func PromptsGrant(entry string) string {
	return GrantPromptsPrefix + entry
}

// PromptsGrantCovers reports whether grants hold a prompts grant whose entry covers prompt name
// (PromptEntryMatches).
func PromptsGrantCovers(grants []string, name string) bool {
	for _, g := range grants {
		if entry, ok := strings.CutPrefix(g, GrantPromptsPrefix); ok && PromptEntryMatches(entry, name) {
			return true
		}
	}
	return false
}

// MaxGrantLen is the length of the longest grant ValidGrant takes: a prompts grant whose entry is a prompt name of
// MaxPromptNameLen followed by "/", 265. The other kinds are shorter: GrantTenantKeys, GrantTenantData, and
// GrantBudgetLimitsPrefix or GrantRateLimitsPrefix followed by a name of at most 128.
const MaxGrantLen = len(GrantPromptsPrefix) + MaxPromptNameLen + len("/")

// ValidGrant reports whether g is a grant bobr knows: GrantTenantKeys, GrantTenantData, GrantBudgetLimitsPrefix or
// GrantRateLimitsPrefix followed by a ValidName, or GrantPromptsPrefix followed by a ValidPromptEntry.
func ValidGrant(g string) bool {
	if g == GrantTenantKeys || g == GrantTenantData {
		return true
	}
	if budget, ok := strings.CutPrefix(g, GrantBudgetLimitsPrefix); ok {
		return ValidName(budget)
	}
	if entry, ok := strings.CutPrefix(g, GrantPromptsPrefix); ok {
		return ValidPromptEntry(entry)
	}
	name, ok := strings.CutPrefix(g, GrantRateLimitsPrefix)
	return ok && ValidName(name)
}
