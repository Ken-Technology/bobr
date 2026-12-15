// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Building the new model: the candidate's registry model, from the current model's route and the catalog.

func init() {
	registerGate(60, "build", gateBuild)
}

// gateBuild uses the project's model for the candidate when it has one, as it is: a person's config wins.
// Otherwise it writes one named after the identity's model id, in one audited write by actor catalog, kind system.
func gateBuild(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) verdict {
	for _, name := range slices.Sorted(maps.Keys(p.Snap.Models)) {
		if spec := p.Snap.Models[name]; spec.Catalog == m.ID {
			p.To, p.ToSpec = name, spec
			return passVerdict
		}
	}
	name := m.Name
	if !core.ValidName(name) {
		return verdict{Kind: "hold", Reason: fmt.Sprintf("%s's model id is not a model name", m.ID)}
	}
	if _, ok := p.Snap.Models[name]; ok {
		return verdict{Kind: "hold", Reason: fmt.Sprintf("model name %s is taken by a model that is not %s", name, m.ID)}
	}
	if _, ok := p.Snap.Families[name]; ok {
		return verdict{Kind: "hold", Reason: fmt.Sprintf("model name %s is taken by family %s", name, name)}
	}
	spec, err := s.buildSpec(ctx, p.Snap, p.FromSpec, m, firstListings(p.Listed[m.ID]))
	switch {
	case errors.Is(err, core.ErrInvalid): // no route vendor serves it: a person decides
		return verdict{Kind: "hold", Reason: err.Error()}
	case err != nil: // the store failed: the next run tries again
		s.log.Warn("family model not built", "project", p.Project, "family", p.Name, "model", name, "err", err)
		return verdict{Kind: "later"}
	}
	spec.Family = p.Name
	raw, err := json.Marshal(spec)
	if err != nil {
		s.log.Warn("family model not built", "project", p.Project, "family", p.Name, "model", name, "err", err)
		return verdict{Kind: "later"}
	}
	vendors := make([]string, 0, len(p.Served))
	for _, v := range p.Served {
		vendors = append(vendors, v.Vendor)
	}
	create := int64(0)
	reason := fmt.Sprintf("build %s for family %s: served by %s", m.ID, p.Name, strings.Join(vendors, ", "))
	_, _, err = s.store.Put(ctx, core.PutObject{Project: p.Project, Kind: core.KindModel, Name: name, Spec: raw, Reason: reason,
		Actor: "catalog", ActorKind: "system", ExpectedVersion: &create, DryRun: p.DryRun})
	switch {
	case errors.Is(err, core.ErrVersionConflict):
		s.log.Debug("family model written by another write meanwhile; next run", "project", p.Project, "family", p.Name, "model", name)
		return verdict{Kind: "later"}
	case err != nil:
		s.log.Warn("family model not built", "project", p.Project, "family", p.Name, "model", name, "err", err)
		return verdict{Kind: "later"}
	}
	if !p.DryRun {
		if err := s.registry.Refresh(ctx, p.Project); err != nil {
			s.log.Warn("snapshot not refreshed after a model build", "project", p.Project, "model", name, "err", err)
		} else if snap, err := s.registry.Snapshot(p.Project); err == nil {
			p.Snap = snap
		}
	}
	p.To, p.ToSpec = name, spec
	return passVerdict
}

// buildSpec builds the model spec of identity m from the current model from: its route with each vendor that
// lists m (listed is by vendor) at the id it lists, prices from the catalog, a listing or the old model, and
// capabilities from the catalog and the old model. The result has no family: the caller sets it.
func (s *Service) buildSpec(ctx context.Context, snap *core.Snapshot, from core.ModelSpec, m core.CatalogModel,
	listed map[string]core.Listing) (core.ModelSpec, error) {
	offers, err := s.store.OffersFor(ctx, "", m.ID)
	if err != nil {
		return core.ModelSpec{}, err
	}
	return buildSpecFrom(snap, from, m, listed, offers)
}

