// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The status of an id a vendor lists, as VendorListedModels decides it (GET /admin/v1/upstream/vendors/{name}/models).
const (
	ListedNew          = "new"
	ListedInUse        = "in_use"
	ListedAvailable    = "available"
	ListedPriceChanged = "price_changed"
	ListedRetiring     = "retiring"
	ListedGone         = "gone"
)

const listedNewFor = 7 * 24 * time.Hour // how long an id counts as new after the vendor first lists it

// VendorListedModel is one id a vendor lists or listed.
type VendorListedModel struct {
	ID            string      `json:"id"`
	Model         string      `json:"model"`  // the first model, by name, whose route sends the id at the vendor; "" when none
	Status        string      `json:"status"` // one of the Listed* statuses
	FirstSeen     time.Time   `json:"first_seen"`
	Price         *core.Price `json:"price"`          // the offer's at the vendor's catalog provider; nil when none
	ContextWindow int         `json:"context_window"` // the offer's; 0 when unknown
}

// VendorListedModelList is every id a vendor lists or listed, by id, and why bobr does not list it when it does not.
type VendorListedModelList struct {
	Vendor    string              `json:"vendor"`
	ListedAt  *time.Time          `json:"listed_at"` // the newest time a list held one of its ids; nil when never listed
	Models    []VendorListedModel `json:"models"`
	NotListed string              `json:"not_listed,omitempty"` // why bobr does not list the vendor (NotListedReason); "" when it does
}

// VendorListedModels lists every id vendor lists or listed, by id, each with the first status that holds: gone;
// retiring (the offer or the listing names a retire date today or later); price_changed (a model sends it there and
// the offer's price differs from PriceAt in an amount); in_use; new (first listed under 7 days ago); available.
func (s *Service) VendorListedModels(ctx context.Context, project, vendor string) (VendorListedModelList, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return VendorListedModelList{}, err
	}
	vs, ok := snap.Vendors[vendor]
	if !ok {
		return VendorListedModelList{}, core.Errorf(core.ErrNotFound, "vendor %s does not exist", vendor)
	}
	listings, err := s.store.ListListings(ctx, project, vendor)
	if err != nil {
		return VendorListedModelList{}, err
	}
	offers := map[string]core.Offer{}       // the vendor's catalog provider's offers, by provider model
	identities := map[string][]core.Offer{} // and by identity, each identity's by provider model
	if vs.Catalog != nil && vs.Catalog.Provider != "" {
		list, err := s.store.OffersFor(ctx, vs.Catalog.Provider, "")
		if err != nil {
			return VendorListedModelList{}, err
		}
		for _, o := range list {
			offers[o.ProviderModel] = o
			identities[o.ModelID] = append(identities[o.ModelID], o)
		}
	}
	now := s.clock.Now().UTC()
	today := now.Format(time.DateOnly)
	out := VendorListedModelList{Vendor: vendor, Models: []VendorListedModel{}, NotListed: NotListedReason(vs)}
	for _, l := range listings {
		if out.ListedAt == nil || l.LastSeen.After(*out.ListedAt) {
			at := l.LastSeen
			out.ListedAt = &at
		}
		o, hasOffer := offers[cmp.Or(l.BaseID, l.VendorModel)]
		if l.ModelID != "" { // the offer ModelFromListing prices the id at, for an id an admin mapped too
			o, hasOffer = capabilityOffer(snap, identities[l.ModelID], vendor, l)
		}
		row := VendorListedModel{ID: l.VendorModel, Model: routedAt(snap, vendor, l.VendorModel), FirstSeen: l.FirstSeen,
			ContextWindow: cmp.Or(o.ContextWindow, o.Capabilities.ContextWindow)}
		if hasOffer && priced(o.Price) {
			p := o.Price
			row.Price = &p
		}
		var facts struct {
			RetiresAt string `json:"retires_at"`
		}
		_ = json.Unmarshal(l.Facts, &facts) // no facts: no date
		billed, _ := PriceAt(snap.Models[row.Model], vendor)
		switch {
		case !l.GoneSince.IsZero():
			row.Status = ListedGone
		case o.RetiresAt >= today || facts.RetiresAt >= today: // "" is no date: never today or later
			row.Status = ListedRetiring
		case row.Model != "" && row.Price != nil && len(factsAmountChanges("", billed, *row.Price)) > 0:
			row.Status = ListedPriceChanged
		case row.Model != "":
			row.Status = ListedInUse
		case now.Sub(l.FirstSeen) < listedNewFor:
			row.Status = ListedNew
		default:
			row.Status = ListedAvailable
		}
		out.Models = append(out.Models, row)
	}
	return out, nil
}
