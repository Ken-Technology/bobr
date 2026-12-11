// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"
	"testing"
)

// ValidGrant knows tenant_keys, budget-limits:<a valid name> and rate-limits:<a valid name>, and nothing else.
func TestValidGrant(t *testing.T) {
	for _, g := range []string{
		GrantTenantKeys,
		"budget-limits:ai-allowance",
		"budget-limits:" + strings.Repeat("a", 128),
		BudgetLimitsGrant("team.support_v2"),
		"rate-limits:per-tenant",
		RateLimitsGrant("team.support_v2"),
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
		"rate-limits:",
		"rate-limits:Bad Name",
	} {
		if ValidGrant(g) {
			t.Errorf("ValidGrant(%q) = true, want false", g)
		}
	}
	if g := BudgetLimitsGrant("ai-allowance"); g != "budget-limits:ai-allowance" {
		t.Errorf("BudgetLimitsGrant = %q", g)
	}
	if g := RateLimitsGrant("per-tenant"); g != "rate-limits:per-tenant" {
		t.Errorf("RateLimitsGrant = %q", g)
	}
}

// ValidGrant knows prompts:<entry>, entry a prompt name or a prefix ending in /; PromptsGrantCovers matches an entry
// as prompts.locked does.
func TestPromptsGrant(t *testing.T) {
	for _, g := range []string{"prompts:support/", "prompts:support/tone", "prompts:agents/support/", PromptsGrant("a")} {
		if !ValidGrant(g) {
			t.Errorf("ValidGrant(%q) = false, want true", g)
		}
	}
	for _, g := range []string{"prompts:", "prompts:/", "prompts:Support/", "prompts:support//", "prompts:a/../b", "prompts:support/*", "prompts"} {
		if ValidGrant(g) {
			t.Errorf("ValidGrant(%q) = true, want false", g)
		}
	}
	if g := PromptsGrant("support/"); g != "prompts:support/" {
		t.Errorf("PromptsGrant = %q", g)
	}
	grants := []string{GrantTenantKeys, "prompts:support/", "prompts:legal/terms"}
	for _, c := range []struct {
		name string
		want bool
	}{
		{"support/tone", true},
		{"support/a/b", true},
		{"support", false},
		{"supportx/a", false},
		{"legal/terms", true},
		{"legal/terms2", false},
		{"legal/terms/x", false},
		{"billing/x", false},
	} {
		if got := PromptsGrantCovers(grants, c.name); got != c.want {
			t.Errorf("PromptsGrantCovers(%v, %q) = %v, want %v", grants, c.name, got, c.want)
		}
	}
	if PromptsGrantCovers(nil, "support/tone") || PromptsGrantCovers([]string{"budget-limits:support"}, "support") {
		t.Error("a key with no prompts grant covers no prompt")
	}
}
