// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Pass 20, catch-up: a model the planner built for a move left out each vendor of the old route that did not serve
// the new model yet. When such a vendor starts serving it, the pass puts the vendor back where the old route had
// it: one audited model write by actor catalog, kind system, and no new move or notice. It only adds vendors of the
// old route, and never removes one.

func init() {
	registerPass(20, "catchup", catchupPass)
}

// catchupPass catches up each family of the project, by name, one at a time. An error on one family is logged at
// warning with its name and the next goes on; a version conflict skips the family until the next run. A store
// method not built yet ends the loop with a debug log. After the loop, a pass that wrote refreshes the project's
// snapshot once. A dry run writes nothing.
func catchupPass(ctx context.Context, s *Service, project string, _ *RunResult, opts RunOptions) error {
	if opts.DryRun {
		return nil
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if errors.Is(err, store.ErrNotBuilt) {
		s.log.Debug("catch-up skipped: a store method is not built yet", "project", project, "err", err)
		return nil
	}
	if err != nil {
		return err
	}
	// serving holds each identity's live listings: matched and not gone.
	serving := map[string][]core.Listing{}
	for _, l := range listings {
		if l.ModelID != "" && l.GoneSince.IsZero() {
			serving[l.ModelID] = append(serving[l.ModelID], l)
		}
	}
	wrote := false
families:
	for _, name := range slices.Sorted(maps.Keys(snap.Families)) {
		ok, err := catchupFamily(ctx, s, project, snap, name, serving)
		switch {
		case err == nil:
			wrote = wrote || ok
		case errors.Is(err, store.ErrNotBuilt):
			s.log.Debug("catch-up skipped: a store method is not built yet", "project", project, "family", name, "err", err)
			break families // a write made before it still refreshes the snapshot
		case errors.Is(err, core.ErrVersionConflict):
			s.log.Debug(fmt.Sprintf("family %s's model changed during catch-up; next run", name), "project", project, "family", name, "err", err)
		default:
			s.log.Warn("family not caught up", "project", project, "family", name, "err", err)
		}
	}
	if wrote {
		if err := s.registry.Refresh(ctx, project); err != nil {
			s.log.Warn("snapshot not refreshed after a catch-up", "project", project, "err", err)
		}
	}
	return nil
}

// catchupFamily puts back the vendors of the old route that serve the family's current model now, when the planner
// built that model for the family's newest move and no person has edited it since. It reports whether it wrote.
func catchupFamily(ctx context.Context, s *Service, project string, snap *core.Snapshot, name string,
	serving map[string][]core.Listing) (bool, error) {
	fam := snap.Families[name]
	moves, err := s.store.ListMoves(ctx, project, name)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(moves, func(mv core.Move) bool { return mv.Status == "moved" })
	if i < 0 || moves[i].ToModel != fam.Current {
		return false, nil
	}
	mv := moves[i]
	obj, err := s.store.GetObject(ctx, project, core.KindModel, mv.ToModel)
	if err != nil {
		return false, err
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return false, fmt.Errorf("model %s: %w", mv.ToModel, err)
	}
	if spec.Catalog != mv.ToCatalog {
		return false, nil
	}
	changes, err := s.store.ListChanges(ctx, project, core.KindModel, mv.ToModel, 0, 1)
	if err != nil {
		return false, err
	}
	if len(changes) == 0 || changes[0].Actor != "catalog" || changes[0].ActorKind != "system" {
		return false, nil // a person's edit wins
	}

	route, back, lost, err := catchupRoute(ctx, s, snap, mv, spec, firstListings(serving[mv.ToCatalog]))
	if err != nil || len(back) == 0 {
		return false, err // nothing to put back
	}
	if lost {
		s.log.Warn("family not caught up: the new route would lose a vendor entry the model has, and catch-up never removes one",
			"project", project, "family", name, "model", mv.ToModel)
		return false, nil
	}
	oldRoute, _ := json.Marshal(spec.Route)
	newRoute, _ := json.Marshal(route)
	if bytes.Equal(oldRoute, newRoute) {
		return false, nil
	}
	spec.Route = route
	// The build drops the old model's reserve_ms when the new route has one sync tier, as the validator would refuse
	// it there. Once the route can keep a reserve again, the model takes the old one back, as a build would have.
	if from, ok := snap.Models[mv.FromModel]; ok && spec.ReserveMS == 0 && core.CanReserve(route) {
		spec.ReserveMS = from.ReserveMS
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return false, err
	}
	version := obj.Version
	if _, _, err := s.store.Put(ctx, core.PutObject{Project: project, Kind: core.KindModel, Name: mv.ToModel, Spec: raw,
		Reason: catchupReason(back, mv), Actor: "catalog", ActorKind: "system", ExpectedVersion: &version}); err != nil {
		return false, err
	}
	return true, nil
}

// catchupBack is a vendor the catch-up puts back, and the first tier of the new route that has it (1-based).
type catchupBack struct {
	vendor string
	tier   int
}

// catchupRoute is the model's route rebuilt from the move's template: each template tier in order, with each entry in
// order whose vendor serves the identity (listed is by vendor). An entry the model has for that vendor, lane,
// service tier and speed is kept exactly; any other is built from the template entry as the build builds one, unless the
// vendor's offer says it lacks tools, JSON schema or streaming that the model has: the calls that use it would fail
// there, so that vendor stays out, with a warning. Tiers left empty are dropped. back lists the vendors whose entries
// were built, in template order; lost reports that an entry of the model's route has no place in the new one (its
// vendor stopped serving the model, or a write put it elsewhere).
func catchupRoute(ctx context.Context, s *Service, snap *core.Snapshot, mv core.Move, spec core.ModelSpec,
	listed map[string]core.Listing) (route []core.Tier, back []catchupBack, lost bool, err error) {
	type key struct{ vendor, lane, serviceTier, speed string }
	keyOf := func(rv core.RouteVendor) key { return key{rv.Vendor, rv.LaneOf(), rv.ServiceTier, rv.Speed} }
	current := map[key][]core.RouteVendor{} // the model's entries, by vendor, lane, service tier and speed, in route order
	entries := 0
	for _, t := range spec.Route {
		for _, rv := range t.Vendors {
			current[keyOf(rv)] = append(current[keyOf(rv)], rv)
			entries++
		}
	}
	// from is the old model, whose price a carried entry takes. Once it is deleted, the model's own price is carried:
	// never a zero one.
	from, ok := snap.Models[mv.FromModel]
	if !ok {
		from = spec
	}
	var offers []core.Offer
	kept := 0
	for _, tt := range mv.TemplateRoute {
		t := core.Tier{}
		if tt.Pool != nil {
			pool := *tt.Pool
			t.Pool = &pool
		}
		for _, tv := range tt.Vendors {
			l, ok := listed[tv.Vendor]
			if !ok {
				continue
			}
			if have := current[keyOf(tv)]; len(have) > 0 {
				t.Vendors = append(t.Vendors, have[0])
				current[keyOf(tv)] = have[1:]
				kept++
				continue
			}
			if offers == nil {
				if offers, err = s.store.OffersFor(ctx, "", mv.ToCatalog); err != nil {
					return nil, nil, false, err
				}
			}
			offer, hasOffer := capabilityOffer(snap, offers, tv.Vendor, l)
			if lacks := catchupLacks(spec, offer, hasOffer); lacks != "" {
				s.log.Warn("vendor not put back: its offer lacks a capability the model has", "project", mv.Project,
					"family", mv.Family, "model", mv.ToModel, "vendor", tv.Vendor, "capability", lacks)
				continue
			}
			t.Vendors = append(t.Vendors, catchupEntry(snap, from, spec, tv, l, offer, hasOffer))
			if !slices.ContainsFunc(back, func(b catchupBack) bool { return b.vendor == tv.Vendor }) {
				back = append(back, catchupBack{tv.Vendor, len(route) + 1}) // t is the new route's next tier
			}
		}
		if len(t.Vendors) > 0 {
			route = append(route, t)
		}
	}
	return route, back, kept < entries, nil
}

// catchupLacks names a capability the model has (tools, JSON schema or streaming) that the vendor's offer says it
// lacks; "" when there is none, or the vendor has no offer that states its capabilities.
func catchupLacks(spec core.ModelSpec, offer core.Offer, hasOffer bool) string {
	if !hasOffer {
		return ""
	}
	for _, f := range capabilityFlags {
		if f.has(spec.Capabilities) && capabilityLacks([]core.Offer{offer}, f.has) {
			return f.name
		}
	}
	return ""
}

// catchupEntry is the route entry built for a vendor from the template entry, as buildSpec builds one: the id the
// vendor lists, the template's weight, limits, rules, service tier, speed, lane, timeout and request caps (max_tokens,
// reasoning, the latter left out when spec's capabilities give it a thinking budget at or above max_tokens), and the
// price by the source rule; the price is the entry's own when it differs from the model's, and always on a fast entry.
func catchupEntry(snap *core.Snapshot, from, spec core.ModelSpec, tv core.RouteVendor, l core.Listing, offer core.Offer,
	hasOffer bool) core.RouteVendor {
	nv := tv
	// The new model's capabilities decide what the entry accepts: its own capabilities and no_temperature go.
	nv.VendorModel, nv.Capabilities, nv.NoTemperature, nv.Price = l.VendorModel, nil, nil, nil
	nv.On = maps.Clone(tv.On)
	nv.Credential, nv.Send = "", nil // output only, never written
	if !nv.ReasoningFits(spec.Capabilities) {
		nv.Reasoning = core.ThinkingUnset // a write would refuse it
	}
	price := buildPrice(snap.Vendors[tv.Vendor].Catalog, offer, hasOffer, l, from, tv)
	if tv.Speed != "" || !reflect.DeepEqual(price, spec.Price) {
		nv.Price = &price // a fast entry bills at its own rate, never the model's
	}
	return nv
}

// catchupReason is the write's reason: "catch up: fake-b serves acme/swift-3 now; back in tier 2 as in swift-2's
// route", or for several vendors "catch up: fake-b and fake-c serve acme/swift-3 now; back where swift-2's route had them".
func catchupReason(back []catchupBack, mv core.Move) string {
	if len(back) == 1 {
		return "catch up: " + back[0].vendor + " serves " + mv.ToCatalog + " now; back in tier " + strconv.Itoa(back[0].tier) +
			" as in " + mv.FromModel + "'s route"
	}
	vendors := make([]string, len(back))
	for i, b := range back {
		vendors[i] = b.vendor
	}
	return "catch up: " + andList(vendors) + " serve " + mv.ToCatalog + " now; back where " + mv.FromModel + "'s route had them"
}
