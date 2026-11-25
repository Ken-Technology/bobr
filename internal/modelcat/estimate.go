// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

func init() {
	registerEstimator(func(s *Service) core.Estimator { return estimator{s: s} })
}

// estimateWindow is how far back the estimator reads the ledger, and the month it scales to.
const estimateWindow = 30

// estimator answers the expected monthly change of a move by replaying the last 30 days of the ledger at the new
// model's prices. Cost is linear in each token class, so token sums priced at the old and the new price give the
// change without reading a single call. It reads token sums only, never call text, and makes no call.
type estimator struct{ s *Service }

// Estimate prices the operator-paid production calls on q.From of the last 30 days at q.From's and q.To's prices,
// scaled to 30 days. It assumes the same tokens per call. Calls on a tenant's own key are counted and left out.
func (e estimator) Estimate(ctx context.Context, q core.EstimateQuery) (core.Estimate, error) {
	out := core.Estimate{From: q.From, To: q.To}
	from, to, err := e.specs(q)
	if err != nil {
		return core.Estimate{}, err
	}
	first, ok := firstVendor(to)
	if !ok {
		out.Days = estimateWindow
		out.Unknown = fmt.Sprintf("monthly change unknown: %s has no route", q.To)
		return out, nil
	}

	now := e.s.clock.Now()
	sums, err := e.s.store.UsageSums(ctx, core.UsageQuery{Project: q.Project, Model: q.From, Family: q.Family,
		Since: now.Add(-estimateWindow * 24 * time.Hour), Until: now})
	if err != nil {
		return core.Estimate{}, err
	}

	var pricer pricing.Pricer
	var oldUSD, newUSD float64
	var oldest time.Time
	ops := map[string]bool{}
	noted := map[string]bool{}
	for _, sum := range sums {
		if sum.Payer == core.PayerTenant {
			out.TenantCalls += sum.Calls
			continue
		}
		out.Calls += sum.Calls
		ops[sum.Operation] = true
		if oldest.IsZero() || sum.First.Before(oldest) {
			oldest = sum.First
		}
		usage := core.Usage{InputTokens: sum.InputTokens, CacheReadTokens: sum.CacheReadTokens,
			CacheWriteTokens: sum.CacheWriteTokens, CacheWriteLongTokens: sum.CacheWriteLongTokens,
			ReasoningTokens: sum.ReasoningTokens, OutputTokens: sum.OutputTokens, Units: sum.Units}
		oldRV, ok := routeVendor(from, sum.Vendor)
		if !ok {
			oldRV = core.RouteVendor{Vendor: sum.Vendor}
		}
		newRV, ok := routeVendor(to, sum.Vendor)
		if !ok {
			newRV = first
			if !noted[sum.Vendor] {
				noted[sum.Vendor] = true
				out.Notes = append(out.Notes, fmt.Sprintf("%s does not serve %s; its calls are priced at %s's price",
					sum.Vendor, q.To, first.Vendor))
			}
		}
		o, _ := pricer.Cost(from, oldRV, usage)
		n, _ := pricer.Cost(to, newRV, usage)
		oldUSD += o
		newUSD += n
	}
	if out.Calls == 0 {
		out.Days = estimateWindow
		out.Unknown = fmt.Sprintf("monthly change unknown: no calls in %d days", estimateWindow)
		return out, nil
	}

	out.Days = min(max(int(math.Ceil(now.Sub(oldest).Hours()/24)), 1), estimateWindow)
	out.Operations = len(ops)
	scale := float64(estimateWindow) / float64(out.Days)
	out.OldMonthlyUSD = round9(oldUSD * scale)
	out.NewMonthlyUSD = round9(newUSD * scale)
	delta := round9((newUSD - oldUSD) * scale)
	out.DeltaMonthlyUSD = &delta
	if oldUSD > 0 {
		percent := round9((newUSD - oldUSD) / oldUSD * 100)
		out.DeltaPercent = &percent
	}
	out.Basis = fmt.Sprintf("%s over %s on %s", pluralCount(out.Calls, "call"), pluralCount(int64(out.Days), "day"),
		pluralCount(int64(out.Operations), "operation"))
	if out.TenantCalls > 0 {
		out.Basis += fmt.Sprintf("; %s left out", pluralCount(out.TenantCalls, "tenant-paid call"))
	}
	return out, nil
}

// specs answers the specs of q's two models: the given spec, else the snapshot's model.
func (e estimator) specs(q core.EstimateQuery) (from, to core.ModelSpec, err error) {
	var snap *core.Snapshot
	spec := func(name string, given *core.ModelSpec) (core.ModelSpec, error) {
		if given != nil {
			return *given, nil
		}
		if snap == nil {
			if snap, err = e.s.registry.Snapshot(q.Project); err != nil {
				return core.ModelSpec{}, err
			}
		}
		m, ok := snap.Models[name]
		if !ok {
			return core.ModelSpec{}, core.Errorf(core.ErrNotFound, "model %s does not exist", name)
		}
		return m, nil
	}
	if from, err = spec(q.From, q.FromSpec); err != nil {
		return
	}
	to, err = spec(q.To, q.ToSpec)
	return
}

// routeVendor answers the route entry of vendor in m's route, the first when the route names it twice.
func routeVendor(m core.ModelSpec, vendor string) (core.RouteVendor, bool) {
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor {
				return rv, true
			}
		}
	}
	return core.RouteVendor{}, false
}

// firstVendor answers the first vendor of m's route; false when the route has none.
func firstVendor(m core.ModelSpec) (core.RouteVendor, bool) {
	for _, tier := range m.Route {
		if len(tier.Vendors) > 0 {
			return tier.Vendors[0], true
		}
	}
	return core.RouteVendor{}, false
}

// pluralCount is "1 call" or "20 calls".
func pluralCount(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// round9 rounds to 9 decimals, as the ledger keeps costs.
func round9(x float64) float64 {
	return math.Round(x*1e9) / 1e9
}
