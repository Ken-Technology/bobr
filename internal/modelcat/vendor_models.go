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

// listedRetiringDays is how far ahead a listed id reads retiring: as the model states' upstreamRetiringDays
// (internal/api/upstream_state.go) and the inbox's retirements.
const listedRetiringDays = 90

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

// VendorListedModels lists every id vendor lists or listed, by id, each with the first status that holds, by the rules
// of the model states (GET /admin/v1/upstream/models): gone; retiring (a model something names sends the id, and the
// offer or the listing names a retire date at most 90 days away, past dates included); price_changed (a model sends
// the id and an open price_change item at the vendor names that model); in_use; new (first listed under 7 days ago);
// available.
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
	overrides, err := retiringOverrides(ctx, s.store, project)
	if err != nil {
		return VendorListedModelList{}, err
	}
	open, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, Vendor: vendor, States: []string{core.InboxOpen},
		Kinds: []string{core.InboxPriceChange}})
	if err != nil {
		return VendorListedModelList{}, err
	}
	waiting := map[string]bool{} // the models a price item waits for at vendor
	for _, it := range open {
		waiting[it.Model] = true
	}
	now := s.clock.Now().UTC()
	limit := now.AddDate(0, 0, listedRetiringDays).Format(time.DateOnly)
	soon := func(date string) bool { return date != "" && date <= limit } // past dates included, as Retiring counts them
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
		switch {
		case !l.GoneSince.IsZero():
			row.Status = ListedGone
		case row.Model != "" && (soon(o.RetiresAt) || soon(facts.RetiresAt)) && len(retireNamedBy(snap, overrides, row.Model)) > 0:
			row.Status = ListedRetiring
		case row.Model != "" && waiting[row.Model]:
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
