// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

// TestMergeSettingsPrivacy: privacy narrows at each level instead of being replaced, so an override cannot drop an
// operation's zdr; the allow-list and tenant_keys are replaced when set and kept when not.
func TestMergeSettingsPrivacy(t *testing.T) {
	op := Settings{Model: "small-1", Privacy: &PrivacyNeed{ZDR: true}}
	got := MergeSettings(op, Settings{Privacy: &PrivacyNeed{Regions: []string{"eu"}}})
	if got.Privacy.String() != "zdr, region=eu" {
		t.Errorf("an operation's zdr with an override's eu: %q", got.Privacy.String())
	}
	if got := MergeSettings(op, Settings{Privacy: &PrivacyNeed{NoTraining: true}}); got.Privacy.String() != "zdr, no-training" {
		t.Errorf("an override dropped zdr: %q", got.Privacy.String())
	}
	if got := MergeSettings(op, Settings{Privacy: &PrivacyNeed{}}); got.Privacy.String() != "zdr" {
		t.Errorf("an override with privacy {}: %q", got.Privacy.String())
	}
	if got := MergeSettings(op, Settings{MaxTokens: 5}); got.Privacy.String() != "zdr" {
		t.Errorf("an override with no privacy: %q", got.Privacy.String())
	}
	if got := MergeSettings(Settings{}, Settings{Privacy: &PrivacyNeed{}}); got.Privacy != nil {
		t.Errorf("privacy {} over none: %+v", got.Privacy)
	}
	eu := MergeSettings(Settings{Privacy: &PrivacyNeed{Regions: []string{"eu"}}}, Settings{Privacy: &PrivacyNeed{Regions: []string{"us"}}})
	if eu.Privacy.String() != "region=none" {
		t.Errorf("eu then us: %q, want region=none", eu.Privacy.String())
	}
	if op.Privacy.String() != "zdr" {
		t.Errorf("the merge changed its base: %q", op.Privacy.String())
	}

	picks := &PickPolicy{Models: []PickModel{{Model: "alt-1"}}}
	base := Settings{Picks: picks, TenantKeys: TenantKeysRequired}
	if got := MergeSettings(base, Settings{Model: "m"}); got.Picks != picks || got.TenantKeys != TenantKeysRequired {
		t.Errorf("unset picks and tenant_keys were not kept: %+v", got)
	}
	none := &PickPolicy{Models: []PickModel{}}
	if got := MergeSettings(base, Settings{Picks: none, TenantKeys: TenantKeysOff}); got.Picks != none || got.TenantKeys != TenantKeysOff {
		t.Errorf("set picks and tenant_keys were not replaced: %+v", got)
	}
}
