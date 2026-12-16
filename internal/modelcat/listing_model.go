// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListingModel names an id a vendor of the project lists, and how to build a model for it.
type ListingModel struct {
	Vendor      string // a vendor of the project
	VendorModel string // an id the vendor lists now (a live listing)
	Name        string // the new model's name; "" makes one from the id
	From        string // a model of the project to copy; "" builds one from the catalog
}

// BuiltModel is a model ModelFromListing built and did not write.
type BuiltModel struct {
	Name string
	Spec core.ModelSpec
	// PriceConfirmed is true when what calls at the vendor bill is the catalog's price (source catalog) or the
	// listing's (source listing); false when it was copied from From (source carried), or there is none.
	PriceConfirmed bool
}

// ModelFromListing builds a new registry model for in.VendorModel at in.Vendor. It writes nothing. With From, it is
// From copied as the family builder copies a model (buildSpecFrom): no aliases, no family, the id sent at the vendor,
// another vendor kept only when it lists the same id. Without it, one entry at the vendor (listingTypes). Prices are
// buildPrice's. Errors: ErrNotFound (no vendor, or the id is not listed now), ErrInvalid, ErrExists (the name).
func (s *Service) ModelFromListing(ctx context.Context, project string, in ListingModel) (BuiltModel, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return BuiltModel{}, err
	}
	if _, ok := snap.Vendors[in.Vendor]; !ok {
		return BuiltModel{}, core.Errorf(core.ErrNotFound, "vendor %s does not exist", in.Vendor)
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return BuiltModel{}, err
	}
	l, ok := liveListing(listings, in.Vendor, in.VendorModel)
	if !ok {
		return BuiltModel{}, core.Errorf(core.ErrNotFound, "%s does not list %s now: bobr catalog listings --vendor %s shows what it lists",
			in.Vendor, in.VendorModel, in.Vendor)
	}
	name, err := listingName(snap, in)
	if err != nil {
		return BuiltModel{}, err
	}
	var m core.CatalogModel
	var offers []core.Offer
	if l.ModelID != "" {
		if m, err = s.store.GetCatalogModel(ctx, l.ModelID); err != nil {
			return BuiltModel{}, err
		}
		if offers, err = s.store.OffersFor(ctx, "", l.ModelID); err != nil {
			return BuiltModel{}, err
		}
	}
	listed := map[string]core.Listing{in.Vendor: l}
	from := core.ModelSpec{Types: listingTypes(m), Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: in.Vendor}}}}}
	if in.From != "" {
		if from, ok = snap.Models[in.From]; !ok {
			return BuiltModel{}, core.Errorf(core.ErrInvalid, "from names model %s, which does not exist", in.From)
		}
		if _, ok := routeVendor(from, in.Vendor); !ok {
			return BuiltModel{}, core.Errorf(core.ErrInvalid,
				"model %s has no route entry at %s: leave from empty to build the model from the catalog", in.From, in.Vendor)
		}
		for _, tier := range from.Route {
			for _, rv := range tier.Vendors {
				if other, ok := liveListing(listings, rv.Vendor, in.VendorModel); ok && rv.Vendor != in.Vendor {
					listed[rv.Vendor] = other
				}
			}
		}
	}
	spec, err := buildSpecFrom(snap, from, m, listed, offers)
	if err != nil {
		return BuiltModel{}, err
	}
	if in.From == "" {
		importPrices(&spec, snap, offers, listed) // no model to carry a price from: none, not an empty carried one
	}
	p, _ := PriceAt(spec, in.Vendor)
	return BuiltModel{Name: name, Spec: spec, PriceConfirmed: factsFollowed(p.Source)}, nil
}

// listingName is in.Name, valid and free; else the id lower-cased, each byte a name refuses made "-", leading "-._"
// dropped, cut to 128; else "<name>-<vendor>" when a model or family has it; else ErrExists.
func listingName(snap *core.Snapshot, in ListingModel) (string, error) {
	taken := func(n string) bool {
		_, model := snap.Models[n]
		_, family := snap.Families[n]
		return model || family
	}
	if in.Name != "" {
		switch {
		case !core.ValidName(in.Name):
			return "", core.Errorf(core.ErrInvalid, "the model name %q is not valid: use 1 to 128 of a-z, 0-9, '.', '_' and '-'", in.Name)
		case taken(in.Name):
			return "", core.Errorf(core.ErrExists, "a model or a family is named %s: pick another name", in.Name)
		}
		return in.Name, nil
	}
	b := []byte(strings.ToLower(in.VendorModel))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			b[i] = '-'
		}
	}
	name := strings.TrimLeft(string(b), "-._")
	name = name[:min(len(name), 128)]
	if !core.ValidName(name) {
		return "", core.Errorf(core.ErrInvalid, "%q makes no model name: give the new model a name", in.VendorModel)
	}
	if !taken(name) {
		return name, nil
	}
	if alt := name + "-" + in.Vendor; core.ValidName(alt) && !taken(alt) {
		return alt, nil
	}
	return "", core.Errorf(core.ErrExists, "models %s and %s-%s exist: give the new model a name", name, name, in.Vendor)
}

