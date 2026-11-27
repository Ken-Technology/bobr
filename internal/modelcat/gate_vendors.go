// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Gate 55: every vendor order that applies to the family names only vendors of the route the family would move
// to. Gate 50 checks that each such vendor lists the candidate; this checks the route itself, as the store does:
// the project's own model for the candidate, which gate 60 uses as it is, may leave out a vendor that lists it.
// The store refuses a family write that breaks a vendor order, so the planner holds instead of writing, and a
// manual move is refused here, before gate 60 builds a model for it.

func init() {
	registerGate(55, "vendors", gateVendors)
}

// gateVendors holds a candidate whose route lacks a vendor that a vendor order on the family names.
func gateVendors(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) verdict {
	model, route := vendorsRoute(p, m)
	for _, u := range capabilityUsers(p.Snap, p.Name, capabilityOverrideNames(ctx, s, p)) {
		for _, v := range u.Vendors {
			if _, err := core.EffectiveRoute(model, route, []string{v}); err != nil {
				return verdict{Kind: "hold", Reason: fmt.Sprintf("%s vendor order names %s, which %s's route lacks",
					capabilityPossessive(u.Label), v, model)}
			}
		}
	}
	return passVerdict
}

// vendorsRoute is the model the family would move to for m and its route: the project's model for m, which gate 60
// uses as it is, else the model gate 60 would build, the current model's route with only the vendors that list m.
func vendorsRoute(p *famPlan, m core.CatalogModel) (string, []core.Tier) {
	if name := manualModelFor(p.Snap, m.ID); name != "" {
		return name, p.Snap.Models[name].Route
	}
	listed := firstListings(p.Listed[m.ID])
	var route []core.Tier
	for _, tier := range p.FromSpec.Route {
		var t core.Tier
		for _, rv := range tier.Vendors {
			if _, ok := listed[rv.Vendor]; ok {
				t.Vendors = append(t.Vendors, rv)
			}
		}
		if len(t.Vendors) > 0 {
			route = append(route, t)
		}
	}
	return m.Name, route
}
