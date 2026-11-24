// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple_test

import (
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// TargetFor fills the adapters' fields: the vendor's whole spec, the merged dialect, the bridge type, and the
// thinking budgets of the route vendor's capabilities when set, else the model's.
func TestAdaptersTargetFor(t *testing.T) {
	vendor := core.VendorSpec{Adapter: "openai", BaseURL: "https://host.example.com/v1", KeyRef: "fake-q",
		Auth: core.AuthHeader, Region: "r-1", Query: map[string]string{"v": "1"},
		Dialect: &core.Dialect{Thinking: core.DialectEnableThinking}}
	modelBudgets := map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingHigh: 8192}
	snap := &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-q": vendor},
		Models: map[string]core.ModelSpec{"judge-1": {Types: []core.OperationType{core.TypeChat},
			Capabilities: core.Capabilities{ThinkingBudgets: modelBudgets}}},
	}
	rv := core.RouteVendor{Vendor: "fake-q", Dialect: &core.Dialect{StreamUsage: core.DialectNone}, Via: core.TypeChat}

	got, err := simple.TargetFor(snap, "judge-1", 0, rv)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.Dialect{Thinking: core.DialectEnableThinking, StreamUsage: core.DialectNone}); got.Dialect != want {
		t.Errorf("Dialect = %+v, want %+v", got.Dialect, want)
	}
	if got.Via != core.TypeChat {
		t.Errorf("Via = %q", got.Via)
	}
	if !reflect.DeepEqual(got.ThinkingBudgets, modelBudgets) {
		t.Errorf("ThinkingBudgets = %v, want the model's %v", got.ThinkingBudgets, modelBudgets)
	}
	if !reflect.DeepEqual(got.VendorSpec, vendor) {
		t.Errorf("VendorSpec = %+v, want %+v", got.VendorSpec, vendor)
	}

	// The route vendor's capabilities win whole when set, even with no budgets.
	rvBudgets := map[core.ThinkingLevel]int{core.ThinkingMedium: 2048}
	rv.Capabilities = &core.Capabilities{ThinkingBudgets: rvBudgets}
	if got, _ := simple.TargetFor(snap, "judge-1", 0, rv); !reflect.DeepEqual(got.ThinkingBudgets, rvBudgets) {
		t.Errorf("route vendor budgets: %v", got.ThinkingBudgets)
	}
	rv.Capabilities = &core.Capabilities{}
	if got, _ := simple.TargetFor(snap, "judge-1", 0, rv); got.ThinkingBudgets != nil {
		t.Errorf("route vendor capabilities with no budgets: %v, want none", got.ThinkingBudgets)
	}
}
