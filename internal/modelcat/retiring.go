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
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The retirement map: each model of a project whose identity or route offer retires soon, what names it, what it
// cost in the last 30 days, and the member of its catalog family a route vendor serves that it should move to.

// Retiring is the answer of GET /admin/v1/catalog/retiring.
type Retiring struct {
	WithinDays int             `json:"within_days"`
	Models     []RetiringModel `json:"models"`
}

// RetiringModel is one model of the project that retires within the window, or retired already.
type RetiringModel struct {
	Model     string             `json:"model"`
	Catalog   string             `json:"catalog"`    // the identity, "" when unknown
	RetiresAt string             `json:"retires_at"` // YYYY-MM-DD, UTC
	DaysLeft  int                `json:"days_left"`  // 0 today, negative when past
	Source    string             `json:"source"`     // "offer demo-a/swift-2" or "identity acme/swift-2"
	NamedBy   []RetiringRef      `json:"named_by"`
	Calls     int64              `json:"calls"` // the model's calls in the last 30 days
	SpendUSD  float64            `json:"spend_usd"`
	Successor *RetiringSuccessor `json:"successor"` // null when no member to move to is served
}

// RetiringRef is one registry object that names a model.
type RetiringRef struct {
	Kind     string   `json:"kind"`                // operation, variant, override, group, settings, family
	Name     string   `json:"name"`                // a variant is "<operation>/<variant>", settings is "project"
	Calls    *int64   `json:"calls,omitempty"`     // operations only: its calls in the last 30 days
	SpendUSD *float64 `json:"spend_usd,omitempty"` // operations only
}

// RetiringSuccessor is the member of the retiring identity's catalog family a route vendor serves that the model
// should move to: the successor the catalog names, else the newest one that keeps the model's capabilities.
type RetiringSuccessor struct {
	Identity        string   `json:"identity"`
	Model           string   `json:"model"`             // the project's model that is it, "" when none
	DeltaMonthlyUSD *float64 `json:"delta_monthly_usd"` // null when unknown
	Unknown         string   `json:"unknown,omitempty"` // why it is unknown
	// Rule is the rule that picked it, for the model.retiring text: "named" (an offer of the retiring identity names
	// it as its successor) or "newest" (the newest served ga member that keeps the model's capabilities). The
	// retirement map does not show it.
	Rule string `json:"-"`
}

// retiringDays is how far back a model's and an operation's calls and spend are read.
const retiringDays = 30

// retiringKinds orders the kinds of named_by.
var retiringKinds = map[string]int{"operation": 0, "variant": 1, "override": 2, "group": 3, "settings": 4, "family": 5}

// Retiring answers the models of project whose earliest retire date is at most withinDays days away, past dates
// included, soonest first, then by name. A date counts from each offer of the model's identity at the catalog
// provider of a vendor in its route, and from the identity itself. withinDays is 1 to 3650.
func (s *Service) Retiring(ctx context.Context, project string, withinDays int) (Retiring, error) {
	return s.retiring(ctx, project, withinDays, nil)
}

// InUse answers the models of project that something in the registry names (an operation, variant, override, group,
// the defaults or a family), as the retirement map and the newer-version step count a model in use.
func (s *Service) InUse(ctx context.Context, project string) (map[string]bool, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	overrides, err := retiringOverrides(ctx, s.store, project)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for name := range snap.Models {
		if len(retireNamedBy(snap, overrides, name)) > 0 {
			out[name] = true
		}
	}
	return out, nil
}

