// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestThinkingSent: the level a side is sent is the asked one mapped by the first route entry, whose own reasoning
// and capabilities win unless the candidate's settings set thinking; an empty route maps by the model's own.
func TestThinkingSent(t *testing.T) {
	lowHigh := core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}}
	onlyMax := &core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingMax}}
	route := func(rv core.RouteVendor) []core.Tier {
		return []core.Tier{{Vendors: []core.RouteVendor{rv, {Vendor: "fake-b"}}}, {Vendors: []core.RouteVendor{{Vendor: "fake-c"}}}}
	}
	for _, c := range []struct {
		name     string
		asked    core.ThinkingLevel
		route    []core.Tier
		override *core.Settings
		want     core.ThinkingLevel
	}{
		{"nothing asked", core.ThinkingUnset, route(core.RouteVendor{Vendor: "fake-a"}), nil, core.ThinkingUnset},
		{"model caps round up", core.ThinkingMedium, route(core.RouteVendor{Vendor: "fake-a"}), nil, core.ThinkingHigh},
		{"empty route", core.ThinkingMedium, nil, nil, core.ThinkingHigh},
		{"entry caps", core.ThinkingLow, route(core.RouteVendor{Vendor: "fake-a", Capabilities: onlyMax}), nil, core.ThinkingMax},
		{"entry reasoning", core.ThinkingHigh, route(core.RouteVendor{Vendor: "fake-a", Reasoning: core.ThinkingLow}), nil, core.ThinkingLow},
		{"candidate wins over entry reasoning", core.ThinkingHigh, route(core.RouteVendor{Vendor: "fake-a", Reasoning: core.ThinkingLow}),
			&core.Settings{Thinking: core.ThinkingHigh}, core.ThinkingHigh},
	} {
		rs := &core.Resolved{Settings: core.Settings{Thinking: c.asked}, Model: core.ModelSpec{Capabilities: lowHigh, Route: c.route}}
		if got := thinkingSent(rs, c.override); got != c.want {
			t.Errorf("%s: sent %q, want %q", c.name, got, c.want)
		}
	}
}

// TestRouteVendors: the vendors of a route, first tier first, each once.
func TestRouteVendors(t *testing.T) {
	route := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b"}, {Vendor: "fake-a"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a"}, {Vendor: "fake-c"}}},
	}
	if got := routeVendors(route); !slices.Equal(got, []string{"fake-b", "fake-a", "fake-c"}) {
		t.Fatalf("vendors %v", got)
	}
	if got := routeVendors(nil); got != nil {
		t.Fatalf("vendors of no route %v, want none", got)
	}
}
