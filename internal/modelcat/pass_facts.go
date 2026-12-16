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
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Pass 10, facts: after a run that ended ok, each registry model with a catalog identity takes the catalog's new
// prices and limits. Each route entry's new price follows the upstream rule of its vendor for price changes
// (core.UpstreamRule, kind price_change): auto writes it and lists it in the inbox with an undo, ask opens an inbox
// item and writes nothing, ignore does nothing (pass_facts_inbox.go). Only a price the catalog or a listing set, or a
// carried one, is ever written: a price with no source or source manual is a person's and is never written, and a
// vendor whose catalog prices are manual is never written. A change of an entry's price changes only that entry's
// bill. Each write is one audited write of the model by actor catalog, kind system; a change of an amount also sends
// one price.changed notice. For models with one of the catalog's prices, the limits follow the upstream rule for
// limits changes the same way, and a feature an offer stops or starts listing asks (pass_facts_limits.go). The pass
// makes no call.

func init() {
	registerPass(10, "facts", factsPass)
}

// factsReasonMax is the most characters a write's reason holds.
const factsReasonMax = 500

// factsFields are the amounts of a price, by the name a change gives them.
var factsFields = []struct {
	name string
	get  func(core.Price) float64
}{
	{"input", func(p core.Price) float64 { return p.Input }},
	{"cache_read", func(p core.Price) float64 { return p.CacheRead }},
	{"cache_write", func(p core.Price) float64 { return p.CacheWrite }},
	{"cache_write_long", func(p core.Price) float64 { return p.CacheWriteLong }},
	{"reasoning", func(p core.Price) float64 { return p.Reasoning }},
	{"output", func(p core.Price) float64 { return p.Output }},
	{"audio_input", func(p core.Price) float64 { return p.AudioInput }},
	{"image_input", func(p core.Price) float64 { return p.ImageInput }},
	{"audio_output", func(p core.Price) float64 { return p.AudioOutput }},
	{"image_output", func(p core.Price) float64 { return p.ImageOutput }},
	{"per_unit", func(p core.Price) float64 { return p.PerUnit }},
}

// factsFollowed reports whether a price source is the catalog's: catalog or listing.
func factsFollowed(source string) bool { return source == "catalog" || source == "listing" }

// factsDiffers reports whether two prices differ in an amount, the unit kind or the source. Where and when a
// price was read (source_url, as_of) alone is no change.
func factsDiffers(a, b core.Price) bool {
	for _, f := range factsFields {
		if f.get(a) != f.get(b) {
			return true
		}
	}
	return a.UnitKind != b.UnitKind || a.Source != b.Source
}

// factsAmountChanges is one change per amount that differs between before and after.
func factsAmountChanges(where string, before, after core.Price) []priceTextChange {
	var out []priceTextChange
	for _, f := range factsFields {
		if b, a := f.get(before), f.get(after); b != a {
			out = append(out, priceTextChange{Where: where, Field: f.name, Before: b, After: a})
		}
	}
	return out
}

