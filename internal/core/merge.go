// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// MergeSettings returns base with each field that over sets replacing it (a non-empty string or list, a MaxTokens above 0,
// a non-nil pointer). When over sets a different Model and no Vendors, the Vendors of base are dropped: a vendor
// order belongs to the model it was written for.
func MergeSettings(base, over Settings) Settings {
	if over.Model != "" {
		if over.Model != base.Model {
			base.Vendors = nil
		}
		base.Model = over.Model
	}
	if len(over.Vendors) > 0 {
		base.Vendors = over.Vendors
	}
	if over.Thinking != ThinkingUnset {
		base.Thinking = over.Thinking
	}
	if over.MaxTokens > 0 {
		base.MaxTokens = over.MaxTokens
	}
	if over.Temperature != nil {
		base.Temperature = over.Temperature
	}
	if over.Prompt != nil {
		base.Prompt = over.Prompt
	}
	if over.Cache != nil {
		base.Cache = over.Cache
	}
	if over.Capture != nil {
		base.Capture = over.Capture
	}

	// batch: a narrower level's flex setting replaces the wider one whole.
	if over.Flex != nil {
		base.Flex = over.Flex
	}

	// tenancy: a narrower level's allow-list and tenant_keys setting replace the wider one whole. Task 02 replaces the
	// privacy line with Narrow. Until then a requirement that asks for nothing never clears a wider one, and any
	// requirement left is refused by the privacy step's stub.
	if p := over.Privacy; p != nil && (p.ZDR || p.NoTraining || len(p.Regions) > 0) {
		base.Privacy = over.Privacy
	}
	if over.Picks != nil {
		base.Picks = over.Picks
	}
	if over.TenantKeys != "" {
		base.TenantKeys = over.TenantKeys
	}
	return base
}
