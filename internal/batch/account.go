// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Savings against sync. Each attempt of a row the ledger function records is priced again at the sync price, so
// a job shows what it saved against running every row on sync. For one attempt:
//
//   - An attempt with no usage (refused, or failed before the vendor billed) is 0 both ways.
//   - A sync attempt is its own sync equivalent.
//   - A flex or batch attempt whose entry has no price of its own was billed at the model's price: its sync
//     equivalent is its cost (it saves nothing), and its lane is marked unpriced_lane.
//   - Otherwise it is the attempt's usage at the sync entry of the same vendor, else at the route's first sync
//     entry (the Accountant step); its cost when the model or its entry left the registry since.
//   - A superseded attempt (a late billed answer of a row another attempt answered) adds its cost and no sync
//     equivalent: on sync the row would have been answered once, so the hedge tax lowers the savings.
//
// The job's savings_usd is sync_equivalent_usd - cost_usd, in total and per lane; the store computes it on read.

// syncAccountant prices each attempt's usage again at the sync entry of the same vendor, else at the route's
// first sync entry, so a job can show what it saved against sync.
type syncAccountant struct{}

func init() { registerStep(func(s *Steps, _ Deps) { s.Accountant = syncAccountant{} }) }

// SyncEquivalent reads the route from res.Model: the call site (attemptSyncUSD) passes the snapshot's model,
// whose route holds every lane's entries. False for a nil res or a route with no sync entry.
func (syncAccountant) SyncEquivalent(t *Tick, res *core.Resolved, vendor string, u core.Usage) (float64, bool) {
	if res == nil {
		return 0, false
	}
	entry, ok := syncEntryFor(res.ModelName, res.Model.Route, vendor, vendorsOf(res))
	if !ok {
		return 0, false
	}
	usd, _ := t.Parts.Pricer.Cost(res.Model, entry, u)
	return round9(usd), true
}

// syncEntryFor is vendor's sync entry in route, else the first entry of core.EffectiveRoute(model, route,
// vendors). False when the route has no sync entry.
func syncEntryFor(model string, route []core.Tier, vendor string, vendors []string) (core.RouteVendor, bool) {
	if rv, ok := entryOf(route, vendor, core.LaneSync); ok {
		return rv, true
	}
	live, err := core.EffectiveRoute(model, route, vendors)
	if err != nil || len(live) == 0 || len(live[0].Vendors) == 0 {
		return core.RouteVendor{}, false
	}
	return live[0].Vendors[0], true
}

// entryOf is vendor's first entry on lane in route, in tier order.
func entryOf(route []core.Tier, vendor, lane string) (core.RouteVendor, bool) {
	for _, tier := range route {
		if i := slices.IndexFunc(tier.Vendors, func(rv core.RouteVendor) bool {
			return rv.Vendor == vendor && rv.LaneOf() == lane
		}); i >= 0 {
			return tier.Vendors[i], true
		}
	}
	return core.RouteVendor{}, false
}

// vendorsOf is res.Settings.Vendors, or nil for a nil res.
func vendorsOf(res *core.Resolved) []string {
	if res == nil {
		return nil
	}
	return res.Settings.Vendors
}

// attemptSyncUSD is the sync equivalent of attempt a, whose priced ledger row is row, by the rules above; unpriced
// when a ran on a flex or batch entry with no price of its own. A superseded attempt never comes here.
func attemptSyncUSD(tk *Tick, a attempt, row core.CallRow) (usd float64, unpriced bool) {
	switch {
	case !hasUsage(a.Usage):
		return 0, false
	case row.Lane == "" || row.Lane == core.LaneSync:
		return row.CostUSD, false
	case a.Target.Route.Price == nil:
		return row.CostUSD, true // billed at the model's price, as Pricer bills an entry with none
	}
	spec, ok := chunkModel(tk, a.Job.Project, a.Chunk.Model)
	if _, has := entryOf(spec.Route, a.Chunk.Vendor, row.Lane); !ok || !has {
		return row.CostUSD, false // the model or the entry left the registry since: no savings are invented
	}
	var res core.Resolved // the row's resolve, for its settings' vendors, on the snapshot's model
	if a.Res != nil {
		res = *a.Res
	}
	res.ModelName, res.Model = a.Chunk.Model, spec
	if usd, ok := tk.Env.Steps.Accountant.SyncEquivalent(tk, &res, a.Chunk.Vendor, a.Usage); ok {
		return usd, false
	}
	return row.CostUSD, false
}
