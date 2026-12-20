// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestWithPrice(t *testing.T) {
	own := &core.Price{Input: 2, Output: 5}
	spec := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 4},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1", Price: own}}},
		}}
	before, _ := json.Marshal(spec)
	p := core.Price{Input: 0.5, Output: 2, Source: "catalog"}

	// fake-a is the only vendor billed at the model's price: the model's price moves, fake-b keeps its own.
	got, changed := WithPrice(spec, "fake-a", p)
	if !changed || !reflect.DeepEqual(got.Price, p) || got.Route[0].Vendors[0].Price != nil || !reflect.DeepEqual(*got.Route[1].Vendors[0].Price, *own) {
		t.Errorf("fake-a: %+v %v", got, changed)
	}
	// fake-b has a price of its own: only that entry's moves.
	got, changed = WithPrice(spec, "fake-b", p)
	if !changed || !reflect.DeepEqual(got.Price, spec.Price) || !reflect.DeepEqual(*got.Route[1].Vendors[0].Price, p) {
		t.Errorf("fake-b: %+v %v", got, changed)
	}
	// fake-a and fake-c both bill at the model's price: fake-a takes p as its own, and fake-c's bill stays.
	shared := spec
	shared.Route = append(slices.Clone(spec.Route), core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "small-1"}}})
	got, changed = WithPrice(shared, "fake-a", p)
	if !changed || !reflect.DeepEqual(got.Price, spec.Price) || got.Route[0].Vendors[0].Price == nil ||
		!reflect.DeepEqual(*got.Route[0].Vendors[0].Price, p) || got.Route[2].Vendors[0].Price != nil {
		t.Errorf("shared: %+v %v", got, changed)
	}
	// What a vendor bills already, or a vendor not in the route, changes nothing.
	if _, changed := WithPrice(spec, "fake-b", *own); changed {
		t.Error("fake-b's own price again changed something")
	}
	if _, changed := WithPrice(spec, "fake-a", spec.Price); changed {
		t.Error("the model's price again changed something")
	}
	if _, changed := WithPrice(spec, "fake-z", p); changed {
		t.Error("a vendor not in the route changed something")
	}
	// The input is never changed, nor a route slice it shares with another spec.
	if after, _ := json.Marshal(spec); string(after) != string(before) || shared.Route[0].Vendors[0].Price != nil {
		t.Errorf("WithPrice changed its input: %s", after)
	}

	if got, ok := PriceAt(spec, "fake-a"); !ok || !reflect.DeepEqual(got, spec.Price) {
		t.Errorf("PriceAt fake-a = %+v %v, want the model's", got, ok)
	}
	if got, ok := PriceAt(spec, "fake-b"); !ok || !reflect.DeepEqual(got, *own) {
		t.Errorf("PriceAt fake-b = %+v %v, want its own", got, ok)
	}
	if _, ok := PriceAt(spec, "fake-z"); ok {
		t.Error("PriceAt of a vendor not in the route answered ok")
	}
}