// listingTypes is chat, image, speech or video for each output modality of m capabilityNeeds names; else chat.
func listingTypes(m core.CatalogModel) []core.OperationType {
	var out []core.OperationType
	for _, t := range []core.OperationType{core.TypeChat, core.TypeImage, core.TypeSpeech, core.TypeVideo} {
		if slices.Contains(m.OutputModalities, capabilityNeeds[t].modality) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return []core.OperationType{core.TypeChat}
	}
	return out
}

// liveListing is vendor's listing of id among listings that is not gone.
func liveListing(listings []core.Listing, vendor, id string) (core.Listing, bool) {
	for _, l := range listings {
		if l.Vendor == vendor && l.VendorModel == id && l.GoneSince.IsZero() {
			return l, true
		}
	}
	return core.Listing{}, false
}

// routedAt is the first model of snap, by name, whose route sends id at vendor; "" when none.
func routedAt(snap *core.Snapshot, vendor, id string) string {
	return routedAtOther(snap, vendor, id, "")
}

// routedAtOther is the first model of snap other than except, by name, whose route sends id at vendor; "" when none.
func routedAtOther(snap *core.Snapshot, vendor, id, except string) string {
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		if name == except {
			continue
		}
		for _, tier := range snap.Models[name].Route {
			for _, rv := range tier.Vendors {
				if rv.Vendor == vendor && rv.VendorModel == id {
					return name
				}
			}
		}
	}
	return ""
}

// OwnRate reports whether rv bills a rate of its own that the catalog's one standard price does not give: an entry
// with a price of its own on the batch or flex lane, at a service tier, or at a speed. A build carries such a price
// (buildPrice), the catalog's automatic write never moves it, and Apply price leaves it as it is (WithPrice).
func OwnRate(rv core.RouteVendor) bool {
	return rv.Price != nil && (rv.LaneOf() != core.LaneSync || rv.ServiceTier != "" || rv.Speed != "")
}

// WithPrice answers spec with p as what calls at vendor bill, and whether anything changed. Each route entry at
// vendor with a price of its own takes p, except one with a rate of its own (OwnRate: the batch or flex lane, a
// service tier, a speed), which keeps it: p is the vendor's standard price. The model's own price takes p when an
// entry at vendor bills at it and no entry at another vendor does; when one does, each entry at vendor that bills at
// the model's price takes p as its own. Other vendors' bills never change. spec is not changed: the answer has its
// own route.
func WithPrice(spec core.ModelSpec, vendor string, p core.Price) (core.ModelSpec, bool) {
	p.UnitRules = slices.Clone(p.UnitRules)
	shared, atVendor := false, false // an entry at another vendor, and one at vendor, bills at the model's price
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if rv.Price == nil {
				shared = shared || rv.Vendor != vendor
				atVendor = atVendor || rv.Vendor == vendor
			}
		}
	}
	out, changed := spec, false
	out.Route = make([]core.Tier, len(spec.Route))
	for i, tier := range spec.Route {
		tier.Vendors = slices.Clone(tier.Vendors)
		for j := range tier.Vendors {
			rv := &tier.Vendors[j]
			if rv.Vendor == vendor && !OwnRate(*rv) && (rv.Price != nil || shared) && !reflect.DeepEqual(rv.PriceOf(spec.Price), p) {
				own := p
				rv.Price, changed = &own, true
			}
		}
		out.Route[i] = tier
	}
	if atVendor && !shared && !reflect.DeepEqual(spec.Price, p) {
		out.Price, changed = p, true
	}
	return out, changed
}

// PriceAt is the price calls at the first route entry at vendor bill: its own price, else the model's. false when
// no entry of the route is at vendor.
func PriceAt(spec core.ModelSpec, vendor string) (core.Price, bool) {
	rv, ok := routeVendor(spec, vendor)
	if !ok {
		return core.Price{}, false
	}
	return rv.PriceOf(spec.Price), true
}
