// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// catStore is an in-memory catalog for the planner's tests: project demo's snapshot, catalog models, offers,
// listings and moves, and the review items and notices it is given. Any other method panics.
type catStore struct {
	core.Store
	snap     *core.Snapshot
	models   []core.CatalogModel
	offers   []core.Offer
	listings []core.Listing
	moves    []core.Move
	reviews  []core.ReviewItem
	notices  []core.Notice
}

func (f *catStore) LoadSnapshot(_ context.Context, project string) (*core.Snapshot, error) {
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
	}
	return f.snap, nil
}

func (f *catStore) GetCatalogModel(_ context.Context, id string) (core.CatalogModel, error) {
	for _, m := range f.models {
		if m.ID == id {
			return m, nil
		}
	}
	return core.CatalogModel{}, core.Errorf(core.ErrNotFound, "catalog model %s does not exist", id)
}

func (f *catStore) FamilyMembers(_ context.Context, family string) ([]core.CatalogModel, error) {
	var out []core.CatalogModel
	for _, m := range f.models {
		if m.Family == family {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b core.CatalogModel) int {
		return cmp.Or(cmp.Compare(a.ReleaseDate, b.ReleaseDate), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (f *catStore) OffersFor(_ context.Context, provider, modelID string) ([]core.Offer, error) {
	var out []core.Offer
	for _, o := range f.offers {
		if (provider == "" || o.Provider == provider) && (modelID == "" || o.ModelID == modelID) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *catStore) ListListings(_ context.Context, project, vendor string) ([]core.Listing, error) {
	var out []core.Listing
	for _, l := range f.listings {
		if l.Project == project && (vendor == "" || l.Vendor == vendor) {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *catStore) ListMoves(_ context.Context, project, family string) ([]core.Move, error) {
	out := []core.Move{}
	for _, m := range f.moves {
		if m.Project == project && (family == "" || m.Family == family) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *catStore) AddReview(_ context.Context, it core.ReviewItem) (core.ReviewItem, bool, error) {
	for _, r := range f.reviews {
		if r.Project == it.Project && r.Kind == it.Kind && r.Subject == it.Subject {
			return r, false, nil
		}
	}
	it.ID, it.Status = int64(len(f.reviews)+1), "open"
	f.reviews = append(f.reviews, it)
	return it, true, nil
}

func (f *catStore) AddNotice(_ context.Context, n core.Notice) (core.Notice, error) {
	n.ID = int64(len(f.notices) + 1)
	f.notices = append(f.notices, n)
	return n, nil
}

func (f *catStore) HasNotice(_ context.Context, project, typ, subject string) (bool, error) {
	for _, n := range f.notices {
		if n.Project == project && n.Type == typ && n.Subject == subject {
			return true, nil
		}
	}
	return false, nil
}

// swift2 is the current model of the tests: acme/swift-2 on fake-a, then fake-b, at input 2 and output 8.
func swift2() core.ModelSpec {
	return core.ModelSpec{Catalog: "acme/swift-2", Types: []core.OperationType{core.TypeChat},
		Capabilities: core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}, Tools: true,
			ContextWindow: 32000, MaxOutputTokens: 2048},
		Price: core.Price{Input: 2, Output: 8},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2"}}},
		}}
}

// newCatStore is project demo with vendors fake-a (demo-a), fake-b (demo-b) and fake-c (demo-c), model swift-2,
// and family swift on it following latest.
func newCatStore() *catStore {
	return &catStore{snap: &core.Snapshot{Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", Catalog: &core.VendorCatalog{Provider: "demo-a"}},
			"fake-b": {Adapter: "anthropic", Catalog: &core.VendorCatalog{Provider: "demo-b"}},
			"fake-c": {Adapter: "openai", Catalog: &core.VendorCatalog{Provider: "demo-c"}},
		},
		Models:        map[string]core.ModelSpec{"swift-2": swift2()},
		Families:      map[string]core.FamilySpec{"swift": {CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest"}},
		FamilyVersion: map[string]int64{"swift": 3},
	}}
}

func newCatService(t *testing.T, st *catStore) *Service {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	return New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: &http.Client{}, Clock: fakeClock{now}, Log: log})
}

func listing(vendor, vendorModel, identity string) core.Listing {
	return core.Listing{Project: "demo", Vendor: vendor, VendorModel: vendorModel, ModelID: identity, MatchedBy: "offer",
		FirstSeen: now, LastSeen: now}
}

func swift3() core.CatalogModel {
	return core.CatalogModel{ID: "acme/swift-3", Lab: "acme", Name: "swift-3", Family: "acme/swift", ReleaseDate: "2026-11-20", Status: "ga"}
}

func TestBuildSpecRoute(t *testing.T) {
	st := newCatStore()
	s := newCatService(t, st)
	from := swift2()
	from.Route = []core.Tier{
		{Vendors: []core.RouteVendor{
			{Vendor: "fake-a", VendorModel: "swift-2", Weight: 2, Limits: core.Limits{RPM: 60}, Lane: core.LaneFlex, TimeoutMS: 9000,
				On: map[core.ErrorKind]core.Action{core.ErrTimeout: core.ActionRetry}},
			{Vendor: "fake-c", VendorModel: "swift-2"},
		}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2"}}},
	}
	ctx := context.Background()
	listed := map[string]core.Listing{"fake-a": listing("fake-a", "swift-3-a", "acme/swift-3"), "fake-b": listing("fake-b", "swift-3", "acme/swift-3")}
	got, err := s.buildSpec(ctx, st.snap, from, swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3-a", Weight: 2, Limits: core.Limits{RPM: 60}, Lane: core.LaneFlex,
			TimeoutMS: 9000, On: map[core.ErrorKind]core.Action{core.ErrTimeout: core.ActionRetry}}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3"}}},
	}
	if !reflect.DeepEqual(got.Route, want) {
		t.Errorf("route %+v, want %+v", got.Route, want)
	}
	if got.Catalog != "acme/swift-3" || got.Family != "" || !slices.Equal(got.Types, from.Types) {
		t.Errorf("catalog %q, family %q, types %v", got.Catalog, got.Family, got.Types)
	}

	got, err = s.buildSpec(ctx, st.snap, from, swift3(), map[string]core.Listing{"fake-c": listing("fake-c", "swift-3", "acme/swift-3")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Route) != 1 || len(got.Route[0].Vendors) != 1 || got.Route[0].Vendors[0].Vendor != "fake-c" {
		t.Errorf("with fake-c only: route %+v, want one tier of fake-c", got.Route)
	}

	_, err = s.buildSpec(ctx, st.snap, from, swift3(), map[string]core.Listing{})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "no vendor in the route serves acme/swift-3" {
		t.Errorf("no listing: %v, want invalid", err)
	}
}

func TestBuildSpecPrices(t *testing.T) {
	st := newCatStore()
	st.snap.Vendors["fake-b"] = core.VendorSpec{Adapter: "anthropic", Catalog: &core.VendorCatalog{Provider: "demo-b", Prices: "manual"}}
	st.offers = []core.Offer{
		{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", Price: core.Price{Input: 3, Output: 12, AsOf: "2026-11-20"},
			SourceURL: "https://example.com/acme/catalog"},
		{Provider: "demo-b", ProviderModel: "swift-3", ModelID: "acme/swift-3", Price: core.Price{Input: 3, Output: 12}},
	}
	s := newCatService(t, st)
	from := swift2()
	from.Route[1].Vendors[0].Price = &core.Price{Input: 2.5, Output: 9, Source: "manual"}
	listed := map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3"), "fake-b": listing("fake-b", "swift-3", "acme/swift-3")}
	got, err := s.buildSpec(context.Background(), st.snap, from, swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	wantA := core.Price{Input: 3, Output: 12, AsOf: "2026-11-20", SourceURL: "https://example.com/acme/catalog", Source: "catalog"}
	if !reflect.DeepEqual(got.Price, wantA) {
		t.Errorf("model price %+v, want fake-a's %+v", got.Price, wantA)
	}
	if a := got.Route[0].Vendors[0]; a.Price != nil {
		t.Errorf("fake-a has its own price %+v, want the model's", a.Price)
	}
	wantB := core.Price{Input: 2.5, Output: 9, Source: "carried"}
	if b := got.Route[1].Vendors[0]; b.Price == nil || !reflect.DeepEqual(*b.Price, wantB) {
		t.Errorf("fake-b price %+v, want %+v", b.Price, wantB)
	}
	if p := vendorPrice(got, "fake-b"); p.Source != "carried" {
		t.Errorf("vendorPrice(fake-b) = %+v", p)
	}

	// A vendor bound to no provider and a listing with no price carry the old model's price.
	st.snap.Vendors["fake-a"] = core.VendorSpec{Adapter: "openai"}
	got, err = s.buildSpec(context.Background(), st.snap, swift2(), swift3(), map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3")})
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.Price{Input: 2, Output: 8, Source: "carried"}); !reflect.DeepEqual(got.Price, want) {
		t.Errorf("unbound vendor: price %+v, want %+v", got.Price, want)
	}

	// A price the listing carries is used when the offer has none.
	l := listing("fake-a", "swift-3", "acme/swift-3")
	l.Facts = []byte(`{"price": {"input": 4, "output": 16}}`)
	got, err = s.buildSpec(context.Background(), st.snap, swift2(), swift3(), map[string]core.Listing{"fake-a": l})
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.Price{Input: 4, Output: 16, Source: "listing"}); !reflect.DeepEqual(got.Price, want) {
		t.Errorf("listing price: %+v, want %+v", got.Price, want)
	}
}

func TestBuildSpecCapabilities(t *testing.T) {
	st := newCatStore()
	levels := func(ls ...core.ThinkingLevel) []core.ThinkingLevel { return ls }
	st.offers = []core.Offer{
		{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", ContextWindow: 128000, MaxOutput: 8192,
			Capabilities: core.Capabilities{ThinkingLevels: levels(core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh), Tools: true,
				JSONSchema: true, Streaming: true}},
		{Provider: "demo-b", ProviderModel: "swift-3", ModelID: "acme/swift-3", ContextWindow: 64000, MaxOutput: 16384,
			Capabilities: core.Capabilities{ThinkingLevels: levels(core.ThinkingHigh, core.ThinkingMedium), JSONSchema: true, Streaming: true}},
	}
	s := newCatService(t, st)
	listed := map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3"), "fake-b": listing("fake-b", "swift-3", "acme/swift-3")}
	got, err := s.buildSpec(context.Background(), st.snap, swift2(), swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	want := core.Capabilities{ThinkingLevels: levels(core.ThinkingMedium, core.ThinkingHigh), JSONSchema: true, Streaming: true,
		ContextWindow: 64000, MaxOutputTokens: 8192}
	if !reflect.DeepEqual(got.Capabilities, want) {
		t.Errorf("capabilities %+v, want %+v", got.Capabilities, want)
	}

	// Offers whose capabilities are zero keep the old model's; the identity's limits come before the old model's.
	for i := range st.offers {
		st.offers[i].Capabilities, st.offers[i].ContextWindow, st.offers[i].MaxOutput = core.Capabilities{}, 0, 0
	}
	m := swift3()
	m.MaxOutput = 4096
	got, err = s.buildSpec(context.Background(), st.snap, swift2(), m, listed)
	if err != nil {
		t.Fatal(err)
	}
	old := swift2().Capabilities
	want = core.Capabilities{ThinkingLevels: old.ThinkingLevels, Tools: true, ContextWindow: 32000, MaxOutputTokens: 4096}
	if !reflect.DeepEqual(got.Capabilities, want) {
		t.Errorf("zero offer capabilities: %+v, want %+v", got.Capabilities, want)
	}
}
