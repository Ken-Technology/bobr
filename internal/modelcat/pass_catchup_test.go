// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
)

// catchupStore is catStore with model versions and change rows, newest first, for the catch-up pass.
type catchupStore struct {
	*catStore
	versions map[string]int64
	changes  map[string][]core.Change
	conflict bool             // the next model write answers a version conflict
	movesErr map[string]error // ListMoves answers it for that family
}

func (c *catchupStore) ListMoves(ctx context.Context, project, family string) ([]core.Move, error) {
	if err := c.movesErr[family]; err != nil {
		return nil, err
	}
	return c.catStore.ListMoves(ctx, project, family)
}

func (c *catchupStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	spec, ok := c.snap.Models[name]
	if !ok || kind != core.KindModel {
		return nil, core.Errorf(core.ErrNotFound, "%s %s does not exist", kind, name)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	return &core.Object{Project: project, Kind: kind, Name: name, Version: c.versions[name], Spec: raw}, nil
}

func (c *catchupStore) ListChanges(_ context.Context, _ string, _ core.Kind, name string, _ int64, limit int) ([]core.Change, error) {
	cs := c.changes[name]
	return slices.Clone(cs[:min(limit, len(cs))]), nil
}

// Put records a model write's change row, expecting the model's version.
func (c *catchupStore) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	if in.Kind == core.KindModel {
		if c.conflict || in.ExpectedVersion != nil && *in.ExpectedVersion != c.versions[in.Name] {
			c.conflict = false
			return nil, nil, core.Errorf(core.ErrVersionConflict, "model %s is at version %d", in.Name, c.versions[in.Name])
		}
		c.versions[in.Name]++
		c.changes[in.Name] = append([]core.Change{{Kind: in.Kind, Name: in.Name, Version: c.versions[in.Name], Reason: in.Reason,
			Actor: in.Actor, ActorKind: in.ActorKind}}, c.changes[in.Name]...)
		in.ExpectedVersion = nil
	}
	return c.catStore.Put(ctx, in)
}

// catchupSetup is family swift moved from swift-2 (the template route given) to swift-3, which the planner built
// on fake-a alone; demo-a and demo-b offer acme/swift-3 at input 3, output 12; fake-a lists swift-3.
func catchupSetup(t *testing.T, template []core.Tier) (*Service, *catchupStore) {
	t.Helper()
	st := newCatStore()
	from := swift2()
	from.Route = template
	price := core.Price{Input: 3, Output: 12, Source: "catalog"}
	st.snap.Models = map[string]core.ModelSpec{
		"swift-2": from,
		"swift-3": {Family: "swift", Catalog: "acme/swift-3", Types: []core.OperationType{core.TypeChat}, Price: price,
			Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}}}},
	}
	st.snap.Families["swift"] = core.FamilySpec{CatalogFamily: "acme/swift", Current: "swift-3", Follow: "latest"}
	st.offers = []core.Offer{
		{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", Price: core.Price{Input: 3, Output: 12}},
		{Provider: "demo-b", ProviderModel: "swift-3", ModelID: "acme/swift-3", Price: core.Price{Input: 3, Output: 12}},
		{Provider: "demo-c", ProviderModel: "swift-3", ModelID: "acme/swift-3", Price: core.Price{Input: 3, Output: 12}},
	}
	st.listings = []core.Listing{listing("fake-a", "swift-3", "acme/swift-3")}
	st.moves = []core.Move{{ID: 1, Project: "demo", Family: "swift", FromModel: "swift-2", ToModel: "swift-3", ToCatalog: "acme/swift-3",
		Trigger: "catalog", TemplateRoute: template, Status: "moved", CreatedAt: now}}
	cs := &catchupStore{catStore: st, versions: map[string]int64{"swift-2": 1, "swift-3": 1},
		changes: map[string][]core.Change{"swift-3": {{Kind: core.KindModel, Name: "swift-3", Version: 1,
			Reason: "build acme/swift-3 for family swift: served by fake-a", Actor: "catalog", ActorKind: "system"}}}}
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: cs, Registry: registry.New(cs, time.Minute, log), Client: &http.Client{}, Clock: fakeClock{now}, Log: log})
	return s, cs
}

// catchupRun runs the catch-up pass on project demo.
func catchupRun(t *testing.T, s *Service) *RunResult {
	t.Helper()
	rr := &RunResult{}
	if err := catchupPass(context.Background(), s, "demo", rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	return rr
}

// catchupTwoTiers is swift-2's route: fake-a in tier 1, fake-b in tier 2 at weight 3 with a limit, a rule and
// request caps.
func catchupTwoTiers() []core.Tier {
	return []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", Weight: 3, Limits: core.Limits{RPM: 60}, TimeoutMS: 9000,
			On: map[core.ErrorKind]core.Action{core.ErrTimeout: core.ActionRetry}, MaxTokens: 3000, Reasoning: core.ThinkingLow}}},
	}
}

