// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Import: a person makes a registry model from a catalog identity on purpose, routed only to the vendors they
// name. The gateway never adds a model by itself on the first call that names one.

// importMaxRoute is the most tiers an import's route may have, and the most vendors one tier may have.
const importMaxRoute = 8

// ImportRequest asks for the spec of a new registry model made from a catalog identity.
type ImportRequest struct {
	Identity string     // "acme/swift-1"
	Name     string     // the registry model's name
	Tiers    [][]string // vendor names per tier, in route order
}

// ImportSpec builds the spec of a new registry model from a catalog identity. It writes nothing.
//
// The model's catalog is the identity, its types chat and its family empty (a person sets it). Its route is the
// tiers in order, each vendor sent the id it lists for the identity; a vendor that does not list it is refused,
// since import never guesses an id. Each vendor's price is its catalog offer's (source catalog) when its prices
// may come from the catalog, else its listing's (source listing), else none; the model's price is the first
// vendor's in route order that has one, and a vendor whose price differs has its own. Capabilities come from the
// catalog the way the planner's builder reads them.
func (s *Service) ImportSpec(ctx context.Context, project string, in ImportRequest) (core.ModelSpec, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return core.ModelSpec{}, err
	}
	if err := importCheckName(snap, in.Name); err != nil {
		return core.ModelSpec{}, err
	}
	if err := importCheckTiers(snap, project, in.Tiers); err != nil {
		return core.ModelSpec{}, err
	}
	if lab, name, ok := strings.Cut(in.Identity, "/"); !ok || lab == "" || name == "" {
		return core.ModelSpec{}, core.Errorf(core.ErrInvalid, "the identity must be <lab>/<model>, like acme/swift-1; got %q", in.Identity)
	}
	m, err := s.store.GetCatalogModel(ctx, in.Identity)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return core.ModelSpec{}, core.Errorf(core.ErrNotFound, "catalog model %s does not exist: find one with bobr catalog search", in.Identity)
	case err != nil:
		return core.ModelSpec{}, err
	}
	offers, err := s.store.OffersFor(ctx, "", m.ID)
	if err != nil {
		return core.ModelSpec{}, err
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return core.ModelSpec{}, err
	}

	// The template the builder copies: the requested route, with no id, price or capability of its own.
	from := core.ModelSpec{Types: []core.OperationType{core.TypeChat}}
	listed := map[string]core.Listing{}
	for _, names := range in.Tiers {
		var t core.Tier
		for _, vendor := range names {
			l, ok := importListing(listings, offers, snap.Vendors[vendor].Catalog, vendor, m.ID)
			if !ok {
				return core.ModelSpec{}, core.Errorf(core.ErrInvalid,
					"%s does not list %s: run bobr catalog sync --source vendors, or add the model by hand with bobr model add", vendor, m.ID)
			}
			listed[vendor] = l
			t.Vendors = append(t.Vendors, core.RouteVendor{Vendor: vendor})
		}
		from.Route = append(from.Route, t)
	}
	spec, err := s.buildSpec(ctx, snap, from, m, listed)
	if err != nil {
		return core.ModelSpec{}, err
	}
	importPrices(&spec, snap, offers, listed)
	return spec, nil
}

// importCheckName refuses a name that is not a model name, or that a live model or family of the project has.
func importCheckName(snap *core.Snapshot, name string) error {
	if !core.ValidName(name) {
		return core.Errorf(core.ErrInvalid, "the model name %q is not valid: use 1 to 128 characters of a-z, 0-9, '.', '_' and '-', "+
			"starting with a letter or digit", name)
	}
	if _, ok := snap.Models[name]; ok {
		return core.Errorf(core.ErrExists, "model %s exists; import makes a new model: pick another name", name)
	}
	if _, ok := snap.Families[name]; ok {
		return core.Errorf(core.ErrExists, "a family is named %s; a model and a family may not share a name", name)
	}
	return nil
}

