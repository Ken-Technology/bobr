// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// catStore is an in-memory catalog for the planner's tests: project demo's snapshot, catalog models, offers,
// listings and moves, the model and family writes, and the review items and notices it is given. Any other
// method panics. A write and a stored move or notice answer the context's error once it is done.
type catStore struct {
	core.Store
	snap      *core.Snapshot
	models    []core.CatalogModel
	offers    []core.Offer
	offersErr error // OffersFor answers it when set
	listings  []core.Listing
	moves     []core.Move // newest first
	updates   []core.Move // what UpdateMove was given
	reviews   []core.ReviewItem
	notices   []core.Notice
	puts      []core.PutObject
	afterPut  func(in core.PutObject) // called after each write that did not fail
	locked    map[string]bool         // the locks held
}

// Put writes a model or a family into a new snapshot, expecting the version given.
func (f *catStore) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	version := int64(0)
	if _, ok := f.snap.Models[in.Name]; ok && in.Kind == core.KindModel {
		version = 1
	}
	if in.Kind == core.KindFamily {
		version = f.snap.FamilyVersion[in.Name]
	}
	if in.ExpectedVersion != nil && *in.ExpectedVersion != version {
		return nil, nil, core.Errorf(core.ErrVersionConflict, "%s %s is at version %d", in.Kind, in.Name, version)
	}
	f.puts = append(f.puts, in)
	change := &core.Change{ID: int64(len(f.puts)), Project: in.Project, Kind: in.Kind, Name: in.Name, Version: version + 1}
	if !in.DryRun {
		snap := *f.snap
		snap.Models, snap.Families, snap.FamilyVersion = maps.Clone(snap.Models), maps.Clone(snap.Families), maps.Clone(snap.FamilyVersion)
		snap.LastChangeID++
		var err error
		switch in.Kind {
		case core.KindModel:
			var spec core.ModelSpec
			err = json.Unmarshal(in.Spec, &spec)
			snap.Models[in.Name] = spec
		case core.KindFamily:
			var spec core.FamilySpec
			err = json.Unmarshal(in.Spec, &spec)
			snap.Families[in.Name], snap.FamilyVersion[in.Name] = spec, version+1
		}
		if err != nil {
			return nil, nil, err
		}
		f.snap = &snap
	}
	if f.afterPut != nil {
		f.afterPut(in)
	}
	return &core.Object{Project: in.Project, Kind: in.Kind, Name: in.Name, Version: version + 1, Spec: in.Spec}, change, nil
}

func (f *catStore) AddMove(ctx context.Context, m core.Move) (core.Move, error) {
	if err := ctx.Err(); err != nil {
		return core.Move{}, err
	}
	m.ID = int64(len(f.moves) + 1)
	f.moves = append([]core.Move{m}, f.moves...)
	return m, nil
}

func (f *catStore) UpdateMove(ctx context.Context, m core.Move) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for i := range f.moves {
		if f.moves[i].Project == m.Project && f.moves[i].ID == m.ID {
			f.moves[i].Status, f.moves[i].Measured, f.moves[i].MeasuredAt, f.moves[i].Evals = m.Status, m.Measured, m.MeasuredAt, m.Evals
			f.updates = append(f.updates, m)
			return nil
		}
	}
	return core.Errorf(core.ErrNotFound, "move %d does not exist", m.ID)
}

