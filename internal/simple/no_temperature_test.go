// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// no_temperature on the entry wins; unset, the entry's capabilities when set, else the model's.
func TestTargetForNoTemperature(t *testing.T) {
	yes, no := true, false
	snap := &core.Snapshot{Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-q": {Adapter: "openai"}},
		Models: map[string]core.ModelSpec{"m": {Types: []core.OperationType{core.TypeChat},
			Capabilities: core.Capabilities{NoTemperature: true}}}}
	for _, c := range []struct {
		name string
		rv   core.RouteVendor
		want bool
	}{
		{"the model's", core.RouteVendor{Vendor: "fake-q"}, true},
		{"the entry's capabilities", core.RouteVendor{Vendor: "fake-q", Capabilities: &core.Capabilities{}}, false},
		{"no_temperature false over the model", core.RouteVendor{Vendor: "fake-q", NoTemperature: &no}, false},
		{"no_temperature true over the capabilities", core.RouteVendor{Vendor: "fake-q", Capabilities: &core.Capabilities{}, NoTemperature: &yes}, true},
	} {
		got, err := simple.TargetFor(snap, "m", 0, c.rv)
		if err != nil {
			t.Fatal(err)
		}
		if got.NoTemperature != c.want {
			t.Errorf("%s: NoTemperature %v, want %v", c.name, got.NoTemperature, c.want)
		}
	}
}