// importCheckTiers refuses a route with no tier, an empty tier, more than importMaxRoute tiers or vendors a tier,
// a vendor named twice, or a name that is not a vendor of the project.
func importCheckTiers(snap *core.Snapshot, project string, tiers [][]string) error {
	if len(tiers) == 0 {
		return core.Errorf(core.ErrInvalid, "tiers is empty: name the vendors of at least one tier")
	}
	if len(tiers) > importMaxRoute {
		return core.Errorf(core.ErrInvalid, "the route has %d tiers; at most %d", len(tiers), importMaxRoute)
	}
	seen := map[string]bool{}
	for i, tier := range tiers {
		switch {
		case len(tier) == 0:
			return core.Errorf(core.ErrInvalid, "tier %d has no vendor: name at least one", i+1)
		case len(tier) > importMaxRoute:
			return core.Errorf(core.ErrInvalid, "tier %d has %d vendors; at most %d", i+1, len(tier), importMaxRoute)
		}
		for _, vendor := range tier {
			if _, ok := snap.Vendors[vendor]; !ok {
				return core.Errorf(core.ErrInvalid, "tier %d: %q is not a vendor of project %s: list them with bobr list vendor", i+1, vendor, project)
			}
			if seen[vendor] {
				return core.Errorf(core.ErrInvalid, "tier %d: vendor %s is named twice; a route names each vendor once", i+1, vendor)
			}
			seen[vendor] = true
		}
	}
	return nil
}

// importListing is the listing whose id vendor is sent for identity: one of the vendor's listings matched to the
// identity and not gone. Of several, the one at the id of the identity's offer at the vendor's catalog provider,
// else the first by id. A listing matched to no identity, or to another one, never counts.
func importListing(listings []core.Listing, offers []core.Offer, vc *core.VendorCatalog, vendor, identity string) (core.Listing, bool) {
	var found []core.Listing
	for _, l := range listings {
		if l.Vendor == vendor && l.ModelID == identity && l.GoneSince.IsZero() {
			found = append(found, l)
		}
	}
	if len(found) == 0 {
		return core.Listing{}, false
	}
	slices.SortFunc(found, func(a, b core.Listing) int { return strings.Compare(a.VendorModel, b.VendorModel) })
	if vc != nil && vc.Provider != "" {
		for _, l := range found {
			if slices.ContainsFunc(offers, func(o core.Offer) bool {
				return o.Provider == vc.Provider && (o.ProviderModel == l.VendorModel || o.ProviderModel == l.BaseID)
			}) {
				return l, true
			}
		}
	}
	return found[0], true
}

// importPrices sets spec's prices by import's rule. The builder's own composition fits a model built from an old
// one: a vendor with no catalog or listing price carries the old model's, and the model takes the first vendor's.
// Import has no old model, so such a vendor has none, and the model takes the first vendor's that has one. Each
// vendor's price is still the builder's rule (buildPrice): its offer's, else its listing's; a catalog price the
// source did not date takes the UTC date its offer was fetched.
func importPrices(spec *core.ModelSpec, snap *core.Snapshot, offers []core.Offer, listed map[string]core.Listing) {
	prices := map[string]*core.Price{}
	var first *core.Price
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			vc := snap.Vendors[rv.Vendor].Catalog
			offer, hasOffer := importOffer(offers, vc, listed[rv.Vendor])
			p := buildPrice(vc, offer, hasOffer, listed[rv.Vendor], core.ModelSpec{}, core.RouteVendor{})
			if p.Source == "carried" { // nothing to carry from: no price
				continue
			}
			if p.Source == "catalog" && p.AsOf == "" && !offer.FetchedAt.IsZero() {
				p.AsOf = offer.FetchedAt.UTC().Format(time.DateOnly)
			}
			prices[rv.Vendor] = &p
			if first == nil {
				first = &p
			}
		}
	}
	spec.Price = core.Price{}
	if first != nil {
		spec.Price = *first
	}
	for ti := range spec.Route {
		for vi := range spec.Route[ti].Vendors {
			rv := &spec.Route[ti].Vendors[vi]
			rv.Price = nil
			if p := prices[rv.Vendor]; p != nil && !reflect.DeepEqual(*p, spec.Price) {
				rv.Price = p
			}
		}
	}
}

// importOffer is the offer the builder reads for a vendor: its catalog provider's offer at the id its listing
// matched, else that provider's first offer for the identity.
func importOffer(offers []core.Offer, vc *core.VendorCatalog, l core.Listing) (core.Offer, bool) {
	if vc == nil || vc.Provider == "" {
		return core.Offer{}, false
	}
	id := l.BaseID
	if id == "" {
		id = l.VendorModel
	}
	first := -1
	for i, o := range offers {
		if o.Provider != vc.Provider {
			continue
		}
		if o.ProviderModel == id {
			return o, true
		}
		if first < 0 {
			first = i
		}
	}
	if first >= 0 {
		return offers[first], true
	}
	return core.Offer{}, false
}
