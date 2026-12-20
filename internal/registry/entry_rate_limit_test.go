// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// entryLimitResolved is a resolved chat call on a route of two tiers, the first entry with max_input_tokens, the
// second with rateLimit as its rate_limit ("" for none).
func entryLimitResolved(rateLimit string) core.Resolved {
	maxIn := 2400
	res := core.Resolved{Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat,
		ModelName: "small-1", ModelVersion: 3}
	res.Model.Types = []core.OperationType{core.TypeChat}
	res.Model.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1", MaxInputTokens: &maxIn, TimeoutMS: 20000}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1", RateLimit: rateLimit}}},
	}
	return res
}

// TestConfigHashEntryRateLimit: a route entry with no rate_limit hashes as it did before the field existed (the
// hash below was taken before it was added), and one that names a rate limit hashes differently.
func TestConfigHashEntryRateLimit(t *testing.T) {
	plain := entryLimitResolved("")
	const before = "33ea68e7814452c9"
	if got := registry.ConfigHash(&plain); got != before {
		t.Errorf("hash with no rate_limit %q, want %q, as before the field", got, before)
	}
	limited := entryLimitResolved("per-tenant")
	if registry.ConfigHash(&limited) == before {
		t.Error("an entry that names a rate limit hashes as one that names none")
	}
}
