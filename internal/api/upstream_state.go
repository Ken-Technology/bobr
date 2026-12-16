// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// Upstream state: where each model of the project stands with what its vendors and the catalog say, and how
// many upstream items the last 30 days brought.

// Upstream states of a model, the first that holds, and how its price is kept.
const (
	upstreamRetiring     = "retiring"
	upstreamNewerVersion = "newer_version"
	upstreamPriceChanged = "price_changed"
	upstreamUpToDate     = "up_to_date"

	priceFollows      = "follows"
	priceNotConfirmed = "not_confirmed"
	priceSetByHand    = "set_by_hand"
	priceNone         = "none"
)

// upstreamStatsDays is the window of GET /admin/v1/upstream/stats.
const upstreamStatsDays = 30

// upstreamRetiringDays is how far ahead a model reads retiring: as the inbox's catRetiringDays
// (internal/inbox/catalog_kinds.go), so a model that reads retiring has its item there.
const upstreamRetiringDays = 90

// upstreamRuleKinds are the kinds a rule (ask, auto or ignore) governs, in the order the stats list them.
var upstreamRuleKinds = []string{core.InboxPriceChange, core.InboxNewVersion, core.InboxNewModel, core.InboxLimitsChange}

// ModelUpstreamState is one model of the project and where it stands upstream.
type ModelUpstreamState struct {
	Model       string `json:"model"`
	State       string `json:"state"`        // retiring, newer_version, price_changed or up_to_date
	ItemID      string `json:"item_id"`      // the open inbox item behind newer_version or price_changed; "" otherwise, and for a version already added
	RetiresAt   string `json:"retires_at"`   // YYYY-MM-DD when retiring; "" otherwise
	Newer       string `json:"newer"`        // the vendor's newer id when newer_version; "" otherwise
	Vendor      string `json:"vendor"`       // the vendor that lists the newer id when newer_version; "" otherwise
	NewModel    string `json:"new_model"`    // the model, other than this one, that sends the newer id there; "" when none
	Price       string `json:"price"`        // follows, not_confirmed, set_by_hand or none
	PriceVendor string `json:"price_vendor"` // the first route entry's vendor when follows or not_confirmed; "" otherwise
}

// ModelUpstreamStateList is the answer of GET /admin/v1/upstream/models.
type ModelUpstreamStateList struct {
	Models []ModelUpstreamState `json:"models"`
}

// UpstreamKindStats is one kind's items updated in the window, each counted once by where it stands, so Seen is the
// sum of the rest. Dismissed is a person's dismissal; ClosedByBobr is an item bobr closed itself (no resolver).
type UpstreamKindStats struct {
	Kind         string `json:"kind"`
	Seen         int    `json:"seen"`
	Waiting      int    `json:"waiting"`
	Applied      int    `json:"applied"`
	AutoApplied  int    `json:"auto_applied"`
	Dismissed    int    `json:"dismissed"`
	ClosedByBobr int    `json:"closed_by_bobr"`
	Undone       int    `json:"undone"`
}

// UpstreamStats is the answer of GET /admin/v1/upstream/stats.
type UpstreamStats struct {
	Days  int                 `json:"days"`
	Kinds []UpstreamKindStats `json:"kinds"`
}

// UpstreamVendorList is the answer of GET /admin/v1/upstream/vendors.
type UpstreamVendorList struct {
	Vendors []core.UpstreamVendorSeen `json:"vendors"`
}