// retiring is Retiring with only the models keep takes, from their model, date and days left (nil takes every
// model): the successor and the spend, which cost reads, are found only for those.
func (s *Service) retiring(ctx context.Context, project string, withinDays int, keep func(RetiringModel) bool) (Retiring, error) {
	if withinDays < 1 || withinDays > 3650 {
		return Retiring{}, core.Errorf(core.ErrInvalid, "within_days must be a whole number from 1 to 3650")
	}
	now := s.clock.Now().UTC()
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return Retiring{}, err
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return Retiring{}, err
	}
	overrides, err := retiringOverrides(ctx, s.store, project)
	if err != nil {
		return Retiring{}, err
	}

	r := &retiringRead{s: s, snap: snap, listings: map[string]core.Listing{}, offers: map[string][]core.Offer{},
		idents: map[string]*core.CatalogModel{}, members: map[string][]core.CatalogModel{}}
	for _, l := range listings {
		r.listings[l.Vendor+"\x00"+l.VendorModel] = l
	}
	r.all = listings

	out := Retiring{WithinDays: withinDays, Models: []RetiringModel{}}
	today := retiringDate(now)
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		spec := snap.Models[name]
		at, identity, source, err := r.retireDate(ctx, spec)
		if err != nil {
			return Retiring{}, err
		}
		if at.IsZero() {
			continue
		}
		days := int(at.Sub(today).Hours() / 24)
		if days > withinDays {
			continue
		}
		m := RetiringModel{Model: name, Catalog: identity, RetiresAt: at.Format(time.DateOnly), DaysLeft: days, Source: source}
		if keep != nil && !keep(m) {
			continue
		}
		m.NamedBy = retireNamedBy(snap, overrides, name)
		if m.Successor, err = r.successor(ctx, project, name, spec, identity, source); err != nil {
			return Retiring{}, err
		}
		out.Models = append(out.Models, m)
	}
	if len(out.Models) == 0 {
		return out, nil
	}

	since := now.Add(-retiringDays * 24 * time.Hour)
	byModel, err := retiringSpend(ctx, s.store, project, "model", since, now)
	if err != nil {
		return Retiring{}, err
	}
	byOperation, err := retiringSpend(ctx, s.store, project, "operation", since, now)
	if err != nil {
		return Retiring{}, err
	}
	for i := range out.Models {
		m := &out.Models[i]
		row := byModel[m.Model]
		m.Calls, m.SpendUSD = row.Calls, row.CostUSD
		for j := range m.NamedBy {
			if ref := &m.NamedBy[j]; ref.Kind == "operation" {
				row := byOperation[ref.Name]
				ref.Calls, ref.SpendUSD = &row.Calls, &row.CostUSD
			}
		}
	}
	slices.SortStableFunc(out.Models, func(a, b RetiringModel) int {
		return cmp.Or(cmp.Compare(a.DaysLeft, b.DaysLeft), cmp.Compare(a.Model, b.Model))
	})
	return out, nil
}

// retiringDate is t's UTC date at midnight.
func retiringDate(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// retiringOverrides reads the project's live override objects, by name.
func retiringOverrides(ctx context.Context, st core.Store, project string) (map[string]core.OverrideSpec, error) {
	objs, err := st.ListObjects(ctx, project, core.KindOverride)
	if err != nil {
		return nil, err
	}
	out := make(map[string]core.OverrideSpec, len(objs))
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		var spec core.OverrideSpec
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			return nil, fmt.Errorf("override %s: %w", o.Name, err)
		}
		out[o.Name] = spec
	}
	return out, nil
}

// retiringSpend sums the project's calls and spend of [since, until) by model or by operation, by key. The rows
// past the limit (Others) and the total are left out.
func retiringSpend(ctx context.Context, st core.Store, project, by string, since, until time.Time) (map[string]core.SpendRow, error) {
	rows, err := st.Spend(ctx, project, core.SpendFilter{By: by, Since: since, Until: until, Limit: 1000})
	if err != nil {
		return nil, err
	}
	out := make(map[string]core.SpendRow, len(rows))
	for _, row := range rows {
		if !row.Others && !row.Total {
			out[row.Key] = row
		}
	}
	return out, nil
}

// retireNamedBy lists every registry object that names model directly: operations, variants, overrides, groups,
// the project's defaults and families whose current model it is, in that kind order, then by name. An object
// that names a family is not listed: the family is.
func retireNamedBy(snap *core.Snapshot, overrides map[string]core.OverrideSpec, model string) []RetiringRef {
	refs := []RetiringRef{}
	add := func(kind, name string) { refs = append(refs, RetiringRef{Kind: kind, Name: name}) }
	for name, op := range snap.Operations {
		if op.Settings.Model == model {
			add("operation", name)
		}
		for _, v := range op.Variants {
			if v.Settings.Model == model {
				add("variant", name+"/"+v.Name)
			}
		}
	}
	for name, o := range overrides {
		if o.Settings.Model == model {
			add("override", name)
		}
	}
	for name, g := range snap.Groups {
		if g.Settings.Model == model {
			add("group", name)
		}
	}
	if snap.Settings.Defaults.Model == model {
		add("settings", "project")
	}
	for name, f := range snap.Families {
		if f.Current == model {
			add("family", name)
		}
	}
	slices.SortFunc(refs, func(a, b RetiringRef) int {
		return cmp.Or(cmp.Compare(retiringKinds[a.Kind], retiringKinds[b.Kind]), cmp.Compare(a.Name, b.Name))
	})
	return refs
}

// retiringRead is what one Retiring call reads once and caches: the project's listings, and the offers, the
// identities and the family members it met.
type retiringRead struct {
	s        *Service
	snap     *core.Snapshot
	all      []core.Listing
	listings map[string]core.Listing        // by vendor + "\x00" + vendor model
	offers   map[string][]core.Offer        // by identity
	idents   map[string]*core.CatalogModel  // by identity; nil when the catalog has none
	members  map[string][]core.CatalogModel // by catalog family
}