// factsPass is pass 10. It runs only after a run that ended ok and was not a dry run. Models go one at a time, by
// name: an error on one is logged at warning with its name and the next goes on, and a version conflict skips the
// model until the next run. When it wrote, it refreshes the project's snapshot once.
func factsPass(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error {
	if rr == nil || rr.Run.Status != "ok" || opts.DryRun {
		return nil
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		if snap.Models[name].Catalog != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return err
	}
	f := &factsRun{s: s, project: project, snap: snap, rr: rr, live: map[[2]string]core.Listing{},
		offers: map[string][]core.Offer{}, identities: map[string]core.CatalogModel{}}
	for _, l := range listings {
		if l.GoneSince.IsZero() {
			f.live[[2]string{l.Vendor, l.VendorModel}] = l
		}
	}
	wrote := false
	for _, name := range names {
		if ctx.Err() != nil {
			break // shutting down: the models left wait for the next run
		}
		w, err := f.model(ctx, name)
		wrote = wrote || w
		switch {
		case err == nil:
		case errors.Is(err, core.ErrVersionConflict):
			s.log.Debug(fmt.Sprintf("model %s changed while its catalog facts were read; next run", name), "project", project,
				"model", name, "err", err)
		default:
			s.log.Warn("catalog facts not applied", "project", project, "model", name, "err", err)
		}
	}
	if wrote {
		if err := s.registry.Refresh(ctx, project); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// factsRun is one project's pass: the snapshot it read, its live listings and the catalog rows read so far.
type factsRun struct {
	s          *Service
	project    string
	snap       *core.Snapshot
	rr         *RunResult
	live       map[[2]string]core.Listing   // the project's listings that are not gone, by vendor and vendor model
	offers     map[string][]core.Offer      // OffersFor, by identity, read once
	identities map[string]core.CatalogModel // GetCatalogModel, by identity, read once; zero when the catalog has none
	moved      map[string]bool              // the offers whose price this run changed, by subject; read once (offerPriceMoved)
	open       map[[2]string][]string       // the project's open price items, by model and vendor; read once (settle)
	featured   map[string]bool              // the offers whose tool use or structured output this run changed, by subject; read once (offerFeaturesMoved)
}

// factsPrice is a route entry's new price.
type factsPrice struct {
	at    [2]int // the tier and the entry in it
	price core.Price
	from  string // where it was read, for the write's reason (factsRun.from)
}

// factsWrite is what one model write changes: the reason's parts, and the changed amounts with where they were read.
type factsWrite struct {
	parts     []string
	changes   []priceTextChange
	urls      []string
	sourceURL string // of the first price with a changed amount
	asOf      string
}

// price records one price change, read from from. A change of an amount or the unit kind is a change the notice
// gives; one of the source alone is not. An entry that takes the price it was billed at as its own (no change at
// all) "keeps its price".
func (w *factsWrite) price(where, from string, before, after core.Price) {
	changes := factsAmountChanges(where, before, after)
	if before.UnitKind != after.UnitKind {
		changes = append(changes, priceTextChange{Where: where, Field: priceTextUnitKind, BeforeKind: before.UnitKind,
			AfterKind: after.UnitKind})
	}
	var said []string
	if len(changes) > 0 {
		said = append(said, priceTextAmounts(changes))
		if len(w.changes) == 0 {
			w.sourceURL, w.asOf = after.SourceURL, after.AsOf
		}
		w.changes = append(w.changes, changes...)
	}
	if before.Source != after.Source {
		said = append(said, fmt.Sprintf("source %s -> %s", before.Source, after.Source))
	}
	if len(said) == 0 {
		said = append(said, "keeps its price")
	}
	w.parts = append(w.parts, where+" "+strings.Join(said, ", "))
	w.from(from)
}

// from adds a place the write read from, once.
func (w *factsWrite) from(from string) {
	if from != "" && !slices.Contains(w.urls, from) {
		w.urls = append(w.urls, from)
	}
}

// reason is "catalog facts from <url>: <part>; <part>", with the first source URL and "and N more" for the others,
// cut to factsReasonMax characters.
func (w *factsWrite) reason() string {
	from := ""
	switch len(w.urls) {
	case 0:
	case 1:
		from = " from " + w.urls[0]
	default:
		from = fmt.Sprintf(" from %s and %d more", w.urls[0], len(w.urls)-1)
	}
	r := []rune("catalog facts" + from + ": " + strings.Join(w.parts, "; "))
	if len(r) > factsReasonMax {
		r = r[:factsReasonMax]
	}
	return string(r)
}

// model brings one model's catalog prices and limits up to date in one write, and answers whether it wrote.
func (f *factsRun) model(ctx context.Context, name string) (bool, error) {
	obj, err := f.s.store.GetObject(ctx, f.project, core.KindModel, name)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil // deleted since the snapshot
	}
	if err != nil {
		return false, err
	}
	var old, next core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &old); err != nil {
		return false, err
	}
	if err := json.Unmarshal(obj.Spec, &next); err != nil {
		return false, err
	}
	if obj.Deleted || old.Catalog == "" {
		return false, nil
	}
	follows := factsFollows(old) // the limits follow only for a model with one of the catalog's prices
	offers, err := f.offersFor(ctx, old.Catalog)
	if err != nil {
		return false, err
	}
	identity, err := f.identity(ctx, old.Catalog)
	if err != nil {
		return false, err
	}

	// Each route entry's offer and new price, in tier order, as its vendor's upstream rule decides (decide). news holds
	// the prices the write takes; applied the auto_applied items to store once it is done.
	var news []factsPrice
	var found []core.Offer // the route's offers, for the limits
	var foundAt []string   // the vendor of the route entry of each offer in found
	var applied []core.InboxItem
	keep := map[string][]string{} // vendor to the keys of its new prices: its other open price items are dismissed
	for ti, tier := range old.Route {
		for vi, rv := range tier.Vendors {
			offer, hasOffer := f.offerOf(rv, offers)
			if hasOffer {
				found = append(found, offer)
				foundAt = append(foundAt, rv.Vendor)
			}
			p, ok := f.newPrice(rv, offer, hasOffer)
			if !ok {
				continue
			}
			n := factsPrice{at: [2]int{ti, vi}, price: p, from: f.from(rv.Vendor, p)}
			d, err := f.decide(ctx, name, old, rv, offer, hasOffer, n)
			if err != nil {
				return false, err
			}
			if d.settle {
				keep[rv.Vendor] = append(keep[rv.Vendor], d.keys...)
			}
			if d.write {
				news = append(news, n)
			}
			if d.applied != nil {
				applied = append(applied, *d.applied)
			}
		}
	}
	f.settle(ctx, name, keep)

	var w factsWrite
	// The model's own price: the new price of the first entry billed at it (no price of its own), else of the first
	// entry that has one.
	followModel := factsTracked(old.Price.Source)
	if followModel && len(news) > 0 {
		pick := news[0]
		for _, n := range news {
			if old.Route[n.at[0]].Vendors[n.at[1]].Price == nil {
				pick = n
				break
			}
		}
		if factsDiffers(old.Price, pick.price) {
			next.Price = pick.price
			w.price(priceTextWhereModel, pick.from, old.Price, pick.price)
		}
	}
	// Each route entry, in route order. An entry with a price of its own follows its offer when that price is the
	// catalog's. An entry with none is billed at the model's price: when that is the catalog's, the entry's price
	// afterwards is its own new price, or with none (no offer, or a vendor never written) the model's old price, so
	// a change read for one vendor never moves another vendor's bill; when that differs from the model's new price,
	// the entry takes it as its own.
	newAt := make(map[[2]int]factsPrice, len(news))
	for _, n := range news {
		newAt[n.at] = n
	}
	for ti := range next.Route {
		for vi := range next.Route[ti].Vendors {
			rv := &next.Route[ti].Vendors[vi]
			n, has := newAt[[2]int{ti, vi}]
			switch {
			case rv.Price == nil:
				if !followModel {
					continue
				}
				after, from := old.Price, ""
				if has {
					after, from = n.price, n.from
				}
				if factsDiffers(after, next.Price) {
					rv.Price = &after
					w.price(rv.Vendor, from, old.Price, after)
				}
			case has && factsTracked(rv.Price.Source) && factsDiffers(*rv.Price, n.price):
				before, after := *rv.Price, n.price
				rv.Price = &after
				w.price(rv.Vendor, n.from, before, after)
			}
		}
	}
	// The limits, by the upstream rule for limits changes (pass_facts_limits.go); a feature change only asks.
	if follows {
		it, err := f.limits(ctx, name, old, &next, &w, found, foundAt, identity)
		if err != nil {
			return false, err
		}
		if it != nil {
			applied = append(applied, *it)
		}
		if err := f.features(ctx, name, old, identity, found, foundAt); err != nil {
			return false, err
		}
	}
	if len(w.parts) == 0 {
		return false, nil
	}
	if len(w.urls) == 0 {
		for _, o := range found {
			w.from(cmp.Or(o.SourceURL, o.Price.SourceURL))
		}
	}
	if len(w.urls) == 0 {
		w.from("catalog model " + old.Catalog) // limits from an identity no offer names a URL for
	}

	raw, err := json.Marshal(next)
	if err != nil {
		return false, err
	}
	version := obj.Version
	_, change, err := f.s.store.Put(ctx, core.PutObject{Project: f.project, Kind: core.KindModel, Name: name, Spec: raw,
		Reason: w.reason(), Actor: "catalog", ActorKind: "system", ExpectedVersion: &version})
	if err != nil {
		return false, err
	}
	// Every price and limits change the write took lists its one change id, so an undo of any of them reverts them
	// all: one write per model.
	for _, it := range applied {
		if change != nil {
			it.ChangeIDs = []int64{change.ID}
		}
		if _, _, err := f.s.store.AddInboxItem(ctx, f.project, it); err != nil {
			f.s.log.Warn("inbox item of an applied change not stored", "project", f.project, "model", name, "item", it.ID, "err", err)
		}
	}
	if len(w.changes) > 0 { // an amount or a unit kind; limits alone send none
		f.notice(ctx, name, old, next, w)
	}
	return true, nil
}

// factsFollows reports whether any price of a model, its own or a route entry's, came from the catalog.
func factsFollows(m core.ModelSpec) bool {
	if factsFollowed(m.Price.Source) {
		return true
	}
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			if rv.Price != nil && factsFollowed(rv.Price.Source) {
				return true
			}
		}
	}
	return false
}