// TestWithPriceKeepsOwnRates: Apply price writes the vendor's standard price. An entry at the vendor with a rate of
// its own (the batch or flex lane, a service tier, fast speed) keeps it, as the catalog's automatic write does.
func TestWithPriceKeepsOwnRates(t *testing.T) {
	batch := &core.Price{Input: 0.5, Output: 2}
	flex := &core.Price{Input: 0.6, Output: 2.4}
	fast := &core.Price{Input: 3, Output: 12}
	tier := &core.Price{Input: 1.5, Output: 6}
	spec := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 1, Output: 4},
		Route: []core.Tier{{Vendors: []core.RouteVendor{
			{Vendor: "fake-a", VendorModel: "small-1"},
			{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch, Price: batch},
			{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneFlex, Price: flex},
			{Vendor: "fake-a", VendorModel: "small-1", Speed: core.SpeedFast, Price: fast},
			{Vendor: "fake-a", VendorModel: "small-1", ServiceTier: "priority", Price: tier},
		}}}}
	p := core.Price{Input: 0.8, Output: 3.2, Source: "catalog"}
	got, changed := WithPrice(spec, "fake-a", p)
	if !changed || !reflect.DeepEqual(got.Price, p) || got.Route[0].Vendors[0].Price != nil {
		t.Fatalf("the standard entry: %+v %v", got, changed)
	}
	for i, want := range []*core.Price{batch, flex, fast, tier} {
		if rv := got.Route[0].Vendors[i+1]; rv.Price == nil || !reflect.DeepEqual(*rv.Price, *want) {
			t.Errorf("entry %d (lane %q, speed %q, tier %q) bills %+v, want its own %+v", i+1, rv.Lane, rv.Speed, rv.ServiceTier, rv.Price, *want)
		}
	}
	// A sync entry with a price of its own and no speed or tier is the vendor's standard entry: it takes p.
	sync := core.ModelSpec{Types: spec.Types, Price: spec.Price, Route: []core.Tier{{Vendors: []core.RouteVendor{
		{Vendor: "fake-a", VendorModel: "small-1", Price: &core.Price{Input: 2, Output: 5}}}}}}
	if got, changed := WithPrice(sync, "fake-a", p); !changed || !reflect.DeepEqual(*got.Route[0].Vendors[0].Price, p) {
		t.Errorf("own sync price: %+v %v", got.Route[0].Vendors[0].Price, changed)
	}
	// A vendor whose only entry keeps a rate of its own: nothing changes, and another vendor's bill stays.
	only := core.ModelSpec{Types: spec.Types, Price: spec.Price, Route: []core.Tier{{Vendors: []core.RouteVendor{
		{Vendor: "fake-b", VendorModel: "small-1"},
		{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch, Price: batch}}}}}
	if _, changed := WithPrice(only, "fake-a", p); changed {
		t.Error("a vendor with only a batch price of its own changed")
	}
}

func TestOwnRate(t *testing.T) {
	own := &core.Price{Input: 1}
	for _, tc := range []struct {
		rv   core.RouteVendor
		want bool
	}{
		{core.RouteVendor{Vendor: "fake-a"}, false},
		{core.RouteVendor{Vendor: "fake-a", Price: own}, false},
		{core.RouteVendor{Vendor: "fake-a", Lane: core.LaneSync, Price: own}, false},
		{core.RouteVendor{Vendor: "fake-a", Lane: core.LaneBatch}, false}, // bills the model's price
		{core.RouteVendor{Vendor: "fake-a", Lane: core.LaneBatch, Price: own}, true},
		{core.RouteVendor{Vendor: "fake-a", Lane: core.LaneFlex, Price: own}, true},
		{core.RouteVendor{Vendor: "fake-a", Speed: core.SpeedFast, Price: own}, true},
		{core.RouteVendor{Vendor: "fake-a", ServiceTier: "priority", Price: own}, true},
	} {
		if got := OwnRate(tc.rv); got != tc.want {
			t.Errorf("OwnRate(%+v) = %v, want %v", tc.rv, got, tc.want)
		}
	}
}

// routeIDs is spec's route as vendor=vendor_model, tier by tier.
func routeIDs(spec core.ModelSpec) []string {
	var out []string
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			out = append(out, rv.Vendor+"="+rv.VendorModel)
		}
	}
	return out
}