// identity reads one identity, nil when the catalog does not have it. A store method that is not built yet is
// an error, passed up as it is.
func (r *retiringRead) identity(ctx context.Context, id string) (*core.CatalogModel, error) {
	if m, ok := r.idents[id]; ok {
		return m, nil
	}
	m, err := r.s.store.GetCatalogModel(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		return nil, err
	case errors.Is(err, core.ErrNotFound):
		r.idents[id] = nil
		return nil, nil
	case err != nil:
		return nil, err
	}
	r.idents[id] = &m
	return &m, nil
}

// retiringRouteVendors is the set of vendors in spec's route.
func retiringRouteVendors(spec core.ModelSpec) map[string]bool {
	out := map[string]bool{}
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			out[rv.Vendor] = true
		}
	}
	return out
}

// retireDate is a model's earliest retire date, the identity it belongs to and where it was read; a zero time
// when none is known. Each route entry's identity is the model's catalog, else the identity its listing matched.
// For each identity, the retire dates of its offers at a route vendor's catalog provider count, and the
// identity's own (retires_at in its facts) when it has one.
func (r *retiringRead) retireDate(ctx context.Context, spec core.ModelSpec) (at time.Time, identity, source string, err error) {
	providers := map[string]bool{}
	var ids []string
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if v, ok := r.snap.Vendors[rv.Vendor]; ok && v.Catalog != nil && v.Catalog.Provider != "" {
				providers[v.Catalog.Provider] = true
			}
			id := spec.Catalog
			if id == "" {
				id = r.listings[rv.Vendor+"\x00"+rv.VendorModel].ModelID
			}
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	consider := func(date, id, from string) {
		d, perr := time.Parse(time.DateOnly, date)
		if perr != nil || !at.IsZero() && !d.Before(at) {
			return
		}
		at, identity, source = d, id, from
	}
	for _, id := range ids {
		offers, ok := r.offers[id]
		if !ok {
			if offers, err = r.s.store.OffersFor(ctx, "", id); err != nil {
				return time.Time{}, "", "", err
			}
			r.offers[id] = offers
		}
		for _, o := range offers {
			if o.RetiresAt != "" && providers[o.Provider] {
				consider(o.RetiresAt, id, "offer "+o.Provider+"/"+o.ProviderModel)
			}
		}
		m, err := r.identity(ctx, id)
		if err != nil {
			return time.Time{}, "", "", err
		}
		if m != nil && len(m.Facts) > 0 {
			var facts struct {
				RetiresAt string `json:"retires_at"`
			}
			if json.Unmarshal(m.Facts, &facts) == nil && facts.RetiresAt != "" {
				consider(facts.RetiresAt, id, "identity "+id)
			}
		}
	}
	return at, identity, source, nil
}

// successor is the member of identity's catalog family that model should move to; nil when there is none. Served
// means a vendor in spec's route lists it and the listing is not gone. The first served member a successor field of
// one of identity's offers at a route vendor's provider names wins, the retiring offer's (source) first: rule
// named. Else it is the newest ga member released after identity that is served and keeps the model's
// capabilities as gate 50 checks them: rule newest. Its model is the project's model that is it, and the monthly
// change is the estimate of moving model's calls to that model.
func (r *retiringRead) successor(ctx context.Context, project, model string, spec core.ModelSpec, identity, source string) (*RetiringSuccessor, error) {
	if identity == "" {
		return nil, nil
	}
	ident, err := r.identity(ctx, identity)
	if err != nil || ident == nil || ident.Family == "" {
		return nil, err
	}
	members, ok := r.members[ident.Family]
	if !ok {
		if members, err = r.s.store.FamilyMembers(ctx, ident.Family); err != nil {
			return nil, err
		}
		r.members[ident.Family] = members
	}
	vendors := retiringRouteVendors(spec)
	served := func(id string) bool {
		return id != ident.ID && slices.ContainsFunc(r.all, func(l core.Listing) bool { return l.ModelID == id && l.GoneSince.IsZero() && vendors[l.Vendor] })
	}
	var pick *core.CatalogModel
	rule := "named"
	for _, id := range r.namedSuccessors(spec, identity, source) {
		if i := slices.IndexFunc(members, func(m core.CatalogModel) bool { return m.ID == id }); i >= 0 && served(id) {
			pick = &members[i]
			break
		}
	}
	if pick == nil && ident.ReleaseDate != "" {
		rule = "newest"
		// Members come oldest release first, then by id: the last one that passes is the newest.
		for i := len(members) - 1; i >= 0; i-- {
			m := members[i]
			if m.Status != "ga" || m.ReleaseDate == "" || m.ReleaseDate <= ident.ReleaseDate || !served(m.ID) {
				continue
			}
			keeps, err := r.keepsCapabilities(ctx, spec, identity, m)
			if err != nil {
				return nil, err
			}
			if keeps {
				pick = &members[i]
				break
			}
		}
	}
	if pick == nil {
		return nil, nil
	}
	succ := &RetiringSuccessor{Identity: pick.ID, Rule: rule}
	for _, name := range slices.Sorted(maps.Keys(r.snap.Models)) {
		if r.snap.Models[name].Catalog == pick.ID {
			succ.Model = name
			break
		}
	}
	if succ.Model == "" {
		succ.Unknown = fmt.Sprintf("no model of this project is %s yet", pick.ID)
		return succ, nil
	}
	est, err := r.s.Estimator.Estimate(ctx, core.EstimateQuery{Project: project, From: model, To: succ.Model})
	if err != nil {
		return nil, err
	}
	if est.Unknown != "" || est.DeltaMonthlyUSD == nil {
		succ.Unknown = cmp.Or(est.Unknown, "monthly change unknown")
		return succ, nil
	}
	succ.DeltaMonthlyUSD = est.DeltaMonthlyUSD
	return succ, nil
}