// offersFor is the identity's offers, read once per pass.
func (f *factsRun) offersFor(ctx context.Context, id string) ([]core.Offer, error) {
	if o, ok := f.offers[id]; ok {
		return o, nil
	}
	o, err := f.s.store.OffersFor(ctx, "", id)
	if err != nil {
		return nil, err
	}
	f.offers[id] = o
	return o, nil
}

// identity is the identity's catalog row, read once per pass; a zero row when the catalog does not have it.
func (f *factsRun) identity(ctx context.Context, id string) (core.CatalogModel, error) {
	if m, ok := f.identities[id]; ok {
		return m, nil
	}
	m, err := f.s.store.GetCatalogModel(ctx, id)
	if errors.Is(err, core.ErrNotFound) && !errors.Is(err, store.ErrNotBuilt) {
		m, err = core.CatalogModel{}, nil
	}
	if err != nil {
		return core.CatalogModel{}, err
	}
	f.identities[id] = m
	return m, nil
}

// offerOf is a route entry's offer: the one of its vendor's catalog provider whose provider model is the base id of
// the project's live listing of the entry, else the entry's vendor model. Never a near match.
func (f *factsRun) offerOf(rv core.RouteVendor, offers []core.Offer) (core.Offer, bool) {
	vs := f.snap.Vendors[rv.Vendor]
	if vs.Catalog == nil || vs.Catalog.Provider == "" {
		return core.Offer{}, false
	}
	id := rv.VendorModel
	if l, ok := f.live[[2]string{rv.Vendor, rv.VendorModel}]; ok && l.BaseID != "" {
		id = l.BaseID
	}
	for _, o := range offers {
		if o.Provider == vs.Catalog.Provider && o.ProviderModel == id {
			return o, true
		}
	}
	return core.Offer{}, false
}