func TestCatchUpPutsVendorBack(t *testing.T) {
	if !slices.ContainsFunc(passes, func(p planPass) bool { return p.order == 20 && p.name == "catchup" }) {
		t.Fatal("pass 20 catchup is not registered")
	}
	s, cs := catchupSetup(t, catchupTwoTiers())
	catchupRun(t, s)
	if len(cs.puts) != 0 {
		t.Fatalf("fake-b does not serve acme/swift-3 yet, and the pass wrote %+v", cs.puts)
	}

	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	rr := catchupRun(t, s)
	want := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3", Weight: 3, Limits: core.Limits{RPM: 60}, TimeoutMS: 9000,
			On: map[core.ErrorKind]core.Action{core.ErrTimeout: core.ActionRetry}, MaxTokens: 3000, Reasoning: core.ThinkingLow}}},
	}
	got := cs.snap.Models["swift-3"]
	if !reflect.DeepEqual(got.Route, want) {
		t.Fatalf("route\n got %+v\nwant %+v", got.Route, want)
	}
	if got.Catalog != "acme/swift-3" || got.Family != "swift" || !reflect.DeepEqual(got.Price, core.Price{Input: 3, Output: 12, Source: "catalog"}) {
		t.Errorf("other fields changed: %+v", got)
	}
	changes := cs.changes["swift-3"]
	if len(changes) != 2 || len(cs.puts) != 1 {
		t.Fatalf("changes %+v, puts %d; want one new change", changes, len(cs.puts))
	}
	if c := changes[0]; c.Actor != "catalog" || c.ActorKind != "system" ||
		c.Reason != "catch up: fake-b serves acme/swift-3 now; back in tier 2 as in swift-2's route" {
		t.Errorf("change %+v", c)
	}
	if put := cs.puts[0]; put.Kind != core.KindModel || put.Name != "swift-3" || put.DryRun {
		t.Errorf("put %+v", put)
	}
	if len(cs.moves) != 1 || len(cs.notices) != 0 || len(rr.Moves) != 0 || len(rr.Notices) != 0 || len(cs.reviews) != 0 {
		t.Errorf("moves %d, notices %d, review items %d: want one move and nothing new", len(cs.moves), len(cs.notices), len(cs.reviews))
	}
	snap, err := s.registry.Snapshot("demo")
	if err != nil || len(snap.Models["swift-3"].Route) != 2 {
		t.Errorf("the snapshot was not refreshed: %v", err)
	}

	catchupRun(t, s)
	if len(cs.puts) != 1 {
		t.Errorf("a second pass wrote %+v", cs.puts[1:])
	}
}

// The build drops the old model's reserve_ms from a route with one sync tier, since the validator needs two. When
// catch-up puts the second sync tier back, the model takes the old reserve back too, so its calls keep last-tier
// protection. A reserve the model already has is kept.
func TestCatchUpRestoresReserve(t *testing.T) {
	for name, c := range map[string]struct{ own, want int }{"none": {0, 3000}, "its own": {500, 500}} {
		t.Run(name, func(t *testing.T) {
			s, cs := catchupSetup(t, catchupTwoTiers())
			from := cs.snap.Models["swift-2"]
			from.ReserveMS = 3000
			cs.snap.Models["swift-2"] = from
			to := cs.snap.Models["swift-3"]
			to.ReserveMS = c.own // the build left none; a test-only start for the kept case
			cs.snap.Models["swift-3"] = to
			cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
			catchupRun(t, s)
			got := cs.snap.Models["swift-3"]
			if len(got.Route) != 2 || got.ReserveMS != c.want {
				t.Fatalf("swift-3 after catch-up: %d tiers, reserve_ms %d; want 2 and %d", len(got.Route), got.ReserveMS, c.want)
			}
		})
	}
	// With one sync tier still, no reserve is written: the validator would refuse it.
	template := catchupTwoTiers()
	template[1].Vendors[0].Lane = core.LaneFlex
	s, cs := catchupSetup(t, template)
	from := cs.snap.Models["swift-2"]
	from.ReserveMS = 3000
	cs.snap.Models["swift-2"] = from
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if got := cs.snap.Models["swift-3"]; len(got.Route) != 2 || got.ReserveMS != 0 {
		t.Fatalf("swift-3 with a flex second tier: %d tiers, reserve_ms %d; want 2 and 0", len(got.Route), got.ReserveMS)
	}
}

