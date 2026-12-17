// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"
	"testing"
)

// ValidGrant knows tenant_keys, tenant_data, budget-limits:<a valid name> and rate-limits:<a valid name>, and nothing else.
func TestValidGrant(t *testing.T) {
	for _, g := range []string{
		GrantTenantKeys,
		GrantTenantData,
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
		"tenant_data:acme",
		"tenant-data",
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

// MaxGrantLen is 265, the longest grant of any kind: a prompts grant whose entry is a prompt name of 256 and "/". The
// longest grant of each kind is valid and fits it, and one byte more is refused.
func TestMaxGrantLen(t *testing.T) {
	if MaxGrantLen != 265 {
		t.Errorf("MaxGrantLen = %d, want 265", MaxGrantLen)
	}
	name := strings.Repeat("a", 128) + "/" + strings.Repeat("b", 127) // a prompt name of MaxPromptNameLen, 256
	longest := map[string]string{
		"tenant_keys":   GrantTenantKeys,
		"budget-limits": BudgetLimitsGrant(strings.Repeat("a", 128)),
		"rate-limits":   RateLimitsGrant(strings.Repeat("a", 128)),
		"prompts":       PromptsGrant(name + "/"),
	}
	for kind, g := range longest {
		if !ValidGrant(g) || len(g) > MaxGrantLen {
			t.Errorf("the longest %s grant: valid %v, %d bytes; want valid within %d", kind, ValidGrant(g), len(g), MaxGrantLen)
		}
	}
	if g := longest["prompts"]; len(g) != MaxGrantLen {
		t.Errorf("the longest prompts grant is %d bytes, want MaxGrantLen", len(g))
	}
	for kind, g := range map[string]string{
		"budget-limits": BudgetLimitsGrant(strings.Repeat("a", 129)),
		"rate-limits":   RateLimitsGrant(strings.Repeat("a", 129)),
		"prompts name":  PromptsGrant(name + "b"),
		"prompts":       PromptsGrant(name + "b/"),
	} {
		if ValidGrant(g) {
			t.Errorf("a %s grant one byte too long (%d bytes) is valid", kind, len(g))
		}
	}
}
