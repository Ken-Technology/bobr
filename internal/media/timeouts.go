// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"context"
	"maps"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TimeoutDefaults wraps a resolver. For an image call it returns a copy of the resolved config in which
// each route vendor that sets no action for timeout stops the call on a timeout: an image vendor that
// timed out may still be generating and billing, so bobr does not send the call to another vendor. A route
// vendor's own action for timeout wins. Other types, and errors, pass through as they are. It calls next,
// never registry.ResolveFrom, so it sees what every wrapper inside it decided.
func TimeoutDefaults(next core.Resolver) core.Resolver {
	return timeoutDefaults{next: next}
}

type timeoutDefaults struct{ next core.Resolver }

// Unwrap is the resolver it wraps.
func (r timeoutDefaults) Unwrap() core.Resolver { return r.next }

func (r timeoutDefaults) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := r.next.Resolve(ctx, snap, in)
	if err != nil || res == nil || res.Type != core.TypeImage || len(res.Model.Route) == 0 {
		return res, err
	}
	// The route, its tiers' vendor slices and their On maps are shared with the snapshot: copy each level
	// before it changes, and never write into res.
	out := *res
	out.Model.Route = make([]core.Tier, len(res.Model.Route))
	for i, tier := range res.Model.Route {
		tier.Vendors = make([]core.RouteVendor, len(res.Model.Route[i].Vendors))
		for j, rv := range res.Model.Route[i].Vendors {
			if rv.On[core.ErrTimeout] == "" {
				on := maps.Clone(rv.On)
				if on == nil {
					on = map[core.ErrorKind]core.Action{}
				}
				on[core.ErrTimeout] = core.ActionStop
				rv.On = on
			}
			tier.Vendors[j] = rv
		}
		out.Model.Route[i] = tier
	}
	return &out, nil
}
