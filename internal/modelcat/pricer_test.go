// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// pricerFake answers a fixed cost and source, and records what it was asked.
type pricerFake struct {
	cost  float64
	src   core.CostSource
	calls int
}

func (f *pricerFake) Cost(core.ModelSpec, core.RouteVendor, core.Usage) (float64, core.CostSource) {
	f.calls++
	return f.cost, f.src
}

func TestPricerCarriedIsEstimate(t *testing.T) {
	carried := core.Price{Input: 3, Output: 12, Source: "carried"}
	catalog := core.Price{Input: 3, Output: 12, Source: "catalog", SourceURL: "https://example.com/demo-prices"}
	usage := core.Usage{InputTokens: 12, OutputTokens: 10}
	for _, c := range []struct {
		name  string
		model core.ModelSpec
		rv    core.RouteVendor
		inner core.CostSource
		want  core.CostSource
	}{
		{"a carried route vendor price", core.ModelSpec{Price: catalog}, core.RouteVendor{Vendor: "fake-a", Price: &carried},
			core.CostPriceTable, core.CostEstimate},
		{"a carried model price, no route vendor price", core.ModelSpec{Price: carried}, core.RouteVendor{Vendor: "fake-a"},
			core.CostPriceTable, core.CostEstimate},
		{"a catalog price", core.ModelSpec{Price: catalog}, core.RouteVendor{Vendor: "fake-a"},
			core.CostPriceTable, core.CostPriceTable},
		{"a catalog route vendor price over a carried model price", core.ModelSpec{Price: carried},
			core.RouteVendor{Vendor: "fake-a", Price: &catalog}, core.CostPriceTable, core.CostPriceTable},
		{"a manual price", core.ModelSpec{Price: core.Price{Input: 1, Source: "manual"}}, core.RouteVendor{Vendor: "fake-a"},
			core.CostPriceTable, core.CostPriceTable},
		{"a carried price the vendor reported a cost for", core.ModelSpec{Price: carried}, core.RouteVendor{Vendor: "fake-a"},
			core.CostVendorReported, core.CostVendorReported},
		{"a carried price the inner pricer called an estimate", core.ModelSpec{Price: carried}, core.RouteVendor{Vendor: "fake-a"},
			core.CostEstimate, core.CostEstimate},
		{"a carried price with no cost", core.ModelSpec{Price: carried}, core.RouteVendor{Vendor: "fake-a"},
			core.CostNone, core.CostNone},
		{"a carried price on a subscription", core.ModelSpec{Price: carried}, core.RouteVendor{Vendor: "fake-a"},
			core.CostSubscription, core.CostSubscription},
	} {
		inner := &pricerFake{cost: 0.000156, src: c.inner}
		cost, src := Pricer{Inner: inner}.Cost(c.model, c.rv, usage)
		if cost != 0.000156 || src != c.want || inner.calls != 1 {
			t.Errorf("%s: %v %s after %d inner calls, want 0.000156 %s after 1", c.name, cost, src, inner.calls, c.want)
		}
	}
}
