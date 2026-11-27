// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

const importURL = "https://example.com/acme/catalog"

// importStore is newCatStore with acme/swift-1 in the catalog: offer demo-a/swift-1 at input 1 and output 4 with
// the levels low, medium and high, offer demo-b/swift-1 at 1.2 and 4.8 with low and high, and fake-a and fake-b
// each listing swift-1, matched to the identity.
func importStore() *catStore {
	st := newCatStore()
	st.models = []core.CatalogModel{{ID: "acme/swift-1", Lab: "acme", Name: "swift-1", Family: "acme/swift", ReleaseDate: "2026-01-15",
		Status: "ga", ContextWindow: 128000, MaxOutput: 8192}}
	caps := func(levels ...core.ThinkingLevel) core.Capabilities {
		return core.Capabilities{ThinkingLevels: levels, Tools: true, JSONSchema: true, Streaming: true}
	}
	st.offers = []core.Offer{
		{Provider: "demo-a", ProviderModel: "swift-1", ModelID: "acme/swift-1", Price: core.Price{Input: 1, Output: 4}, SourceURL: importURL,
			Capabilities: caps(core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh), ContextWindow: 128000, MaxOutput: 8192, FetchedAt: now},
		{Provider: "demo-b", ProviderModel: "swift-1", ModelID: "acme/swift-1", Price: core.Price{Input: 1.2, Output: 4.8}, SourceURL: importURL,
			Capabilities: caps(core.ThinkingLow, core.ThinkingHigh), ContextWindow: 64000, MaxOutput: 8192, FetchedAt: now},
	}
	st.listings = []core.Listing{listing("fake-a", "swift-1", "acme/swift-1"), listing("fake-b", "swift-1", "acme/swift-1")}
	return st
}

// importSpec runs ImportSpec on project demo.
func importSpec(t *testing.T, s *Service, name, identity string, tiers ...[]string) (core.ModelSpec, error) {
	t.Helper()
	return s.ImportSpec(context.Background(), "demo", ImportRequest{Identity: identity, Name: name, Tiers: tiers})
}

func TestImportSpecFromCatalogAndListings(t *testing.T) {
	st := importStore()
	s := newCatService(t, st)
	got, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"})
	if err != nil {
		t.Fatal(err)
	}
	want := core.ModelSpec{Catalog: "acme/swift-1", Types: []core.OperationType{core.TypeChat},
		Capabilities: core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh},
			Tools: true, JSONSchema: true, Streaming: true, ContextWindow: 128000, MaxOutputTokens: 8192},
		Price: core.Price{Input: 1, Output: 4, Source: "catalog", SourceURL: importURL, AsOf: "2026-11-20"},
		Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-1"}}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spec\n%+v\nwant\n%+v", got, want)
	}
	if len(st.puts) != 0 {
		t.Errorf("ImportSpec wrote %+v; it writes nothing", st.puts)
	}

	// An as_of the source gave is kept.
	st.offers[0].Price.AsOf = "2026-11-02"
	got, err = importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"})
	if err != nil || got.Price.AsOf != "2026-11-02" {
		t.Errorf("price %+v (%v), want the offer's own as_of 2026-11-02", got.Price, err)
	}
}