func (f *catStore) TryLock(_ context.Context, name string) (func(), bool, error) {
	if f.locked[name] {
		return nil, false, nil
	}
	if f.locked == nil {
		f.locked = map[string]bool{}
	}
	f.locked[name] = true
	return func() { delete(f.locked, name) }, true, nil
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
	if f.offersErr != nil {
		return nil, f.offersErr
	}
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

// ListReview lists the items of the query's project and the server's, newest first.
func (f *catStore) ListReview(_ context.Context, q core.ReviewQuery) ([]core.ReviewItem, error) {
	status := cmp.Or(q.Status, "open")
	out := []core.ReviewItem{}
	for _, r := range slices.Backward(f.reviews) {
		if (r.Project == q.Project || r.Project == "") && (status == "all" || r.Status == status) && (q.Kind == "" || r.Kind == q.Kind) &&
			(q.ID == 0 || r.ID == q.ID) {
			out = append(out, r)
		}
	}
	return out, nil
}

// ResolveReview gives an open item the project can see a status, as the store's close does.
func (f *catStore) ResolveReview(_ context.Context, project string, id int64, status, by, reason string, at time.Time) (core.ReviewItem, error) {
	for i, r := range f.reviews {
		if r.ID != id || r.Project != project && r.Project != "" {
			continue
		}
		if r.Status != "open" {
			return core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d is already %s", id, r.Status)
		}
		f.reviews[i].Status, f.reviews[i].ResolvedAt, f.reviews[i].ResolvedBy, f.reviews[i].Reason = status, at, by, reason
		return f.reviews[i], nil
	}
	return core.ReviewItem{}, core.Errorf(core.ErrNotFound, "review item %d does not exist", id)
}

func (f *catStore) AddNotice(ctx context.Context, n core.Notice) (core.Notice, error) {
	if err := ctx.Err(); err != nil {
		return core.Notice{}, err
	}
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
	from.ReserveMS = 3000
	from.Route = []core.Tier{
		{Vendors: []core.RouteVendor{
			{Vendor: "fake-a", VendorModel: "swift-2", Weight: 2, Limits: core.Limits{RPM: 60}, Lane: core.LaneFlex, TimeoutMS: 9000,
				On: map[core.ErrorKind]core.Action{core.ErrTimeout: core.ActionRetry}},
			{Vendor: "fake-c", VendorModel: "swift-2"},
		}},
		// The entry's request caps are the operator's, not facts of the model: the new model's entry keeps them.
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", MaxTokens: 3000, Reasoning: core.ThinkingLow}}},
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
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3", MaxTokens: 3000, Reasoning: core.ThinkingLow}}},
	}
	if !reflect.DeepEqual(got.Route, want) {
		t.Errorf("route %+v, want %+v", got.Route, want)
	}
	// fake-a is flex, so fake-b's is the only tier a live call walks: the route keeps no reserve (core.CanReserve).
	if got.Catalog != "acme/swift-3" || got.Family != "" || !slices.Equal(got.Types, from.Types) || got.ReserveMS != 0 {
		t.Errorf("catalog %q, family %q, types %v, reserve %d", got.Catalog, got.Family, got.Types, got.ReserveMS)
	}

	// One tier left keeps no reserve (core.CanReserve): there is no earlier tier to cut.
	got, err = s.buildSpec(ctx, st.snap, from, swift3(), map[string]core.Listing{"fake-c": listing("fake-c", "swift-3", "acme/swift-3")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Route) != 1 || len(got.Route[0].Vendors) != 1 || got.Route[0].Vendors[0].Vendor != "fake-c" || got.ReserveMS != 0 {
		t.Errorf("with fake-c only: route %+v reserve %d, want one tier of fake-c and no reserve", got.Route, got.ReserveMS)
	}

	_, err = s.buildSpec(ctx, st.snap, from, swift3(), map[string]core.Listing{})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "no vendor in the route serves acme/swift-3" {
		t.Errorf("no listing: %v, want invalid", err)
	}
}

// TestBuildSpecReserve: the built model keeps the old reserve_ms only when its route passes the validator's count
// of live tiers, so the build is never refused for it. A route left with one live tier and a batch tier drops it.
func TestBuildSpecReserve(t *testing.T) {
	st := newCatStore()
	s := newCatService(t, st)
	from := swift2()
	from.ReserveMS = 3000
	from.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "swift-2"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", Lane: core.LaneBatch}}},
	}
	for _, c := range []struct {
		name    string
		vendors []string
		tiers   int
		reserve int
	}{
		{"every vendor", []string{"fake-a", "fake-b", "fake-c"}, 3, 3000},
		{"one live tier and a batch tier", []string{"fake-a", "fake-b"}, 2, 0},
	} {
		listed := map[string]core.Listing{}
		for _, v := range c.vendors {
			listed[v] = listing(v, "swift-3", "acme/swift-3")
		}
		got, err := s.buildSpec(context.Background(), st.snap, from, swift3(), listed)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(got.Route) != c.tiers || got.ReserveMS != c.reserve {
			t.Errorf("%s: %d tiers, reserve %d; want %d tiers, reserve %d", c.name, len(got.Route), got.ReserveMS, c.tiers, c.reserve)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := core.DecodeSpec(core.KindModel, raw); err != nil {
			t.Errorf("%s: the built model is refused: %v", c.name, err)
		}
	}
}

// A built entry keeps its reasoning only while the new model's capabilities give it a thinking budget under its
// max_tokens: else a write would refuse the model, and the family move would never land.
func TestBuildSpecDropsReasoningOverBudget(t *testing.T) {
	st := newCatStore()
	// swift-3's offers take low and high only, so medium maps up to high, whose 4096 is over fake-a's 3000.
	st.offers = []core.Offer{
		{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", Capabilities: core.Capabilities{
			ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}}},
		{Provider: "demo-b", ProviderModel: "swift-3", ModelID: "acme/swift-3", Capabilities: core.Capabilities{
			ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingHigh}}},
	}
	s := newCatService(t, st)
	from := swift2()
	from.Capabilities.ThinkingLevels = []core.ThinkingLevel{core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh}
	from.Capabilities.ThinkingBudgets = map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingMedium: 2048, core.ThinkingHigh: 4096}
	from.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2", MaxTokens: 3000, Reasoning: core.ThinkingMedium}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", MaxTokens: 3000, Reasoning: core.ThinkingLow}}},
	}
	listed := map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3"), "fake-b": listing("fake-b", "swift-3", "acme/swift-3")}
	got, err := s.buildSpec(context.Background(), st.snap, from, swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := got.Route[0].Vendors[0], got.Route[1].Vendors[0]; a.Reasoning != core.ThinkingUnset || a.MaxTokens != 3000 ||
		b.Reasoning != core.ThinkingLow || b.MaxTokens != 3000 {
		t.Fatalf("fake-a %+v, fake-b %+v; want fake-a's reasoning gone, fake-b's kept, both capped at 3000", a, b)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.DecodeSpec(core.KindModel, raw); err != nil {
		t.Fatalf("the built model is refused: %v", err)
	}
}

// A built model whose max output is below an entry's kept max_tokens: a call that sets none sends the new max
// output, not the entry's bound, which the old model's larger max output allowed.
func TestBuildSpecCapAboveMaxOutput(t *testing.T) {
	st := newCatStore()
	st.offers = []core.Offer{{Provider: "demo-b", ProviderModel: "swift-3", ModelID: "acme/swift-3", MaxOutput: 4096}}
	s := newCatService(t, st)
	from := swift2()
	from.Capabilities.MaxOutputTokens = 64000
	from.Route = []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", MaxTokens: 32000}}}}
	got, err := s.buildSpec(context.Background(), st.snap, from, swift3(), map[string]core.Listing{"fake-b": listing("fake-b", "swift-3", "acme/swift-3")})
	if err != nil {
		t.Fatal(err)
	}
	rv := got.Route[0].Vendors[0]
	if got.Capabilities.MaxOutputTokens != 4096 || rv.MaxTokens != 32000 {
		t.Fatalf("max output %d, entry max_tokens %d; want 4096 and the kept 32000", got.Capabilities.MaxOutputTokens, rv.MaxTokens)
	}
	for _, asked := range []int{0, 50000} {
		req := core.Request{MaxTokens: asked}
		rv.Shape(&req, core.ThinkingUnset, got.Capabilities, thinking.Ladder{})
		if req.MaxTokens != 4096 {
			t.Errorf("a call asking %d sends %d max tokens, want the new max output 4096", asked, req.MaxTokens)
		}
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
	from.Route[1].Vendors[0].Price = &core.Price{Input: 2.5, Output: 9, Source: "manual", SourceURL: "https://example.com/b/prices",
		AsOf: "2026-06-01"}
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

	// The catalog's price is the standard one: a flex entry and a service-tier entry with a price of their own carry
	// it; an entry with no price billed at the model's price and still does.
	from = swift2()
	from.Route = []core.Tier{{Vendors: []core.RouteVendor{
		{Vendor: "fake-a", VendorModel: "swift-2"},
		{Vendor: "fake-a", VendorModel: "swift-2", Lane: core.LaneFlex, Price: &core.Price{Input: 1, Output: 4}},
		{Vendor: "fake-a", VendorModel: "swift-2", ServiceTier: "priority"},
		{Vendor: "fake-a", VendorModel: "swift-2", ServiceTier: "priority", Price: &core.Price{Input: 5, Output: 20}},
		{Vendor: "fake-a", VendorModel: "swift-2", Lane: core.LaneBatch},
	}}}
	got, err = s.buildSpec(context.Background(), st.snap, from, swift3(), map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3")})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Price, wantA) {
		t.Errorf("lanes: model price %+v, want the sync entry's %+v", got.Price, wantA)
	}
	vs := got.Route[0].Vendors
	if len(vs) != 5 || vs[0].Price != nil {
		t.Fatalf("lanes: route %+v, want five entries, the sync one on the model's price", vs)
	}
	if want := (core.Price{Input: 1, Output: 4, Source: "carried"}); vs[1].Price == nil || !reflect.DeepEqual(*vs[1].Price, want) {
		t.Errorf("flex entry price %+v, want %+v", vs[1].Price, want)
	}
	if vs[2].Price != nil {
		t.Errorf("priority entry with no price: price %+v, want none (the model's)", vs[2].Price)
	}
	if want := (core.Price{Input: 5, Output: 20, Source: "carried"}); vs[3].Price == nil || !reflect.DeepEqual(*vs[3].Price, want) {
		t.Errorf("priority entry with a price: price %+v, want %+v", vs[3].Price, want)
	}
	if vs[4].Price != nil {
		t.Errorf("batch entry with no price: price %+v, want none (the model's)", vs[4].Price)
	}

	// A fast entry is copied as a standard one, with no speed and no price of its own: whether the new model has a
	// fast mode, and at what rate, the old entry does not say. First in the route, it gives the model a standard
	// price by the source rule (fake-b's prices are manual: the old model's, carried), never the old fast rate.
	from = swift2()
	from.Route = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", Speed: core.SpeedFast, Price: &core.Price{Input: 6, Output: 24}}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}}},
	}
	got, err = s.buildSpec(context.Background(), st.snap, from, swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	if fe := got.Route[0].Vendors[0]; fe.Vendor != "fake-b" || fe.Speed != "" || fe.Price != nil {
		t.Errorf("fast entry copied as %s speed %q price %+v, want fake-b standard on the model's price", fe.Vendor, fe.Speed, fe.Price)
	}
	if want := (core.Price{Input: 2, Output: 8, Source: "carried"}); !reflect.DeepEqual(got.Price, want) {
		t.Errorf("fast: model price %+v, want the old model's standard price %+v", got.Price, want)
	}
	if p := got.Route[1].Vendors[0].Price; p == nil || !reflect.DeepEqual(*p, wantA) {
		t.Errorf("standard entry price %+v, want fake-a's %+v", p, wantA)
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

// TestBuildPriceCarriesAFastPrice: the catalog's one standard price is not a fast rate, so a fast entry with a price
// of its own carries it, as a batch or flex entry does.
func TestBuildPriceCarriesAFastPrice(t *testing.T) {
	vc := &core.VendorCatalog{Provider: "fake-a"}
	offer := core.Offer{Price: core.Price{Input: 0.8, Output: 3.2}}
	fast := core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1", Speed: core.SpeedFast, Price: &core.Price{Input: 3, Output: 12}}
	if p := buildPrice(vc, offer, true, core.Listing{}, core.ModelSpec{}, fast); p.Source != "carried" || p.Input != 3 {
		t.Errorf("fast entry: %+v, want its own price carried", p)
	}
	std := core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1"}
	if p := buildPrice(vc, offer, true, core.Listing{}, core.ModelSpec{}, std); p.Source != "catalog" || p.Input != 0.8 {
		t.Errorf("standard entry: %+v, want the offer's price", p)
	}
}

// A built entry drops the old entry's no_temperature with its capabilities: the new model's capabilities, from the
// catalog, decide whether a call at it sends a temperature.
func TestBuildSpecDropsEntryNoTemperature(t *testing.T) {
	st := newCatStore()
	st.offers = []core.Offer{
		{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", Capabilities: core.Capabilities{Tools: true}},
		{Provider: "demo-b", ProviderModel: "swift-3", ModelID: "acme/swift-3", Capabilities: core.Capabilities{Tools: true, NoTemperature: true}},
	}
	s := newCatService(t, st)
	keep := false
	from := swift2()
	from.Route[1].Vendors[0].NoTemperature = &keep // swift-2 at fake-b takes a temperature
	from.Route[1].Vendors[0].Capabilities = &core.Capabilities{}
	listed := map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3"), "fake-b": listing("fake-b", "swift-3", "acme/swift-3")}
	got, err := s.buildSpec(context.Background(), st.snap, from, swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Capabilities.NoTemperature {
		t.Fatalf("capabilities %+v: an offer that takes no temperature is enough to send none", got.Capabilities)
	}
	for _, tier := range got.Route {
		for _, rv := range tier.Vendors {
			if rv.NoTemperature != nil || rv.Capabilities != nil || !rv.DropsTemperature(got.Capabilities) {
				t.Errorf("entry %s: no_temperature %v, capabilities %v; want neither, and no temperature sent", rv.Vendor, rv.NoTemperature, rv.Capabilities)
			}
		}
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
			Capabilities: core.Capabilities{ThinkingLevels: levels(core.ThinkingHigh, core.ThinkingMedium), JSONSchema: true, Streaming: true,
				NoTemperature: true}},
	}
	s := newCatService(t, st)
	listed := map[string]core.Listing{"fake-a": listing("fake-a", "swift-3", "acme/swift-3"), "fake-b": listing("fake-b", "swift-3", "acme/swift-3")}
	from := swift2()
	from.Capabilities.ThinkingBudgets = map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingHigh: 8192}
	got, err := s.buildSpec(context.Background(), st.snap, from, swift3(), listed)
	if err != nil {
		t.Fatal(err)
	}
	// The old model's budget of each level the new one keeps: high, not low. One offer that takes no temperature
	// is enough to send none.
	want := core.Capabilities{ThinkingLevels: levels(core.ThinkingMedium, core.ThinkingHigh), JSONSchema: true, Streaming: true,
		ContextWindow: 64000, MaxOutputTokens: 8192, ThinkingBudgets: map[core.ThinkingLevel]int{core.ThinkingHigh: 8192}, NoTemperature: true}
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

// Gate 60's holds: a model id that is not a model name, a name another model or a family has, and no route vendor
// that serves it. A store that fails is not a hold: the next run tries again.
func TestGateBuildHolds(t *testing.T) {
	ctx := context.Background()
	s, st, p := swiftPlan(t, listing("fake-a", "swift-3", "acme/swift-3"))
	odd := swift3()
	odd.Name = "Swift 3"
	if v := gateBuild(ctx, s, p, odd); v.Kind != "hold" || v.Reason != "acme/swift-3's model id is not a model name" {
		t.Errorf("not a model name: %+v", v)
	}
	snap := *p.Snap
	snap.Families = map[string]core.FamilySpec{"swift": p.Family, "swift-3": {CatalogFamily: "acme/other", Current: "swift-2"}}
	p.Snap = &snap
	if v := gateBuild(ctx, s, p, swift3()); v.Kind != "hold" || v.Reason != "model name swift-3 is taken by family swift-3" {
		t.Errorf("taken by a family: %+v", v)
	}
	snap.Families = map[string]core.FamilySpec{"swift": p.Family}
	snap.Models = map[string]core.ModelSpec{"swift-2": swift2(), "swift-3": {Types: []core.OperationType{core.TypeChat}}}
	if v := gateBuild(ctx, s, p, swift3()); v.Kind != "hold" || v.Reason != "model name swift-3 is taken by a model that is not acme/swift-3" {
		t.Errorf("taken by a model: %+v", v)
	}
	snap.Models = map[string]core.ModelSpec{"swift-2": swift2()}

	st.offersErr = errors.New("connection refused")
	if v := gateBuild(ctx, s, p, swift3()); v.Kind != "later" {
		t.Errorf("a store error: %+v, want later", v)
	}
	st.offersErr = nil
	p.Listed = map[string][]core.Listing{}
	if v := gateBuild(ctx, s, p, swift3()); v.Kind != "hold" || v.Reason != "no vendor in the route serves acme/swift-3" {
		t.Errorf("no route vendor: %+v", v)
	}
	if len(st.puts) != 0 {
		t.Errorf("a hold wrote %+v", st.puts)
	}
}