// buildSpecFrom is buildSpec with the identity's offers, every provider's, read by the caller.
func buildSpecFrom(snap *core.Snapshot, from core.ModelSpec, m core.CatalogModel, listed map[string]core.Listing,
	offers []core.Offer) (core.ModelSpec, error) {
	out := core.ModelSpec{Catalog: m.ID, Types: slices.Clone(from.Types)}
	var kept []core.Offer // the kept vendors' offers, one per vendor
	seen := map[string]bool{}
	first := true
	for _, tier := range from.Route {
		t := core.Tier{}
		if tier.Pool != nil {
			pool := *tier.Pool
			t.Pool = &pool
		}
		for _, rv := range tier.Vendors {
			l, ok := listed[rv.Vendor]
			if !ok {
				continue
			}
			rv = standardEntry(rv)
			offer, hasOffer := capabilityOffer(snap, offers, rv.Vendor, l)
			if hasOffer && !seen[rv.Vendor] {
				kept = append(kept, offer)
			}
			seen[rv.Vendor] = true
			// The entry's request caps stay: max_tokens bounds what a call asks, and the new capabilities map
			// reasoning to a level the new model accepts (one whose budget no longer fits goes, below). Its
			// max_input_tokens stays too: a vendor's input limit is the operator's measure, and a stale one only
			// leaves the entry out sooner than needed, never sends it an input it refuses.
			nv := rv
			// The new model's capabilities decide what the entry accepts: its own capabilities and no_temperature go.
			nv.VendorModel, nv.Capabilities, nv.NoTemperature, nv.Price = l.VendorModel, nil, nil, nil
			nv.On = maps.Clone(rv.On)
			nv.Credential, nv.Send = "", nil // output only, never written
			price := buildPrice(snap.Vendors[rv.Vendor].Catalog, offer, hasOffer, l, from, rv)
			if first {
				out.Price, first = price, false
			} else if !reflect.DeepEqual(price, out.Price) {
				nv.Price = &price
			}
			t.Vendors = append(t.Vendors, nv)
		}
		if len(t.Vendors) > 0 {
			out.Route = append(out.Route, t)
		}
	}
	if len(out.Route) == 0 {
		return core.ModelSpec{}, core.Errorf(core.ErrInvalid, "no vendor in the route serves %s", m.ID)
	}
	if core.CanReserve(out.Route) { // as the validator reads it: else the build would be refused
		out.ReserveMS = from.ReserveMS
	}
	out.Capabilities = buildCapabilities(from, m, kept)
	// An entry's reasoning that the new capabilities give a thinking budget at or above its max_tokens goes: a write
	// would refuse it, and a call there would step it down anyway.
	for i := range out.Route {
		for j := range out.Route[i].Vendors {
			if rv := &out.Route[i].Vendors[j]; !rv.ReasoningFits(out.Capabilities) {
				rv.Reasoning = core.ThinkingUnset
			}
		}
	}
	return out, nil
}

// standardEntry is rv as a build or a catch-up copies it to another model: a fast entry becomes a standard one, with
// no speed and no price of its own. Whether the new model has a fast mode, and at what rate, the old entry does not
// say: a fast price carried over would be wrong, and a vendor answers fast mode on a model that has none with an
// error. A person who checked puts the speed and its price on the new model.
func standardEntry(rv core.RouteVendor) core.RouteVendor {
	if rv.Speed != "" {
		rv.Speed, rv.Price = "", nil
	}
	return rv
}

// buildPrice is one kept route entry's price: the offer's (source catalog) when the vendor's prices may come from
// the catalog and the offer has one; else a price the listing carries (source listing); else, and always for a
// vendor whose prices are manual, the old entry's own price or the old model's (source carried). The catalog and
// a listing give one standard price, so a flex, batch or service-tier entry with a price of its own carries it; one
// with no price billed at the model's price and so takes the standard price, like the vendor's sync entry.
func buildPrice(vc *core.VendorCatalog, offer core.Offer, hasOffer bool, l core.Listing, from core.ModelSpec, rv core.RouteVendor) core.Price {
	carry := vc != nil && vc.Prices == "manual" || rv.Price != nil && (rv.LaneOf() != core.LaneSync || rv.ServiceTier != "")
	if !carry && hasOffer && priced(offer.Price) {
		p := offer.Price
		p.Source = "catalog"
		if p.SourceURL == "" {
			p.SourceURL = offer.SourceURL
		}
		return p
	}
	if !carry {
		var facts struct {
			Price *core.Price `json:"price"`
		}
		if len(l.Facts) > 0 && json.Unmarshal(l.Facts, &facts) == nil && facts.Price != nil && priced(*facts.Price) {
			p := *facts.Price
			p.Source = "listing"
			return p
		}
	}
	p := from.Price
	if rv.Price != nil {
		p = *rv.Price
	}
	p.UnitRules = slices.Clone(p.UnitRules)
	p.Source = "carried"
	p.SourceURL, p.AsOf = "", "" // where and when the old model's price was read says nothing of this model's
	return p
}