// upstreamModels is GET /admin/v1/upstream/models: each model of the project, by name, with its upstream state.
func (a *API) upstreamModels(w http.ResponseWriter, r *http.Request) {
	ctx, project := r.Context(), principal(r).Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// With no catalog service, no model is retiring and none counts as in use. A model is retiring as the inbox lists
	// it: within 90 days, and while something names it.
	retiring, inUse := map[string]string{}, map[string]bool{}
	if a.p.Catalog != nil {
		ret, err := a.p.Catalog.Retiring(ctx, project, upstreamRetiringDays)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		for _, m := range ret.Models {
			if len(m.NamedBy) > 0 {
				retiring[m.Model] = m.RetiresAt
			}
		}
		if inUse, err = a.p.Catalog.InUse(ctx, project); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	open, err := a.p.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, States: []string{core.InboxOpen},
		Kinds: []string{core.InboxNewVersion, core.InboxPriceChange}})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The list is the most recently updated first, so the first item of a kind and model is its newest.
	newer, priced := map[string]core.InboxItem{}, map[string]core.InboxItem{}
	for _, it := range open {
		byModel := priced
		if it.Kind == core.InboxNewVersion {
			byModel = newer
		}
		if _, ok := byModel[it.Model]; !ok && it.Model != "" {
			byModel[it.Model] = it
		}
	}
	// A newer version a person or bobr added, or that bobr closed once a model sent its id, keeps the model behind
	// while something still names it and a model other than it sends the newer id: until its operations move. No item
	// waits for it. A person's dismissal never counts. Newest first, so the first of a model is its newest.
	if len(inUse) > 0 {
		added, err := a.p.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, Kinds: []string{core.InboxNewVersion},
			States: []string{core.InboxApplied, core.InboxAutoApplied, core.InboxDismissed}})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		for _, it := range added {
			if _, ok := newer[it.Model]; ok || !inUse[it.Model] || (it.State == core.InboxDismissed && it.ResolvedBy != "") {
				continue
			}
			if at := modelcat.RoutedAtOther(snap, it.Vendor, it.VendorModel, it.Model); at != "" {
				newer[it.Model] = it
			}
		}
	}
	out := ModelUpstreamStateList{Models: []ModelUpstreamState{}}
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		m := ModelUpstreamState{Model: name, State: upstreamUpToDate}
		if at, ok := retiring[name]; ok {
			m.State, m.RetiresAt = upstreamRetiring, at
		} else if it, ok := newer[name]; ok {
			m.State, m.Newer, m.Vendor = upstreamNewerVersion, it.VendorModel, it.Vendor
			if it.State == core.InboxOpen {
				m.ItemID = it.ID
			}
			if at := modelcat.RoutedAtOther(snap, it.Vendor, it.VendorModel, name); at != "" {
				m.NewModel = at
			}
		} else if it, ok := priced[name]; ok {
			m.State, m.ItemID = upstreamPriceChanged, it.ID
		}
		m.Price, m.PriceVendor = upstreamPrice(snap.Models[name])
		out.Models = append(out.Models, m)
	}
	writeJSON(w, http.StatusOK, out)
}

// upstreamPrice is how the price calls at a model's first route entry bill is kept, and that entry's vendor when
// it follows a vendor or is not confirmed yet.
func upstreamPrice(spec core.ModelSpec) (label, vendor string) {
	if len(spec.Route) == 0 || len(spec.Route[0].Vendors) == 0 {
		return priceNone, ""
	}
	first := spec.Route[0].Vendors[0].Vendor
	p, ok := modelcat.PriceAt(spec, first)
	if !ok {
		p = spec.Price
	}
	amounts := p
	amounts.Source, amounts.SourceURL, amounts.AsOf = "", "", ""
	switch {
	case amounts.IsZero():
		return priceNone, ""
	case p.Source == "catalog" || p.Source == "listing":
		return priceFollows, first
	case p.Source == "carried":
		return priceNotConfirmed, first
	default: // "" or manual: a person set it
		return priceSetByHand, ""
	}
}

// upstreamStats is GET /admin/v1/upstream/stats: the last 30 days of each kind a rule governs.
func (a *API) upstreamStats(w http.ResponseWriter, r *http.Request) {
	project := principal(r).Project
	since := a.p.Clock.Now().Add(-upstreamStatsDays * 24 * time.Hour)
	counts, err := a.p.Store.CountInboxOutcomes(r.Context(), project, since)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	out := UpstreamStats{Days: upstreamStatsDays, Kinds: []UpstreamKindStats{}}
	for _, kind := range upstreamRuleKinds {
		byState := counts[kind] // nil for a kind with no rows: every count of it is 0
		k := UpstreamKindStats{Kind: kind, Waiting: byState[core.InboxOpen], Applied: byState[core.InboxApplied],
			AutoApplied: byState[core.InboxAutoApplied], Dismissed: byState[core.InboxDismissed],
			ClosedByBobr: byState[core.InboxClosedByBobr], Undone: byState[core.InboxUndone]}
		for _, n := range byState {
			k.Seen += n
		}
		out.Kinds = append(out.Kinds, k)
	}
	writeJSON(w, http.StatusOK, out)
}

// upstreamVendors is GET /admin/v1/upstream/vendors: each vendor of the project, by name, with the newest stored
// item of the kinds a rule governs that names it, in any state. A vendor with none has its name alone.
func (a *API) upstreamVendors(w http.ResponseWriter, r *http.Request) {
	ctx, project := r.Context(), principal(r).Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	seen, err := a.p.Store.LatestVendorChanges(ctx, project, upstreamRuleKinds)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	byVendor := make(map[string]core.UpstreamVendorSeen, len(seen))
	for _, s := range seen {
		byVendor[s.Vendor] = s
	}
	out := UpstreamVendorList{Vendors: []core.UpstreamVendorSeen{}}
	for _, name := range slices.Sorted(maps.Keys(snap.Vendors)) {
		s, ok := byVendor[name]
		if !ok {
			s = core.UpstreamVendorSeen{Vendor: name}
		}
		out.Vendors = append(out.Vendors, s)
	}
	writeJSON(w, http.StatusOK, out)
}
