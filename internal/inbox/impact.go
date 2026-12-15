// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

// The impact of an item about a model: the operations that run the model now, its calls and spend over the last 7
// days, and for a price change what those calls would have cost at the new price. Read once per model per page.

func init() {
	addEnricher("impact", impactEnricher)
}

const impactWindow = 7 * 24 * time.Hour

// impactModel is what one page reads of one model.
type impactModel struct {
	ops    []string        // the operations whose stable variant runs it, by name
	sums   []core.UsageSum // its production calls over the window, by operation, vendor and payer
	named  []core.InboxRef // the registry objects that name it directly (NamedBy); nil without the catalog
	failed bool            // a read failed: its items get no impact
}

func impactEnricher(d Deps) Enricher {
	return func(ctx context.Context, project string, items []core.InboxItem) {
		if d.Registry == nil || d.Store == nil {
			return
		}
		log := cmp.Or(d.Log, slog.Default())
		now := time.Now()
		if d.Clock != nil {
			now = d.Clock.Now()
		}
		var snap *core.Snapshot
		var running map[string][]string
		models := map[string]*impactModel{}
		for i := range items {
			it := &items[i]
			if it.Model == "" {
				continue
			}
			if snap == nil {
				s, err := d.Registry.Snapshot(project)
				if err != nil {
					log.Warn("inbox impact: no snapshot", "project", project, "err", err)
					return
				}
				snap, running = s, impactOperations(s, project)
			}
			m, ok := models[it.Model]
			if !ok {
				m = impactRead(ctx, d, log, project, it.Model, running[it.Model], now)
				models[it.Model] = m
			}
			if m.failed {
				continue
			}
			impactFill(it, m, snap)
		}
	}
}

// impactOperations resolves every operation once, as an SDK's fallback does (the stable variant, no draw), and
// answers the operations by the model they run. It resolves as a call does, so an operation that names a family
// runs the family's current model. An operation that does not resolve runs nothing.
func impactOperations(snap *core.Snapshot, project string) map[string][]string {
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(snap.Operations)) {
		res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: project, Operation: name, Type: snap.Operations[name].Type, Fallback: true})
		if err != nil || res.ModelName == "" {
			continue
		}
		out[res.ModelName] = append(out[res.ModelName], name)
	}
	return out
}

// impactRead reads one model's calls and, with the catalog on, what names it. Either read failing marks the model
// failed: its numbers alone would come with a list of touches that leaves out what names it.
func impactRead(ctx context.Context, d Deps, log *slog.Logger, project, model string, ops []string, now time.Time) *impactModel {
	sums, err := d.Store.UsageSums(ctx, core.UsageQuery{Project: project, Model: model, Since: now.Add(-impactWindow), Until: now})
	if err != nil {
		log.Warn("inbox impact: usage", "project", project, "model", model, "err", err)
		return &impactModel{failed: true}
	}
	m := &impactModel{ops: ops, sums: sums}
	if d.Catalog != nil {
		refs, err := d.Catalog.NamedBy(ctx, project, model)
		if err != nil {
			log.Warn("inbox impact: named by", "project", project, "model", model, "err", err)
			return &impactModel{failed: true}
		}
		for _, r := range refs {
			m.named = append(m.named, core.InboxRef{Kind: r.Kind, Name: r.Name})
		}
	}
	return m
}

// impactFill sets the item's impact and, when its collector named nothing, its touches.
func impactFill(it *core.InboxItem, m *impactModel, snap *core.Snapshot) {
	var calls int64
	cost := 0.0
	for _, s := range m.sums {
		calls += s.Calls
		cost += s.CostUSD
	}
	imp := &core.InboxImpact{Operations: len(m.ops), Calls7d: calls, CostUSD7d: &cost}
	if it.Kind == core.InboxPriceChange && it.PriceAfter != nil && it.Vendor != "" {
		imp.NewCostUSD7d = impactNewCost(snap.Models[it.Model], it.Vendor, *it.PriceAfter, m.sums)
	}
	it.Impact = imp
	if len(it.Touches) == 0 {
		it.Touches = impactTouches(m)
	}
}

// impactNewCost is the window's cost with vendor's rows priced at after and every other vendor's rows at their
// recorded cost; nil when after bills a row that used tokens or units nothing (no rate for what it used), unless the
// price is a subscription's.
func impactNewCost(spec core.ModelSpec, vendor string, after core.Price, sums []core.UsageSum) *float64 {
	rv := core.RouteVendor{Vendor: vendor, Price: &after} // an entry's own price replaces the model's whole
	total := 0.0
	for _, s := range sums {
		if s.Vendor != vendor {
			total += s.CostUSD
			continue
		}
		u := core.Usage{InputTokens: s.InputTokens, CacheReadTokens: s.CacheReadTokens, CacheWriteTokens: s.CacheWriteTokens,
			CacheWriteLongTokens: s.CacheWriteLongTokens, ReasoningTokens: s.ReasoningTokens, OutputTokens: s.OutputTokens, Units: s.Units}
		usd, src := pricing.Pricer{}.Cost(spec, rv, u)
		used := u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens+u.CacheWriteLongTokens+u.ReasoningTokens+u.OutputTokens > 0 || u.Units > 0
		if used && usd == 0 && src != core.CostSubscription {
			return nil
		}
		total += usd
	}
	return &total
}

// impactTouches is what acting on an item about the model touches: the operations that run it, by name, then the
// other registry objects that name it, in NamedBy's order.
func impactTouches(m *impactModel) []core.InboxRef {
	out := []core.InboxRef{}
	for _, op := range m.ops {
		out = append(out, core.InboxRef{Kind: "operation", Name: op})
	}
	for _, ref := range m.named {
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}