// A caught-up entry drops the template entry's no_temperature, as a built one does: the new model's capabilities
// decide whether a call at it sends a temperature.
func TestCatchUpDropsEntryNoTemperature(t *testing.T) {
	drop := true
	template := catchupTwoTiers()
	template[1].Vendors[0].NoTemperature = &drop // swift-2 at fake-b sends no temperature
	s, cs := catchupSetup(t, template)
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	route := cs.snap.Models["swift-3"].Route
	if len(route) != 2 || len(route[1].Vendors) != 1 || route[1].Vendors[0].Vendor != "fake-b" {
		t.Fatalf("route %+v, want fake-b back in tier 2", route)
	}
	if rv := route[1].Vendors[0]; rv.NoTemperature != nil {
		t.Errorf("fake-b's entry keeps no_temperature %v from swift-2's", *rv.NoTemperature)
	}
}

// A fast template entry is caught up as a standard one: no speed, and its price by the source rule (here the
// catalog's, which is the model's, so none of its own), never the old model's fast rate, which is wrong for another
// model. An entry the model has for that vendor is kept as it is, its speed and price included: a person set them for
// this model.
func TestCatchUpDropsFastFromTemplate(t *testing.T) {
	fast := core.Price{Input: 6, Output: 24, Source: "manual"}
	template := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-2", Speed: core.SpeedFast, Price: &fast}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "swift-2"}}},
	}
	s, cs := catchupSetup(t, template)
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	want := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}},
	}
	if got := cs.snap.Models["swift-3"].Route; !reflect.DeepEqual(got, want) {
		t.Fatalf("route\n got %+v\nwant %+v", got, want)
	}

	s, cs = catchupSetup(t, template)
	own := core.Price{Input: 5, Output: 25, Source: "manual"}
	m := cs.snap.Models["swift-3"]
	m.Route = append(m.Route, core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3", Speed: core.SpeedFast, Price: &own}}})
	cs.snap.Models["swift-3"] = m
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"), listing("fake-c", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	want = []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "swift-3", Speed: core.SpeedFast, Price: &own}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-3"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "swift-3"}}},
	}
	if got := cs.snap.Models["swift-3"].Route; !reflect.DeepEqual(got, want) {
		t.Fatalf("kept fast entry: route\n got %+v\nwant %+v", got, want)
	}
}

func TestCatchUpKeepsTierPosition(t *testing.T) {
	template := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}, {Vendor: "fake-b", VendorModel: "swift-2"}}}}
	s, cs := catchupSetup(t, template)
	// fake-a's entry was repriced since the build: it is kept as it is. demo-b's price differs from the model's.
	m := cs.snap.Models["swift-3"]
	own := core.Price{Input: 2.5, Output: 10, Source: "catalog"}
	m.Route[0].Vendors[0].Price = &own
	cs.snap.Models["swift-3"] = m
	cs.offers[1].Price = core.Price{Input: 4, Output: 16}
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)

	want := []core.Tier{{Vendors: []core.RouteVendor{
		{Vendor: "fake-a", VendorModel: "swift-3", Price: &own},
		{Vendor: "fake-b", VendorModel: "swift-3", Price: &core.Price{Input: 4, Output: 16, Source: "catalog"}},
	}}}
	if got := cs.snap.Models["swift-3"].Route; !reflect.DeepEqual(got, want) {
		t.Fatalf("route\n got %+v\nwant %+v", got, want)
	}
	if r := cs.changes["swift-3"][0].Reason; r != "catch up: fake-b serves acme/swift-3 now; back in tier 1 as in swift-2's route" {
		t.Errorf("reason %q", r)
	}

	// Two vendors at once, in three tiers.
	template = append(catchupTwoTiers(), core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "swift-2"}}})
	s, cs = catchupSetup(t, template)
	cs.listings = append(cs.listings, listing("fake-c", "swift-3", "acme/swift-3"), listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	var vendors []string
	for _, tier := range cs.snap.Models["swift-3"].Route {
		for _, rv := range tier.Vendors {
			vendors = append(vendors, rv.Vendor)
		}
	}
	if !slices.Equal(vendors, []string{"fake-a", "fake-b", "fake-c"}) || len(cs.snap.Models["swift-3"].Route) != 3 {
		t.Errorf("route %+v", cs.snap.Models["swift-3"].Route)
	}
	if r := cs.changes["swift-3"][0].Reason; r != "catch up: fake-b and fake-c serve acme/swift-3 now; back where swift-2's route had them" {
		t.Errorf("reason %q", r)
	}
}

func TestCatchUpLeavesPersonEdits(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	cs.changes["swift-3"] = append([]core.Change{{Kind: core.KindModel, Name: "swift-3", Version: 2, Reason: "my route",
		Actor: "ana@example.com", ActorKind: "user"}}, cs.changes["swift-3"]...)
	cs.versions["swift-3"] = 2
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if len(cs.puts) != 0 {
		t.Errorf("the pass wrote over a person's edit: %+v", cs.puts)
	}
}

func TestCatchUpAfterRevert(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	cs.moves[0].Status = "reverted"
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if len(cs.puts) != 0 {
		t.Errorf("the pass wrote after a revert: %+v", cs.puts)
	}
}

