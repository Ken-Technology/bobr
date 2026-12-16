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
	"github.com/Ken-Technology/bobr/internal/refs"
)

// The impact of an item about a model: the operations that run the model now, its calls and spend over the last 7
// days, and for a price change what those calls would have cost at the new price, by lane: calls at an entry with a
// rate of its own keep their cost. Read once per model per page.
// The same enricher sets the touches of an item about a model or a vendor from where-used (internal/refs), each object
// decoded once per page, so the inbox names what the replace and rename flows would rewrite. A new model touches
// nothing.

func init() {
	addEnricher("impact", impactEnricher)
}

const impactWindow = 7 * 24 * time.Hour

// impactModel is what one page reads of one model.
type impactModel struct {
	ops    []string        // the operations whose stable variant runs it, by name
	sums   []core.UsageSum // its production calls over the window, by operation, vendor, payer and lane
	failed bool            // the usage read failed: its items get no impact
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
		var snapErr error
		var running map[string][]string
		models := map[string]*impactModel{}
		var index *refs.Index
		loaded := false
		found := map[string][]core.Reference{} // "<kind> <name>": where-used, asked once per page
		// uses answers where-used for kind/name: the objects are read and the index built once per page, and only when
		// an item needs them; nil when they could not be read.
		uses := func(kind core.Kind, name string) []core.Reference {
			if !loaded {
				loaded = true
				objs, err := refs.Load(ctx, d.Store, project)
				if err != nil {
					log.Warn("inbox impact: where-used", "project", project, "err", err)
				} else {
					index = refs.NewIndex(objs)
				}
			}
			if index == nil {
				return nil
			}
			key := string(kind) + " " + name
			got, ok := found[key]
			if !ok {
				got = index.Find(kind, name)
				found[key] = got
			}
			return got
		}
		for i := range items {
			it := &items[i]
			switch {
			case it.Model != "":
				if snap == nil && snapErr == nil {
					if snap, snapErr = d.Registry.Snapshot(project); snapErr != nil {
						log.Warn("inbox impact: no snapshot", "project", project, "err", snapErr)
					} else {
						running = impactOperations(snap, project)
					}
				}
				if snap != nil {
					m, ok := models[it.Model]
					if !ok {
						m = impactRead(ctx, d, log, project, it.Model, running[it.Model], now)
						models[it.Model] = m
					}
					if !m.failed {
						impactFill(it, m, snap)
					}
				}
				it.Touches = impactTouches(it.Touches, running[it.Model], uses(core.KindModel, it.Model))
			// A new model is one the project does not use yet: adding it changes no object that exists.
			case it.Subject.Kind == "vendor" && it.Kind != core.InboxNewModel:
				it.Touches = impactTouches(it.Touches, nil, uses(core.KindVendor, it.Subject.Name))
			}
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

// impactRead reads one model's calls.
func impactRead(ctx context.Context, d Deps, log *slog.Logger, project, model string, ops []string, now time.Time) *impactModel {
	sums, err := d.Store.UsageSums(ctx, core.UsageQuery{Project: project, Model: model, Since: now.Add(-impactWindow), Until: now, ByLane: true})
	if err != nil {
		log.Warn("inbox impact: usage", "project", project, "model", model, "err", err)
		return &impactModel{failed: true}
	}
	return &impactModel{ops: ops, sums: sums}
}

// impactFill sets the item's impact.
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
}

// impactNewCost is the window's cost with the calls the new price bills priced at after, and every other row at its
// recorded cost: another vendor's, and vendor's on a lane whose entries there all keep a rate of their own
// (modelcat.OwnRate), as Apply price leaves them. Calls record their lane but not their speed or service tier, so a
// fast or tiered call on the sync lane is priced at after like a standard one. nil when after bills a row that used
// tokens or units nothing (no rate for what it used), unless the price is a subscription's.
func impactNewCost(spec core.ModelSpec, vendor string, after core.Price, sums []core.UsageSum) *float64 {
	total := 0.0
	for _, s := range sums {
		if s.Vendor != vendor {
			total += s.CostUSD
			continue
		}
		rv, billed := impactEntry(spec, vendor, s.Lane, after)
		if !billed {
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

// impactEntry is the route entry at vendor that bills lane's calls once the new price is applied: the first one on
// that lane ("" is sync) without a rate of its own, carrying after as its own price, which replaces the model's
// whole. false when every entry at vendor on that lane keeps a rate of its own: Apply price leaves their calls'
// bill as it is.
func impactEntry(spec core.ModelSpec, vendor, lane string, after core.Price) (core.RouteVendor, bool) {
	lane = cmp.Or(lane, core.LaneSync)
	seen := false
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor != vendor || rv.LaneOf() != lane {
				continue
			}
			seen = true
			if !modelcat.OwnRate(rv) {
				rv.Price = &after
				return rv, true
			}
		}
	}
	// No entry on that lane at all (the route changed since): price the calls at after, as before.
	return core.RouteVendor{Vendor: vendor, Price: &after}, !seen
}

// impactTouches is own, the operations that run the item's model, and the holder of every reference in found, each
// {kind, name} once, sorted by kind then name. Never nil. A new slice: own may be shared with the service's cached
// items.
func impactTouches(own []core.InboxRef, ops []string, found []core.Reference) []core.InboxRef {
	out := append([]core.InboxRef{}, own...)
	for _, op := range ops {
		out = append(out, core.InboxRef{Kind: "operation", Name: op})
	}
	for _, ref := range found {
		out = append(out, core.InboxRef{Kind: string(ref.Kind), Name: ref.Name})
	}
	slices.SortFunc(out, func(a, b core.InboxRef) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name)) })
	return slices.Compact(out)
}
