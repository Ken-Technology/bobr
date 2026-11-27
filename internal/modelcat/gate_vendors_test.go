// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// vendorsOrdered is family swift's capabilityPlan with operation support.reply on the family ordering fake-b, both
// fake-a and fake-b listing acme/swift-4, and, when route is not nil, the project's own model swift-4 for acme/swift-4
// on that route.
func vendorsOrdered(route []core.Tier) func(cs *capabilityStore) {
	return func(cs *capabilityStore) {
		cs.snap.Operations = map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift", Vendors: []string{"fake-b"}}},
		}
		cs.listings = append(cs.listings, listing("fake-b", "swift-4", "acme/swift-4"))
		if route != nil {
			own := capabilitySwift3()
			own.Catalog, own.Route = "acme/swift-4", route
			cs.snap.Models["swift-4"] = own
		}
	}
}

func vendorsTier(vendor, lane string) core.Tier {
	return core.Tier{Vendors: []core.RouteVendor{{Vendor: vendor, VendorModel: "swift-4", Lane: lane}}}
}

func TestVendorsGate(t *testing.T) {
	held := verdict{Kind: "hold", Reason: "operation support.reply's vendor order names fake-b, which swift-4's route lacks"}
	for _, c := range []struct {
		name   string
		change func(cs *capabilityStore)
		want   verdict
	}{
		{"the project's model lacks the vendor", vendorsOrdered([]core.Tier{vendorsTier("fake-a", "")}), held},
		{"the project's model has it", vendorsOrdered([]core.Tier{vendorsTier("fake-a", ""), vendorsTier("fake-b", "")}), passVerdict},
		{"the project's model has it on the batch lane only",
			vendorsOrdered([]core.Tier{vendorsTier("fake-a", ""), vendorsTier("fake-b", "batch")}), held},
		{"the model the build would write", vendorsOrdered(nil), passVerdict},
		{"the build would leave out a vendor that does not list it", func(cs *capabilityStore) {
			vendorsOrdered(nil)(cs)
			cs.listings = cs.listings[:1]
		}, held},
		{"an operation that pins a model", func(cs *capabilityStore) {
			vendorsOrdered([]core.Tier{vendorsTier("fake-a", "")})(cs)
			cs.snap.Operations["support.reply"] = core.OperationSpec{Group: "support", Type: core.TypeChat,
				Settings: core.Settings{Model: "swift-3", Vendors: []string{"fake-b"}}}
		}, passVerdict},
		{"no vendor order", func(cs *capabilityStore) {
			vendorsOrdered([]core.Tier{vendorsTier("fake-a", "")})(cs)
			cs.snap.Operations["support.reply"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift"}}
		}, passVerdict},
	} {
		s, _, p := capabilityPlan(t, capabilityAll, c.change)
		if v := gateVendors(context.Background(), s, p, capabilitySwift4()); v != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
	}
}

// TestVendorsGateHolds: the planner holds a family whose move would break a vendor order before gate 60 builds or
// moves anything, with one hold item and one family.held notice; a manual move is refused, not only warned about.
func TestVendorsGateHolds(t *testing.T) {
	onlyGates(t, func(order int) bool { return order < gateFrom })
	var chosen []string
	gates = append(gates, gate{gateFrom, "chosen", func(_ context.Context, _ *Service, _ *famPlan, m core.CatalogModel) verdict {
		chosen = append(chosen, m.ID)
		return verdict{Kind: "later"}
	}})
	s, cs, p := capabilityPlan(t, capabilityAll, vendorsOrdered([]core.Tier{vendorsTier("fake-a", "")}))
	if err := s.planFamily(context.Background(), p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	if len(chosen) != 0 || len(cs.puts) != 0 {
		t.Errorf("the planner went on to gate 60 with %v, writes %d", chosen, len(cs.puts))
	}
	if len(cs.reviews) != 1 || cs.reviews[0].Kind != "hold" || len(cs.notices) != 1 || cs.notices[0].Type != "family.held" {
		t.Errorf("review items %+v, notices %+v; want one hold and one family.held", cs.reviews, cs.notices)
	}

	p.Manual = true
	want := verdict{Kind: "hold", Reason: "operation support.reply's vendor order names fake-b, which swift-4's route lacks"}
	if v := s.selectMember(context.Background(), p, capabilitySwift4()); v != want {
		t.Errorf("manual: %+v, want %+v", v, want)
	}
}