func TestImportSpecTwoTiers(t *testing.T) {
	st := importStore()
	s := newCatService(t, st)
	got, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"}, []string{"fake-b"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Price.Input != 1 || got.Price.Output != 4 || got.Price.Source != "catalog" {
		t.Errorf("model price %+v, want fake-a's", got.Price)
	}
	if len(got.Route) != 2 || got.Route[0].Vendors[0].Price != nil {
		t.Fatalf("route %+v, want two tiers and fake-a at the model's price", got.Route)
	}
	wantB := core.Price{Input: 1.2, Output: 4.8, Source: "catalog", SourceURL: importURL, AsOf: "2026-11-20"}
	if b := got.Route[1].Vendors[0]; b.Vendor != "fake-b" || b.VendorModel != "swift-1" || b.Price == nil || !reflect.DeepEqual(*b.Price, wantB) {
		t.Errorf("fake-b %+v, want swift-1 at %+v", b, wantB)
	}
	if !slices.Equal(got.Capabilities.ThinkingLevels, []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}) {
		t.Errorf("thinking levels %v, want the levels both offers accept: low, high", got.Capabilities.ThinkingLevels)
	}
	if got.Capabilities.ContextWindow != 64000 {
		t.Errorf("context window %d, want the smaller offer's 64000", got.Capabilities.ContextWindow)
	}

	// A vendor that lists the identity under another id is sent that id.
	st.listings[1] = listing("fake-b", "swift-1-2026", "acme/swift-1")
	got, err = importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"}, []string{"fake-b"})
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Route[1].Vendors[0]; b.VendorModel != "swift-1-2026" || b.Price == nil || b.Price.Input != 1.2 {
		t.Errorf("fake-b %+v, want swift-1-2026 at demo-b's price", b)
	}

	// Of several ids a vendor lists for it, the one of the provider's offer; with no offer, the first by id.
	st.listings = append(st.listings, listing("fake-a", "a-swift-1", "acme/swift-1"), listing("fake-c", "swift-1-z", "acme/swift-1"),
		listing("fake-c", "swift-1-b", "acme/swift-1"))
	got, err = importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a", "fake-c"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := []string{got.Route[0].Vendors[0].VendorModel, got.Route[0].Vendors[1].VendorModel}; !slices.Equal(ids, []string{"swift-1", "swift-1-b"}) {
		t.Errorf("ids %v, want fake-a's offer id swift-1 and fake-c's first id swift-1-b", ids)
	}
	// fake-c has no offer: it has no price, so it is priced at the model's, and it does not narrow the levels.
	if c := got.Route[0].Vendors[1]; c.Price != nil || len(got.Capabilities.ThinkingLevels) != 3 {
		t.Errorf("fake-c %+v, levels %v", c, got.Capabilities.ThinkingLevels)
	}
}

func TestImportSpecListingPrice(t *testing.T) {
	st := importStore()
	st.offers = append(st.offers, core.Offer{Provider: "demo-c", ProviderModel: "swift-1", ModelID: "acme/swift-1", FetchedAt: now})
	l := listing("fake-c", "swift-1", "acme/swift-1")
	l.Facts = json.RawMessage(`{"status": "ga", "price": {"input": 0.9, "output": 3.6}}`)
	st.listings = append(st.listings, l)
	s := newCatService(t, st)
	got, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-c"}, []string{"fake-a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.Price{Input: 0.9, Output: 3.6, Source: "listing"}); !reflect.DeepEqual(got.Price, want) {
		t.Errorf("model price %+v, want fake-c's listed %+v", got.Price, want)
	}
	if a := got.Route[1].Vendors[0]; a.Price == nil || a.Price.Source != "catalog" || a.Price.Input != 1 {
		t.Errorf("fake-a %+v, want its catalog price", a)
	}

	// A vendor with no price anywhere has none.
	st.listings[2].Facts = nil
	got, err = importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-c"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.ValueOf(got.Price).IsZero() || got.Route[0].Vendors[0].Price != nil {
		t.Errorf("price %+v, route %+v, want none", got.Price, got.Route)
	}
}

func TestImportSpecManualVendor(t *testing.T) {
	st := importStore()
	st.snap.Vendors["fake-a"] = core.VendorSpec{Adapter: "openai", Catalog: &core.VendorCatalog{Provider: "demo-a", Prices: "manual"}}
	st.listings[0].Facts = json.RawMessage(`{"price": {"input": 0.5, "output": 2}}`)
	s := newCatService(t, st)
	got, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"}, []string{"fake-b"})
	if err != nil {
		t.Fatal(err)
	}
	want := core.Price{Input: 1.2, Output: 4.8, Source: "catalog", SourceURL: importURL, AsOf: "2026-11-20"}
	if !reflect.DeepEqual(got.Price, want) {
		t.Errorf("model price %+v, want fake-b's %+v", got.Price, want)
	}
	if a, b := got.Route[0].Vendors[0], got.Route[1].Vendors[0]; a.Price != nil || b.Price != nil {
		t.Errorf("fake-a %+v, fake-b %+v, want neither with a price of its own", a, b)
	}
	// Its offer's capabilities still count: it is a route vendor.
	if !slices.Equal(got.Capabilities.ThinkingLevels, []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}) {
		t.Errorf("thinking levels %v", got.Capabilities.ThinkingLevels)
	}
}