// The catch-up never removes a vendor: when the new route would lose an entry of the model's, it writes nothing.
func TestCatchUpNeverRemoves(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	m := cs.snap.Models["swift-3"]
	m.Route = append(m.Route, core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "swift-3"}}})
	cs.snap.Models["swift-3"] = m
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"), listing("fake-c", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if len(cs.puts) != 0 {
		t.Errorf("the pass dropped fake-c: %+v", cs.puts)
	}
}

// A version conflict skips the family until the next run, with no notice.
func TestCatchUpVersionConflict(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	cs.conflict = true
	catchupRun(t, s)
	if len(cs.puts) != 0 || len(cs.notices) != 0 || len(cs.snap.Models["swift-3"].Route) != 1 {
		t.Fatalf("a conflict wrote: puts %+v, notices %+v", cs.puts, cs.notices)
	}
	catchupRun(t, s)
	if len(cs.puts) != 1 || len(cs.snap.Models["swift-3"].Route) != 2 {
		t.Errorf("the next run did not catch up: puts %+v", cs.puts)
	}
}

// Once the old model is deleted, a vendor whose price is carried (its prices are manual) takes the model's price,
// never a zero one.
func TestCatchUpOldModelGone(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	delete(cs.snap.Models, "swift-2")
	cs.snap.Vendors["fake-b"] = core.VendorSpec{Adapter: "anthropic", Catalog: &core.VendorCatalog{Provider: "demo-b", Prices: "manual"}}
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	got := cs.snap.Models["swift-3"]
	if len(cs.puts) != 1 || len(got.Route) != 2 {
		t.Fatalf("puts %d, route %+v; want fake-b back in tier 2", len(cs.puts), got.Route)
	}
	if p := vendorPrice(got, "fake-b"); p.Input != 3 || p.Output != 12 {
		t.Errorf("fake-b bills at %+v, want swift-3's input 3 and output 12", p)
	}
}

// A vendor whose offer says it lacks a capability the model has stays out: the calls that use it would fail there.
func TestCatchUpSkipsVendorLackingCapability(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	m := cs.snap.Models["swift-3"]
	m.Capabilities.Tools = true
	cs.snap.Models["swift-3"] = m
	cs.offers[1].Capabilities = core.Capabilities{JSONSchema: true, Streaming: true} // demo-b: fake-b has no tools
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if len(cs.puts) != 0 {
		t.Fatalf("fake-b, which lacks tools, was put back: %+v", cs.puts)
	}

	cs.offers[1].Capabilities.Tools = true
	catchupRun(t, s)
	if len(cs.puts) != 1 || len(cs.snap.Models["swift-3"].Route) != 2 {
		t.Errorf("fake-b has tools now and was not put back: puts %d, route %+v", len(cs.puts), cs.snap.Models["swift-3"].Route)
	}
}

// The reason names the tier of the new route the vendor is back in, when a template tier before it is dropped.
func TestCatchUpNamesNewTier(t *testing.T) {
	template := append([]core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-c", VendorModel: "swift-2"}}}}, catchupTwoTiers()...)
	s, cs := catchupSetup(t, template)
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if got := cs.snap.Models["swift-3"].Route; len(got) != 2 || got[1].Vendors[0].Vendor != "fake-b" {
		t.Fatalf("route %+v, want fake-a then fake-b", got)
	}
	if r := cs.changes["swift-3"][0].Reason; r != "catch up: fake-b serves acme/swift-3 now; back in tier 2 as in swift-2's route" {
		t.Errorf("reason %q", r)
	}
}

// An error on one family is logged and the next goes on. A store method not built yet ends the loop, and a write
// made before it still refreshes the snapshot.
func TestCatchUpFamilyErrors(t *testing.T) {
	s, cs := catchupSetup(t, catchupTwoTiers())
	cs.snap.Families["alpha"] = core.FamilySpec{CatalogFamily: "acme/alpha", Current: "swift-2", Follow: "latest"}
	cs.snap.Families["zeta"] = core.FamilySpec{CatalogFamily: "acme/zeta", Current: "swift-2", Follow: "latest"}
	cs.movesErr = map[string]error{"alpha": errors.New("the database is gone"), "zeta": fmt.Errorf("moves: %w", store.ErrNotBuilt)}
	cs.listings = append(cs.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	catchupRun(t, s)
	if len(cs.puts) != 1 || cs.puts[0].Name != "swift-3" {
		t.Fatalf("puts %+v, want swift-3 caught up after alpha's error", cs.puts)
	}
	if snap, err := s.registry.Snapshot("demo"); err != nil || len(snap.Models["swift-3"].Route) != 2 {
		t.Errorf("the snapshot was not refreshed after the write: %v", err)
	}
}