// namedSuccessors are the successors identity's offers at the catalog provider of a vendor in spec's route name, the
// offer source names first ("offer <provider>/<provider model>", where the retire date was read).
func (r *retiringRead) namedSuccessors(spec core.ModelSpec, identity, source string) []string {
	providers := r.routeProviders(spec)
	var out []string
	for _, o := range r.offers[identity] {
		if o.Successor == "" || !providers[o.Provider] || slices.Contains(out, o.Successor) {
			continue
		}
		if source == "offer "+o.Provider+"/"+o.ProviderModel {
			out = slices.Insert(out, 0, o.Successor)
		} else {
			out = append(out, o.Successor)
		}
	}
	return out
}

// routeProviders is the set of catalog providers of the vendors in spec's route.
func (r *retiringRead) routeProviders(spec core.ModelSpec) map[string]bool {
	out := map[string]bool{}
	for vendor := range retiringRouteVendors(spec) {
		if v, ok := r.snap.Vendors[vendor]; ok && v.Catalog != nil && v.Catalog.Provider != "" {
			out[v.Catalog.Provider] = true
		}
	}
	return out
}

// keepsCapabilities reports whether member m keeps what gate 50 checks, against the model whose spec is spec and
// whose identity is identity: the modality each of its operation types needs, then tools, JSON schema and streaming
// when spec declares them or an offer of identity at a route vendor has them, read from the offers of the route
// vendors that serve m. A capability no such offer of m states is unknown, and kept.
func (r *retiringRead) keepsCapabilities(ctx context.Context, spec core.ModelSpec, identity string, m core.CatalogModel) (bool, error) {
	for _, typ := range spec.Types {
		need, ok := capabilityNeeds[typ]
		if !ok {
			continue
		}
		mods := m.OutputModalities
		if need.side == "input" {
			mods = m.InputModalities
		}
		if len(mods) > 0 && !slices.Contains(mods, need.modality) {
			return false, nil
		}
	}
	all, ok := r.offers[m.ID]
	if !ok {
		var err error
		if all, err = r.s.store.OffersFor(ctx, "", m.ID); err != nil {
			return false, err
		}
		r.offers[m.ID] = all
	}
	vendors := retiringRouteVendors(spec)
	var offers []core.Offer
	for _, l := range r.all {
		if l.ModelID != m.ID || !l.GoneSince.IsZero() || !vendors[l.Vendor] {
			continue
		}
		if o, ok := capabilityOffer(r.snap, all, l.Vendor, l); ok {
			offers = append(offers, o)
		}
	}
	// What the model has: what it declares, and what the catalog says its identity has on its route's vendors, as
	// gate 50 reads the current model. A model added by hand declares nothing.
	var from []core.Offer
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			l, ok := r.listings[rv.Vendor+"\x00"+rv.VendorModel]
			if !ok {
				l = core.Listing{VendorModel: rv.VendorModel}
			}
			if o, ok := capabilityOffer(r.snap, r.offers[identity], rv.Vendor, l); ok {
				from = append(from, o)
			}
		}
	}
	for _, c := range capabilityFlags {
		if (c.has(spec.Capabilities) || capabilityHas(from, c.has)) && capabilityLacks(offers, c.has) {
			return false, nil
		}
	}
	return true, nil
}
