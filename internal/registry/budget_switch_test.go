// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// TestConfigHashLeavesOutBudgetSwitch checks that a budget switch, like an experiment, is a label: two configs
// that differ only in it have one hash, and hashing does not clear it on the config it was given.
func TestConfigHashLeavesOutBudgetSwitch(t *testing.T) {
	base := core.Resolved{Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat,
		ModelName: "small-2", ModelVersion: 1}
	switched := base
	switched.BudgetSwitch = &core.BudgetSwitch{From: "small-1", To: "small-2", Budgets: []string{"support-monthly"}}
	if a, b := registry.ConfigHash(&base), registry.ConfigHash(&switched); a != b || a == "" {
		t.Errorf("hashes %q and %q, want one non-empty hash", a, b)
	}
	if switched.BudgetSwitch == nil {
		t.Error("ConfigHash cleared BudgetSwitch on the config it was given")
	}
	other := base
	other.ModelName = "small-1"
	if registry.ConfigHash(&base) == registry.ConfigHash(&other) {
		t.Error("two configs with different models have one hash")
	}
}