// priced reports whether a price has a token or unit price above 0.
func priced(p core.Price) bool {
	for _, v := range []float64{p.Input, p.CacheRead, p.CacheWrite, p.CacheWriteLong, p.Reasoning, p.Output, p.AudioInput,
		p.ImageInput, p.AudioOutput, p.ImageOutput, p.PerUnit} {
		if v > 0 {
			return true
		}
	}
	return false
}

// buildCapabilities: thinking levels are those every kept offer with capabilities accepts, in ladder order; tools,
// JSON schema, streaming and prompt cache are true only when every such offer says so, and no temperature when any
// does; with no such offer they are the old model's. The context window and max output are the smallest above 0 of
// the kept offers, else the identity's, else the old model's.
func buildCapabilities(from core.ModelSpec, m core.CatalogModel, kept []core.Offer) core.Capabilities {
	var withCaps []core.Capabilities
	for _, o := range kept {
		if !reflect.ValueOf(o.Capabilities).IsZero() {
			withCaps = append(withCaps, o.Capabilities)
		}
	}
	var c core.Capabilities
	if len(withCaps) == 0 {
		c = from.Capabilities
		c.ThinkingLevels = slices.Clone(from.Capabilities.ThinkingLevels)
		c.ThinkingBudgets = maps.Clone(from.Capabilities.ThinkingBudgets)
	} else {
		c.Tools, c.JSONSchema, c.Streaming, c.PromptCache = true, true, true, true
		for _, oc := range withCaps {
			c.Tools = c.Tools && oc.Tools
			c.JSONSchema = c.JSONSchema && oc.JSONSchema
			c.Streaming = c.Streaming && oc.Streaming
			c.PromptCache = c.PromptCache && oc.PromptCache
			c.NoTemperature = c.NoTemperature || oc.NoTemperature
		}
		for _, level := range core.ThinkingLadder {
			if !slices.ContainsFunc(withCaps, func(oc core.Capabilities) bool { return !slices.Contains(oc.ThinkingLevels, level) }) {
				c.ThinkingLevels = append(c.ThinkingLevels, level)
			}
		}
		// The old model's token budget of each level the new one still accepts.
		for _, level := range c.ThinkingLevels {
			if b, ok := from.Capabilities.ThinkingBudgets[level]; ok {
				if c.ThinkingBudgets == nil {
					c.ThinkingBudgets = map[core.ThinkingLevel]int{}
				}
				c.ThinkingBudgets[level] = b
			}
		}
	}
	c.ContextWindow = smallest(kept, func(o core.Offer) int { return cmp.Or(o.ContextWindow, o.Capabilities.ContextWindow) },
		m.ContextWindow, from.Capabilities.ContextWindow)
	c.MaxOutputTokens = smallest(kept, func(o core.Offer) int { return cmp.Or(o.MaxOutput, o.Capabilities.MaxOutputTokens) },
		m.MaxOutput, from.Capabilities.MaxOutputTokens)
	return c
}

// smallest is the smallest value above 0 that get gives on the offers, else the first fallback above 0, else 0.
func smallest(offers []core.Offer, get func(core.Offer) int, fallbacks ...int) int {
	best := 0
	for _, o := range offers {
		if v := get(o); v > 0 && (best == 0 || v < best) {
			best = v
		}
	}
	for _, v := range fallbacks {
		if best > 0 {
			break
		}
		best = max(v, 0)
	}
	return best
}

// vendorPrice is a vendor's price in a model: its route entry's own price when it has one, else the model's.
func vendorPrice(spec core.ModelSpec, vendor string) core.Price {
	if rv, ok := routeVendor(spec, vendor); ok && rv.Price != nil {
		return *rv.Price
	}
	return spec.Price
}