// from is where a new price was read, for a write's reason: its source URL; for a listing price with none, the
// vendor's base URL, where its list came from, else "the <vendor> listing".
func (f *factsRun) from(vendor string, p core.Price) string {
	if p.SourceURL != "" || p.Source != "listing" {
		return p.SourceURL
	}
	return cmp.Or(f.snap.Vendors[vendor].BaseURL, "the "+vendor+" listing")
}

// newPrice is a route entry's new price by the rule of a built model (buildPrice): the offer's, source catalog,
// when the vendor's prices come from the catalog and the offer has one, with as_of the UTC date the offer was
// fetched when the source gave none; else the listing's, source listing; else none. A vendor with no catalog
// binding, or whose catalog prices are manual, has none, ever.
func (f *factsRun) newPrice(rv core.RouteVendor, offer core.Offer, hasOffer bool) (core.Price, bool) {
	vs := f.snap.Vendors[rv.Vendor]
	if vs.Catalog == nil || vs.Catalog.Prices == "manual" {
		return core.Price{}, false
	}
	p := buildPrice(vs.Catalog, offer, hasOffer, f.live[[2]string{rv.Vendor, rv.VendorModel}], core.ModelSpec{}, rv)
	if !factsFollowed(p.Source) {
		return core.Price{}, false // carried: no new price
	}
	if p.Source == "catalog" && p.AsOf == "" && !offer.FetchedAt.IsZero() {
		p.AsOf = offer.FetchedAt.UTC().Format(time.DateOnly)
	}
	return p, true
}

// notice sends the price.changed notice of one write, with the expected monthly change of the model's last 30
// days of production calls priced at its old and its new prices.
func (f *factsRun) notice(ctx context.Context, name string, old, next core.ModelSpec, w factsWrite) {
	est, err := f.s.Estimator.Estimate(ctx, core.EstimateQuery{Project: f.project, From: name, To: name, FromSpec: &old, ToSpec: &next})
	switch {
	case err == nil:
	case errors.Is(err, store.ErrNotBuilt):
		f.s.log.Debug("price change estimate unknown: not built yet", "project", f.project, "model", name, "err", err)
		est = core.Estimate{From: name, To: name, Unknown: "monthly change unknown"}
	default:
		f.s.log.Warn("price change estimate failed", "project", f.project, "model", name, "err", err)
		est = core.Estimate{From: name, To: name, Unknown: "monthly change unknown"}
	}
	raw, err := json.Marshal(priceTextData{Model: name, Catalog: next.Catalog, Changes: w.changes, SourceURL: w.sourceURL,
		AsOf: w.asOf, Predicted: est})
	if err != nil {
		f.s.log.Warn("price.changed notice not sent", "project", f.project, "model", name, "err", err)
		return
	}
	f.s.notify(ctx, f.rr, core.Notice{Project: f.project, Type: "price.changed", Subject: "model:" + name, Data: raw})
}
