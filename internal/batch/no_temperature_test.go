// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A vendor batch line follows the same rule as a live call: the lane's entry decides, else the model.
func TestVendorTargetNoTemperature(t *testing.T) {
	no := false
	snap := &core.Snapshot{
		Vendors: map[string]core.VendorSpec{"vendor-a": {Adapter: "openai"}},
		Models: map[string]core.ModelSpec{"m": {Capabilities: core.Capabilities{NoTemperature: true}, Route: []core.Tier{{Vendors: []core.RouteVendor{
			{Vendor: "vendor-a", VendorModel: "m-a", Lane: core.LaneBatch},
			{Vendor: "vendor-a", VendorModel: "m-a", Lane: core.LaneFlex, NoTemperature: &no},
		}}}}},
	}
	for lane, want := range map[string]bool{core.LaneBatch: true, core.LaneFlex: false} {
		tg, err := vendorTarget(&Tick{}, snap, core.BatchChunk{Model: "m", Vendor: "vendor-a", VendorModel: "m-a", Lane: lane})
		if err != nil {
			t.Fatal(err)
		}
		if tg.NoTemperature != want {
			t.Errorf("lane %s: NoTemperature %v, want %v", lane, tg.NoTemperature, want)
		}
	}
}