// listingEnv is project demo with fake-a (catalog provider demo-a) and fake-b (demo-b); identity acme/small-1-1214
// offered at demo-a at 3 and 12 with a context of 200,000, and acme/large-1, an image model offered at demo-a at 2
// and 8; model small-1, sending small-1-1017 at fake-a, then at fake-b at its own price of 2 and 5; and what each
// vendor lists: fake-a small-1-1017, small-1-1214, large-1, Acme/Small.2:Fast and gone-1 (gone), fake-b
// small-1-1017 and small-1-1214.
func listingEnv(t *testing.T) *dbEnv {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	small := retireOffer("demo-a", "small-1-1214", "acme/small-1-1214", "")
	small.Price.Input, small.Price.Output, small.ContextWindow = 3, 12, 200000
	image := retireIdentity("acme/large-1", "acme/large", "2026-11-01", "ga")
	image.OutputModalities = []string{"image"}
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/small-1-1214", "acme/small", "2026-12-14", "ga"), image},
		[]core.Offer{small, retireOffer("demo-a", "large-1", "acme/large-1", "")})
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off"}}`},
		{core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-b","list":"off"}}`},
		{core.KindModel, "small-1", `{"family":"small","aliases":["small"],"types":["chat"],
			"price":{"input":1,"output":4,"source":"catalog","as_of":"2026-10-17"},"capabilities":{"thinking_levels":["low","high"]},
			"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-1017"}]},
				{"vendors":[{"vendor":"fake-b","vendor_model":"small-1-1017","price":{"input":2,"output":5}}]}]}`},
	} {
		retirePut(t, e, o.kind, o.name, o.spec)
	}
	retireListings(t, e, "fake-a", map[string]string{"small-1-1017": "", "small-1-1214": "acme/small-1-1214", "large-1": "acme/large-1",
		"Acme/Small.2:Fast": "", "gone-1": ""})
	retireListings(t, e, "fake-b", map[string]string{"small-1-1017": "", "small-1-1214": ""})
	if _, err := e.st.MarkGone(context.Background(), "demo", "fake-a", "gone-1", "listing", now); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestModelFromListing(t *testing.T) {
	e := listingEnv(t)
	ctx := context.Background()
	build := func(in ListingModel) (BuiltModel, error) { return e.s.ModelFromListing(ctx, "demo", in) }
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	from, _ := json.Marshal(snap.Models["small-1"])

	// From small-1 at fake-a: the catalog's price at fake-a, fake-b kept (it lists the id) at its carried price.
	b, err := build(ListingModel{Vendor: "fake-a", VendorModel: "small-1-1214", From: "small-1"})
	if err != nil {
		t.Fatal(err)
	}
	s := b.Spec
	if b.Name != "small-1-1214" || !b.PriceConfirmed || s.Family != "" || s.Aliases != nil || s.Catalog != "acme/small-1-1214" ||
		!slices.Equal(s.Types, []core.OperationType{core.TypeChat}) || len(s.Route) != 2 ||
		!slices.Equal(routeIDs(s), []string{"fake-a=small-1-1214", "fake-b=small-1-1214"}) || s.Route[0].Vendors[0].Price != nil {
		t.Errorf("from small-1 at fake-a: %+v", b)
	}
	if p, _ := PriceAt(s, "fake-b"); !reflect.DeepEqual(p, core.Price{Input: 2, Output: 5, Source: "carried"}) {
		t.Errorf("price at fake-b %+v, want its own carried", p)
	}
	if s.Price.Input != 3 || s.Price.Output != 12 || s.Price.Source != "catalog" || s.Capabilities.ContextWindow != 200000 ||
		!slices.Equal(s.Capabilities.ThinkingLevels, []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}) {
		t.Errorf("price %+v, capabilities %+v", s.Price, s.Capabilities)
	}

	// From small-1 at fake-b: fake-b's listing matched nothing, so no identity, and every price is carried.
	b, err = build(ListingModel{Vendor: "fake-b", VendorModel: "small-1-1214", From: "small-1", Name: "small-1-1214-b"})
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := PriceAt(b.Spec, "fake-b"); b.PriceConfirmed || b.Spec.Catalog != "" || !reflect.DeepEqual(p, core.Price{Input: 2, Output: 5, Source: "carried"}) {
		t.Errorf("from small-1 at fake-b: %+v, price at fake-b %+v", b, p)
	}
	if p, _ := PriceAt(b.Spec, "fake-a"); !reflect.DeepEqual(p, core.Price{Input: 1, Output: 4, Source: "carried"}) {
		t.Errorf("price at fake-a %+v, want small-1's carried, its date cleared", p)
	}

	// No model to copy: types from the identity's output modalities, the catalog's price, one entry.
	b, err = build(ListingModel{Vendor: "fake-a", VendorModel: "large-1"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "large-1" || !b.PriceConfirmed || b.Spec.Catalog != "acme/large-1" || !slices.Equal(b.Spec.Types, []core.OperationType{core.TypeImage}) ||
		b.Spec.Price.Input != 2 || b.Spec.Price.Source != "catalog" || len(b.Spec.Route) != 1 || len(b.Spec.Route[0].Vendors) != 1 {
		t.Errorf("large-1: %+v", b)
	}
	// An unmatched id: chat, no price, and a name made from the id.
	b, err = build(ListingModel{Vendor: "fake-a", VendorModel: "Acme/Small.2:Fast"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "acme-small.2-fast" || b.PriceConfirmed || b.Spec.Catalog != "" || !b.Spec.Price.IsZero() ||
		!slices.Equal(b.Spec.Types, []core.OperationType{core.TypeChat}) {
		t.Errorf("unmatched: %+v", b)
	}

	// Names: given and bad, given and taken, made and taken, made and taken twice.
	if _, err := build(ListingModel{Vendor: "fake-a", VendorModel: "large-1", Name: "Bad Name"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("bad name: %v", err)
	}
	if _, err := build(ListingModel{Vendor: "fake-a", VendorModel: "large-1", Name: "small-1"}); !errors.Is(err, core.ErrExists) {
		t.Errorf("taken name: %v", err)
	}
	other := `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"other"}]}]}`
	retirePut(t, e, core.KindModel, "small-1-1214", other)
	if b, err := build(ListingModel{Vendor: "fake-a", VendorModel: "small-1-1214"}); err != nil || b.Name != "small-1-1214-fake-a" {
		t.Errorf("made name taken: %q %v", b.Name, err)
	}
	retirePut(t, e, core.KindModel, "small-1-1214-fake-a", other)
	if _, err := build(ListingModel{Vendor: "fake-a", VendorModel: "small-1-1214"}); !errors.Is(err, core.ErrExists) {
		t.Errorf("both names taken: %v", err)
	}

	// Not listed, gone, an unknown vendor, an unknown from, a from with no entry at the vendor.
	retirePut(t, e, core.KindModel, "embed-1", other)
	for _, c := range []struct {
		in   ListingModel
		want error
	}{
		{ListingModel{Vendor: "fake-a", VendorModel: "nope"}, core.ErrNotFound},
		{ListingModel{Vendor: "fake-a", VendorModel: "gone-1"}, core.ErrNotFound},
		{ListingModel{Vendor: "fake-z", VendorModel: "large-1"}, core.ErrNotFound},
		{ListingModel{Vendor: "fake-a", VendorModel: "large-1", From: "nope"}, core.ErrInvalid},
		{ListingModel{Vendor: "fake-a", VendorModel: "large-1", From: "embed-1"}, core.ErrInvalid},
	} {
		if _, err := build(c.in); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, want %v", c.in, err, c.want)
		}
	}

	// Building wrote nothing and changed no model it read.
	if _, err := e.st.GetObject(ctx, "demo", core.KindModel, "large-1"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a build wrote large-1: %v", err)
	}
	snap, _ = e.s.registry.Snapshot("demo")
	if after, _ := json.Marshal(snap.Models["small-1"]); string(after) != string(from) {
		t.Errorf("small-1 changed: %s", after)
	}
}

func TestVendorListedModels(t *testing.T) {
	e := listingEnv(t)
	ctx := context.Background()
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/small-1-1017", "acme/small", "2026-10-17", "ga")},
		[]core.Offer{retireOffer("demo-a", "small-1-1017", "acme/small-1-1017", "2026-12-31")})
	retirePut(t, e, core.KindModel, "large", `{"types":["chat"],"price":{"input":1,"output":1},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	retirePut(t, e, core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	// The group names small-1, so small-1 is in use, as the inbox counts it; nothing names large.
	retirePut(t, e, core.KindGroup, "support", `{"settings":{"model":"small-1"}}`)

	statuses := func() map[string]VendorListedModel {
		t.Helper()
		list, err := e.s.VendorListedModels(ctx, "demo", "fake-a")
		if err != nil || list.Vendor != "fake-a" || list.ListedAt == nil || !list.ListedAt.Equal(now) || len(list.Models) != 5 {
			t.Fatalf("list: %+v %v", list, err)
		}
		out := map[string]VendorListedModel{}
		for _, m := range list.Models {
			out[m.ID] = m
		}
		return out
	}
	got := statuses()
	for id, want := range map[string][2]string{
		"Acme/Small.2:Fast": {"", ListedNew},
		"gone-1":            {"", ListedGone},
		"large-1":           {"large", ListedInUse},      // its offer says 2 and 8 and large bills 1 and 1, but no price item waits
		"small-1-1017":      {"small-1", ListedRetiring}, // small-1 is in use, and its offer retires on 2026-12-31, within 90 days
		"small-1-1214":      {"", ListedNew},
	} {
		if m := got[id]; m.Model != want[0] || m.Status != want[1] || !m.FirstSeen.Equal(now) {
			t.Errorf("%s: %+v, want model %q status %s", id, m, want[0], want[1])
		}
	}
	if m := got["small-1-1214"]; m.Price == nil || m.Price.Input != 3 || m.ContextWindow != 200000 {
		t.Errorf("small-1-1214's offer: %+v", m)
	}
	if m := got["Acme/Small.2:Fast"]; m.Price != nil || m.ContextWindow != 0 {
		t.Errorf("an id with no offer: %+v", m)
	}

	// A price item waiting for large at fake-a makes large-1 price_changed; once a person dismisses it, it is in use.
	item := core.InboxItem{ID: "price_change:large:fake-a:0123456789ab", Kind: core.InboxPriceChange, Vendor: "fake-a",
		Model: "large", Title: "fake-a raised the price of large-1."}
	if _, _, err := e.st.AddInboxItem(ctx, "demo", item); err != nil {
		t.Fatal(err)
	}
	if m := statuses()["large-1"]; m.Status != ListedPriceChanged {
		t.Errorf("large-1 with a price item waiting: %+v", m)
	}
	if _, err := e.st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{item.ID}, From: []string{core.InboxOpen},
		To: core.InboxDismissed, By: "ana@example.com"}); err != nil {
		t.Fatal(err)
	}
	if m := statuses()["large-1"]; m.Status != ListedInUse {
		t.Errorf("large-1 after a person dismissed its item: %+v", m)
	}

	// Eight days on, a new id is only available.
	e.clock.Add(8 * 24 * time.Hour)
	if got := statuses(); got["small-1-1214"].Status != ListedAvailable || got["Acme/Small.2:Fast"].Status != ListedAvailable {
		t.Errorf("after 8 days: %+v", got)
	}

	// A vendor never listed has no rows; a vendor the project does not have is not found.
	if list, err := e.s.VendorListedModels(ctx, "demo", "fake-c"); err != nil || list.ListedAt != nil || list.Models == nil || len(list.Models) != 0 {
		t.Errorf("fake-c: %+v %v", list, err)
	}
	if _, err := e.s.VendorListedModels(ctx, "demo", "fake-z"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("fake-z: %v", err)
	}

	// A retire date the listing's own facts name counts too, within 90 days of the clock (now 2026-11-28): fake-b has
	// no offer for small-1-1017, which small-1 sends there.
	factsSay := func(date string) string {
		t.Helper()
		if _, err := e.st.PutListings(ctx, "demo", "fake-b", []core.Listing{{VendorModel: "small-1-1017",
			Facts: json.RawMessage(`{"retires_at":"` + date + `"}`)}, {VendorModel: "small-1-1214"}}, e.clock.Now()); err != nil {
			t.Fatal(err)
		}
		list, err := e.s.VendorListedModels(ctx, "demo", "fake-b")
		if err != nil || len(list.Models) != 2 || list.Models[0].ID != "small-1-1017" {
			t.Fatalf("fake-b: %+v %v", list, err)
		}
		return list.Models[0].Status
	}
	if s := factsSay("2027-06-30"); s != ListedInUse {
		t.Errorf("small-1-1017 at fake-b retiring in 2027-06: %s, want in_use", s)
	}
	if s := factsSay("2027-01-31"); s != ListedRetiring {
		t.Errorf("small-1-1017 at fake-b retiring on 2027-01-31: %s, want retiring", s)
	}
}

// TestVendorListedModelsOffers pins how the list reads an offer: an offer's price that differs from what a model bills
// is not price_changed while no price item waits; a retire date, past or today, does not make an id retiring while
// no model in use sends it; and an id an admin mapped (no offer at its own id) shows the offer the builder prices it at.
func TestVendorListedModelsOffers(t *testing.T) {
	e := listingEnv(t)
	ctx := context.Background()
	today, yesterday := now.UTC().Format(time.DateOnly), now.UTC().Add(-24*time.Hour).Format(time.DateOnly)
	at1017 := retireOffer("demo-b", "small-1-1017", "acme/small-1-1017", "")
	at1017.Price.Input, at1017.Price.Output = 2, 5 // what small-1's own price at fake-b says
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/small-1-1017", "acme/small", "2026-10-17", "ga")},
		[]core.Offer{retireOffer("demo-a", "small-1-1017", "acme/small-1-1017", yesterday), at1017})
	retirePut(t, e, core.KindModel, "large", `{"types":["chat"],
		"price":{"input":2,"output":8,"source":"manual","as_of":"2026-01-01","source_url":"https://example.com/other"},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	listed := []core.Listing{{VendorModel: "small-1-1017"}, {VendorModel: "small-1-1214", ModelID: "acme/small-1-1214", MatchedBy: "offer"},
		{VendorModel: "large-1", ModelID: "acme/large-1", MatchedBy: "offer"}, {VendorModel: "fast-small", ModelID: "acme/small-1-1214", MatchedBy: "person"},
		{VendorModel: "Acme/Small.2:Fast", Facts: json.RawMessage(`{"retires_at":"` + today + `"}`)}}
	if _, err := e.st.PutListings(ctx, "demo", "fake-a", listed, now); err != nil {
		t.Fatal(err)
	}
	rows := func(vendor string) map[string]VendorListedModel {
		t.Helper()
		list, err := e.s.VendorListedModels(ctx, "demo", vendor)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]VendorListedModel{}
		for _, m := range list.Models {
			out[m.ID] = m
		}
		return out
	}
	got := rows("fake-a")
	for id, want := range map[string]string{
		"large-1":           ListedInUse, // no price item waits
		"small-1-1017":      ListedInUse, // its offer retired yesterday and bills differ, but nothing names small-1 and no item waits
		"Acme/Small.2:Fast": ListedNew,   // its listing's date is today, but no model sends it
		"fast-small":        ListedNew,
	} {
		if got[id].Status != want {
			t.Errorf("fake-a %s: %+v, want %s", id, got[id], want)
		}
	}
	built, err := e.s.ModelFromListing(ctx, "demo", ListingModel{Vendor: "fake-a", VendorModel: "fast-small"})
	if err != nil {
		t.Fatal(err)
	}
	if m := got["fast-small"]; m.Price == nil || m.Price.Input != built.Spec.Price.Input || m.Price.Output != built.Spec.Price.Output ||
		m.ContextWindow != 200000 || !built.PriceConfirmed {
		t.Errorf("a mapped id: listed %+v, built at %+v (confirmed %v)", m, built.Spec.Price, built.PriceConfirmed)
	}
	// fake-b bills small-1-1017 at small-1's own entry price, 2 and 5, which its offer says: in use, not changed.
	if m := rows("fake-b")["small-1-1017"]; m.Model != "small-1" || m.Status != ListedInUse {
		t.Errorf("fake-b small-1-1017: %+v, want in use by small-1", m)
	}
}

// TestVendorListedModelsWindowAndVendor pins the edges of the model states' rules on a vendor's list: a retire date
// in the past or exactly 90 days away makes an id in use retiring and 91 days does not; a price item waiting for the
// model at another vendor does not make the id price_changed here; and gone still wins over both.
func TestVendorListedModelsWindowAndVendor(t *testing.T) {
	e := listingEnv(t) // the clock is 2026-11-20, so 90 days on is 2027-02-18
	ctx := context.Background()
	retirePut(t, e, core.KindGroup, "support", `{"settings":{"model":"small-1"}}`)
	// fake-b has no offers, so only the listing's own date counts there.
	at := func(date string) string {
		t.Helper()
		if _, err := e.st.PutListings(ctx, "demo", "fake-b", []core.Listing{{VendorModel: "small-1-1017",
			Facts: json.RawMessage(`{"retires_at":"` + date + `"}`)}, {VendorModel: "small-1-1214"}}, e.clock.Now()); err != nil {
			t.Fatal(err)
		}
		list, err := e.s.VendorListedModels(ctx, "demo", "fake-b")
		if err != nil || len(list.Models) != 2 || list.Models[0].ID != "small-1-1017" || list.Models[0].Model != "small-1" {
			t.Fatalf("fake-b: %+v %v", list, err)
		}
		return list.Models[0].Status
	}
	for date, want := range map[string]string{"2026-11-01": ListedRetiring, "2027-02-18": ListedRetiring, "2027-02-19": ListedInUse} {
		if got := at(date); got != want {
			t.Errorf("small-1-1017 at fake-b retiring on %s: %s, want %s", date, got, want)
		}
	}

	// A price item for small-1 at fake-a waits: fake-a's small-1-1017 reads price_changed, fake-b's does not.
	if _, _, err := e.st.AddInboxItem(ctx, "demo", core.InboxItem{ID: "price_change:small-1:fake-a:0123456789ab",
		Kind: core.InboxPriceChange, Vendor: "fake-a", Model: "small-1", Title: "fake-a raised the price of small-1-1017."}); err != nil {
		t.Fatal(err)
	}
	listed := func(vendor string) map[string]string {
		t.Helper()
		list, err := e.s.VendorListedModels(ctx, "demo", vendor)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, m := range list.Models {
			out[m.ID] = m.Status
		}
		return out
	}
	if got := listed("fake-a")["small-1-1017"]; got != ListedPriceChanged {
		t.Errorf("fake-a small-1-1017 with its price item waiting: %s, want price_changed", got)
	}
	if got := at(""); got != ListedInUse {
		t.Errorf("fake-b small-1-1017 with a price item waiting at fake-a only: %s, want in_use", got)
	}

	// Gone wins over both: over a past retire date at fake-b, and over the waiting price item at fake-a.
	if got := at("2026-11-01"); got != ListedRetiring {
		t.Fatalf("fake-b small-1-1017 before it is gone: %s", got)
	}
	for _, vendor := range []string{"fake-a", "fake-b"} {
		if _, err := e.st.MarkGone(ctx, "demo", vendor, "small-1-1017", "listing", e.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if got := listed(vendor)["small-1-1017"]; got != ListedGone {
			t.Errorf("%s small-1-1017 gone: %s, want gone", vendor, got)
		}
	}
}

// TestModelFromListingEdges pins the made name (leading "-._" dropped, cut to 128, an id with none refused, a family's
// name taken), and that another vendor whose listing of the id is gone is not kept.
func TestModelFromListingEdges(t *testing.T) {
	e := listingEnv(t)
	ctx := context.Background()
	long := strings.Repeat("a", 200)
	retireListings(t, e, "fake-a", map[string]string{"small-1-1214": "acme/small-1-1214", "__Acme Model": "", "///": "",
		long: "", "fam-1": ""})
	retirePut(t, e, core.KindFamily, "fam-1", `{"catalog_family":"acme/small","current":"small-1"}`)
	for id, want := range map[string]string{"__Acme Model": "acme-model", long: long[:128], "fam-1": "fam-1-fake-a"} {
		if b, err := e.s.ModelFromListing(ctx, "demo", ListingModel{Vendor: "fake-a", VendorModel: id}); err != nil || b.Name != want {
			t.Errorf("%.20s: %q %v, want %q", id, b.Name, err, want)
		}
	}
	if _, err := e.s.ModelFromListing(ctx, "demo", ListingModel{Vendor: "fake-a", VendorModel: "///"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an id that makes no name: %v", err)
	}
	if _, err := e.st.MarkGone(ctx, "demo", "fake-b", "small-1-1214", "listing", now); err != nil {
		t.Fatal(err)
	}
	b, err := e.s.ModelFromListing(ctx, "demo", ListingModel{Vendor: "fake-a", VendorModel: "small-1-1214", From: "small-1"})
	if err != nil || !slices.Equal(routeIDs(b.Spec), []string{"fake-a=small-1-1214"}) {
		t.Errorf("fake-b's listing is gone: %v %v", routeIDs(b.Spec), err)
	}
}

// TestWithPriceTwoEntries pins WithPrice on a route with two entries at the vendor, one billed at the model's price
// and one at its own: both bill p after, and another vendor's bill stays, whether or not it shares the model's price.
func TestWithPriceTwoEntries(t *testing.T) {
	p := core.Price{Input: 0.5, Output: 2, Source: "catalog"}
	model := core.Price{Input: 1, Output: 4}
	for _, other := range []*core.Price{{Input: 2, Output: 5}, nil} {
		spec := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: model, Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}, {Vendor: "fake-a", VendorModel: "small-1-fast", Price: &core.Price{Input: 9, Output: 9}}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1", Price: other}}},
		}}
		before, _ := json.Marshal(spec)
		otherBill := spec.Route[1].Vendors[0].PriceOf(spec.Price)
		got, changed := WithPrice(spec, "fake-a", p)
		for _, rv := range got.Route[0].Vendors {
			if bill := rv.PriceOf(got.Price); !reflect.DeepEqual(bill, p) {
				t.Errorf("fake-b own %v: %s bills %+v, want p", other != nil, rv.VendorModel, bill)
			}
		}
		if !changed || !reflect.DeepEqual(got.Route[1].Vendors[0].PriceOf(got.Price), otherBill) {
			t.Errorf("fake-b own %v: changed %v, fake-b bills %+v, want %+v", other != nil, changed, got.Route[1].Vendors[0].PriceOf(got.Price), otherBill)
		}
		if after, _ := json.Marshal(spec); string(after) != string(before) {
			t.Errorf("fake-b own %v: the input changed: %s", other != nil, after)
		}
	}
}