func TestImportSpecRefuses(t *testing.T) {
	st := importStore()
	s := newCatService(t, st)
	for _, c := range []struct {
		name, identity string
		tiers          [][]string
		kind           error
		msg            string
	}{
		{"swift-9", "acme/swift-9", [][]string{{"fake-a"}}, core.ErrNotFound,
			"catalog model acme/swift-9 does not exist: find one with bobr catalog search"},
		{"swift-1", "acme/swift-1", [][]string{{"fake-a"}, {"fake-c"}}, core.ErrInvalid,
			"fake-c does not list acme/swift-1: run bobr catalog sync --source vendors, or add the model by hand with bobr model add"},
		{"swift-1", "acme/swift-1", [][]string{{"fake-z"}}, core.ErrInvalid, "fake-z"},
		{"swift-1", "acme/swift-1", nil, core.ErrInvalid, "tiers is empty"},
		{"swift-1", "acme/swift-1", [][]string{{"fake-a"}, {}}, core.ErrInvalid, "tier 2 has no vendor"},
		{"swift-1", "acme/swift-1", [][]string{{"fake-a"}, {"fake-b", "fake-a"}}, core.ErrInvalid, "vendor fake-a is named twice"},
		{"swift-1", "acme/swift-1", slices.Repeat([][]string{{"fake-a"}}, 9), core.ErrInvalid, "9 tiers; at most 8"},
		{"swift-1", "acme/swift-1", [][]string{slices.Repeat([]string{"fake-a"}, 9)}, core.ErrInvalid, "tier 1 has 9 vendors; at most 8"},
		{"Swift-1", "acme/swift-1", [][]string{{"fake-a"}}, core.ErrInvalid, `the model name "Swift-1" is not valid`},
		{"swift-1", "swift-1", [][]string{{"fake-a"}}, core.ErrInvalid, "the identity must be <lab>/<model>"},
		{"swift-1", "acme/", [][]string{{"fake-a"}}, core.ErrInvalid, "the identity must be <lab>/<model>"},
		{"swift-2", "acme/swift-1", [][]string{{"fake-a"}}, core.ErrExists,
			"model swift-2 exists; import makes a new model: pick another name"},
		{"swift", "acme/swift-1", [][]string{{"fake-a"}}, core.ErrExists, "a family is named swift; a model and a family may not share a name"},
	} {
		_, err := importSpec(t, s, c.name, c.identity, c.tiers...)
		if !errors.Is(err, c.kind) || err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("import %s %s %v: %v, want %v with %q", c.name, c.identity, c.tiers, err, c.kind, c.msg)
		}
	}

	// A listing that is gone does not count.
	st.listings[1].GoneSince = now
	_, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"}, []string{"fake-b"})
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "fake-b does not list acme/swift-1") {
		t.Errorf("gone listing: %v, want invalid naming fake-b", err)
	}
	if len(st.puts) != 0 {
		t.Errorf("a refused import wrote %+v", st.puts)
	}
}

func TestImportSpecNeverMatchesLoosely(t *testing.T) {
	st := importStore()
	// fake-a lists only Swift-1, which no rule matched; fake-b lists swift-1, matched to another identity.
	unmatched := listing("fake-a", "Swift-1", "")
	unmatched.MatchedBy = ""
	st.listings = []core.Listing{unmatched, listing("fake-b", "swift-1", "acme/swift-10")}
	s := newCatService(t, st)
	for _, vendor := range []string{"fake-a", "fake-b"} {
		_, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{vendor})
		if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), vendor+" does not list acme/swift-1") {
			t.Errorf("%s: %v, want invalid: it lists no id matched to acme/swift-1", vendor, err)
		}
	}
}

// importCounts is a catStore that counts what ImportSpec reads.
type importCounts struct {
	*catStore
	offers  int      // OffersFor calls
	vendors []string // the vendor of each ListListings call
}

func (c *importCounts) OffersFor(ctx context.Context, provider, modelID string) ([]core.Offer, error) {
	c.offers++
	return c.catStore.OffersFor(ctx, provider, modelID)
}

func (c *importCounts) ListListings(ctx context.Context, project, vendor string) ([]core.Listing, error) {
	c.vendors = append(c.vendors, vendor)
	return c.catStore.ListListings(ctx, project, vendor)
}

// An import reads the identity's offers once, and only the listings of the vendors it names.
func TestImportSpecReadsOnce(t *testing.T) {
	st := &importCounts{catStore: importStore()}
	st.listings = append(st.listings, listing("fake-c", "swift-1", "acme/swift-1")) // a vendor the import does not name
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: &http.Client{}, Clock: fakeClock{now}, Log: log})
	if _, err := importSpec(t, s, "swift-1", "acme/swift-1", []string{"fake-a"}, []string{"fake-b"}); err != nil {
		t.Fatal(err)
	}
	if st.offers != 1 || !slices.Equal(st.vendors, []string{"fake-a", "fake-b"}) {
		t.Errorf("read the offers %d times and the listings of %q, want once and fake-a, fake-b", st.offers, st.vendors)
	}
}
