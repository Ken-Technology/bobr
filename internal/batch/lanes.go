// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The lane resolver: the resolver wrapper that gives a flex or batch call its lane's route, and a batch row's
// call its planned target first and never a target that failed the row.

// routeHint is where one batch row's call goes: the planned vendor first, and never an excluded target.
type routeHint struct {
	first    string   // a vendor name; "" moves none
	excluded []string // targets as core.TargetKey.String(): "vendor@lane"
}

type hintKey struct{}

// WithRouteHint marks ctx so that the lane resolver puts the vendor first first in the route it resolves, in a
// tier of its own, and drops every entry whose target (vendor@lane) is in excluded.
func WithRouteHint(ctx context.Context, first string, excluded []string) context.Context {
	return context.WithValue(ctx, hintKey{}, routeHint{first: first, excluded: slices.Clone(excluded)})
}

// hintFrom is the route hint ctx carries; false when it carries none.
func hintFrom(ctx context.Context) (routeHint, bool) {
	h, ok := ctx.Value(hintKey{}).(routeHint)
	return h, ok
}

// LaneResolver resolves the lane a call asks for. It calls Next, never registry.ResolveFrom, so it sees the model
// and the privacy requirement every wrapper inside it decided.
//
// Flex or batch: a config with a privacy requirement is refused, and on batch so is a config whose every entry runs
// on a tenant's own key (LaneAllowed); on flex so is a config with any entry on a tenant's own key (tenancy put it
// there; the flex and batch entries run on the operator's key, so a tenant key's exclusive or required rule would
// be bypassed and the operator would pay); all with kind privacy, which a flex-first call continues on sync. Else
// Model.Route is the lane's route of the snapshot's model, Lane the lane, and ConfigHash recomputed. Vendors keeps
// the sync endpoints Next built, so an SDK's gateway-down fallback never calls a flex or batch entry. Sync: Next's
// result as it is, unless ctx carries a route hint, which reorders the route Next returned (so tenancy's filter and
// tenant keys stay) and sets Lane to sync.
type LaneResolver struct{ Next core.Resolver }

func (l LaneResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := l.Next.Resolve(ctx, snap, in)
	if err != nil {
		return nil, err
	}
	h, hinted := hintFrom(ctx)
	lane := in.Lane
	switch lane {
	case core.LaneFlex, core.LaneBatch:
		if err := LaneAllowed(res, lane); err != nil {
			return nil, err
		}
		if lane == core.LaneFlex && onTenantKey(res.Model.Route) {
			return nil, &core.VendorError{Kind: core.ErrPrivacy, Message: msgFlexTenantKey}
		}
		route := LaneRoute(snap.Models[res.ModelName].Route, res.Settings.Vendors, lane)
		if len(route) == 0 {
			return nil, core.Errorf(core.ErrInvalid, "model %s has no %s entry", res.ModelName, lane)
		}
		if hinted {
			if route = reorder(route, h); len(route) == 0 {
				return nil, core.Errorf(core.ErrInvalid, "no target left for this row")
			}
		}
		return withRoute(snap, res, route, lane), nil
	}
	if !hinted {
		return res, nil
	}
	route := reorder(res.Model.Route, h)
	if len(route) == 0 {
		return nil, core.Errorf(core.ErrInvalid, "no target left for this row")
	}
	return withRoute(snap, res, route, core.LaneSync), nil
}

// msgFlexTenantKey is the lane resolver's refusal of flex to a call that runs on a tenant's own key.
const msgFlexTenantKey = "lane flex runs on the operator's key: a call on a tenant's own key runs on sync only"

// onTenantKey reports whether any entry of route runs on a tenant's own key.
func onTenantKey(route []core.Tier) bool {
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if rv.Credential != "" {
				return true
			}
		}
	}
	return false
}

// Unwrap is the resolver the lane resolver wraps.
func (l LaneResolver) Unwrap() core.Resolver { return l.Next }

// withRoute is a copy of res with route, lane and the config hash of the result (registry.CallConfigHash, so a
// tenant key's id on a sync row's route never splits it).
func withRoute(snap *core.Snapshot, res *core.Resolved, route []core.Tier, lane string) *core.Resolved {
	out := *res
	out.Model.Route, out.Lane = route, lane
	out.ConfigHash = registry.CallConfigHash(&out, snap.Models[res.ModelName].Route)
	return &out
}

// reorder is route with every entry whose target is in h.excluded dropped, the first entry of vendor h.first in
// a tier of its own at the front, the other tiers in their order without it, and empty tiers dropped. It builds
// new slices and never writes into route's.
func reorder(route []core.Tier, h routeHint) []core.Tier {
	var front, rest []core.Tier
	for _, tier := range route {
		var kept []core.RouteVendor
		for _, rv := range tier.Vendors {
			k := core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: rv.LaneOf()}
			switch {
			case slices.Contains(h.excluded, k.String()):
			case front == nil && h.first != "" && rv.Vendor == h.first:
				front = []core.Tier{{Vendors: []core.RouteVendor{rv}}}
			default:
				kept = append(kept, rv)
			}
		}
		if len(kept) > 0 {
			rest = append(rest, core.Tier{Vendors: kept})
		}
	}
	return append(front, rest...)
}
