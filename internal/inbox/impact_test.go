// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// impactNow is the impact tests' clock: noon UTC on 1 December 2026.
var impactNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type impactClock struct{}

func (impactClock) Now() time.Time { return impactNow }

// newImpactDeps is project demo with vendors fake-a and fake-b; models small-1 (both vendors, input $2 and output
// $8 per million tokens) and large-1 (fake-a); operations support.reply and support.classify on small-1 and
// agents.plan on large-1; override pin-t1 pinning tenant t-1 to small-1; and one call a day for 7 days at each of
// fake-a and fake-b on small-1, each of 1,000,000 input tokens recorded at $2.
func newImpactDeps(t *testing.T, withCatalog bool) Deps {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	reg := registry.New(st, time.Minute, log)
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"price":{"input":2,"output":8},"route":[{"vendors":[
			{"vendor":"fake-a","vendor_model":"small-1"},{"vendor":"fake-b","vendor_model":"small-1"}]}]}`},
		{core.KindModel, "large-1", `{"types":["chat"],"price":{"input":3,"output":15},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindGroup, "agents", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
		{core.KindOperation, "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
		{core.KindOperation, "agents.plan", `{"group":"agents","type":"chat","settings":{"model":"large-1"}}`},
		{core.KindOverride, "pin-t1", `{"tenant":"t-1","settings":{"model":"small-1"}}`},
	} {
		if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	if err := reg.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	var rows []core.CallRow
	for day := range 7 {
		for _, vendor := range []string{"fake-a", "fake-b"} {
			id := core.NewID()
			rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo",
				StartedAt: impactNow.Add(-time.Duration(day)*24*time.Hour - time.Hour), Operation: "support.reply", Group: "support",
				Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: "ok",
				Usage: core.Usage{InputTokens: 1_000_000}, CostSource: core.CostPriceTable, CostUSD: 2, Trusted: true,
				Source: core.SourceGateway, Payer: core.PayerOperator})
		}
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	d := Deps{Store: st, Registry: reg, Clock: impactClock{}, Log: log}
	if withCatalog {
		d.Catalog = modelcat.New(modelcat.Options{Store: st, Registry: reg, Client: outbound.NewClient(false), Clock: impactClock{}, Log: log})
	}
	return d
}

func impactNear(p *float64, want float64) bool { return p != nil && math.Abs(*p-want) < 1e-9 }

func TestImpactEnricher(t *testing.T) {
	d := newImpactDeps(t, true)
	items := []core.InboxItem{
		// A price cut at fake-a: input $1, output $4.
		{ID: "price_change:t-1", Kind: core.InboxPriceChange, Model: "small-1", Vendor: "fake-a",
			PriceBefore: &core.Price{Input: 2, Output: 8}, PriceAfter: &core.Price{Input: 1, Output: 4}, Touches: []core.InboxRef{}},
		// A collector that named its own touches keeps them; large-1 had no calls.
		{ID: "retiring:large-1:2027-01-10", Kind: core.InboxRetiring, Model: "large-1", Touches: []core.InboxRef{{Kind: "operation", Name: "agents.plan"}}},
		// No model: left alone.
		{ID: "budget:team-a:h:1", Kind: core.InboxBudget, Touches: []core.InboxRef{{Kind: "budget", Name: "team-a"}}},
	}
	impactEnricher(d)(context.Background(), "demo", items)

	price := items[0].Impact
	if price == nil || price.Operations != 2 || price.Calls7d != 14 || !impactNear(price.CostUSD7d, 28) {
		t.Fatalf("price impact %+v, want 2 operations, 14 calls, $28", price)
	}
	// fake-a's 7 calls at the new price cost $1 each; fake-b's 7 keep their $2.
	if !impactNear(price.NewCostUSD7d, 21) {
		t.Fatalf("new cost %v, want 21", price.NewCostUSD7d)
	}
	wantTouches := []core.InboxRef{{Kind: "operation", Name: "support.classify"}, {Kind: "operation", Name: "support.reply"}, {Kind: "override", Name: "pin-t1"}}
	if !slices.Equal(items[0].Touches, wantTouches) {
		t.Fatalf("touches %+v, want %+v", items[0].Touches, wantTouches)
	}

	ret := items[1].Impact
	if ret == nil || ret.Operations != 1 || ret.Calls7d != 0 || !impactNear(ret.CostUSD7d, 0) || ret.NewCostUSD7d != nil {
		t.Fatalf("retiring impact %+v, want 1 operation, no calls, $0, no new cost", ret)
	}
	if !slices.Equal(items[1].Touches, []core.InboxRef{{Kind: "operation", Name: "agents.plan"}}) {
		t.Fatalf("retiring touches changed: %+v", items[1].Touches)
	}
	if items[2].Impact != nil || len(items[2].Touches) != 1 {
		t.Fatalf("budget item changed: %+v", items[2])
	}

	// A new price that prices nothing the calls used: the new cost is unknown, not $0.
	unknown := []core.InboxItem{{ID: "price_change:t-2", Kind: core.InboxPriceChange, Model: "small-1", Vendor: "fake-a",
		PriceAfter: &core.Price{PerUnit: 0.01}, Touches: []core.InboxRef{}}}
	impactEnricher(d)(context.Background(), "demo", unknown)
	if unknown[0].Impact == nil || unknown[0].Impact.NewCostUSD7d != nil {
		t.Fatalf("unpriced new cost %+v, want absent", unknown[0].Impact)
	}
}

func TestImpactWithoutCatalog(t *testing.T) {
	d := newImpactDeps(t, false)
	items := []core.InboxItem{{ID: "price_drift:fake-a/small-1:1", Kind: core.InboxPriceDrift, Model: "small-1", Vendor: "fake-a", Touches: []core.InboxRef{}}}
	impactEnricher(d)(context.Background(), "demo", items)
	if it := items[0]; it.Impact == nil || it.Impact.Operations != 2 || it.Impact.NewCostUSD7d != nil ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "operation", Name: "support.classify"}, {Kind: "operation", Name: "support.reply"},
			{Kind: "override", Name: "pin-t1"}}) {
		t.Fatalf("item %+v, impact %+v", it, it.Impact)
	}
}

func TestImpactTouchesWhereUsed(t *testing.T) {
	d := newImpactDeps(t, true)
	ctx := context.Background()
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindRubric, "tone", `{"criteria":[{"name":"tone","question":"Is the reply polite?",
			"choices":[{"key":"yes","score":1},{"key":"no","score":0}],"weight":1}]}`},
		{core.KindJudge, "tone-check", `{"rubric":"tone","kind":"classify","model":"small-1"}`},
		{core.KindBudget, "small-cap", `{"match":{"model":["small-1"]},"limit":10}`},
	} {
		if _, _, err := d.Store.Put(ctx, core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	items := []core.InboxItem{
		{ID: "price_change:t-1", Kind: core.InboxPriceChange, Model: "small-1", Vendor: "fake-a",
			PriceAfter: &core.Price{Input: 1, Output: 4}, Touches: []core.InboxRef{}},
		// A vendor item keeps its own touch and gains the models that route to the vendor.
		{ID: "vendor_key:fake-b:1", Kind: core.InboxVendorKey, Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"}, Vendor: "fake-b",
			Touches: []core.InboxRef{{Kind: "vendor", Name: "fake-b"}}},
	}
	impactEnricher(d)(ctx, "demo", items)

	want := []core.InboxRef{
		{Kind: "budget", Name: "small-cap"},
		{Kind: "judge", Name: "tone-check"},
		{Kind: "operation", Name: "support.classify"},
		{Kind: "operation", Name: "support.reply"},
		{Kind: "override", Name: "pin-t1"},
	}
	if !slices.Equal(items[0].Touches, want) {
		t.Fatalf("price touches %+v, want %+v", items[0].Touches, want)
	}
	// The operation count is still the operations that run small-1, not every reference.
	if imp := items[0].Impact; imp == nil || imp.Operations != 2 {
		t.Fatalf("impact %+v, want 2 operations", imp)
	}
	if !slices.Equal(items[1].Touches, []core.InboxRef{{Kind: "model", Name: "small-1"}, {Kind: "vendor", Name: "fake-b"}}) || items[1].Impact != nil {
		t.Fatalf("vendor item %+v", items[1])
	}
}

// TestImpactTouchesOncePerObject pins that a rate limit naming the model is a touch, and that an object shows once
// however many of its fields name the model and whether or not the collector already named it.
func TestImpactTouchesOncePerObject(t *testing.T) {
	d := newImpactDeps(t, true)
	ctx := context.Background()
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindRateLimit, "small-rpm", `{"match":{"model":["small-1"]},"rpm":60}`},
		{core.KindGroup, "support", `{"settings":{"model":"small-1"}}`},
		// support.reply names small-1 twice: its model and its budget model.
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},"budget_model":"small-1"}`},
	} {
		if _, _, err := d.Store.Put(ctx, core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	items := []core.InboxItem{{ID: "retiring:small-1:2027-01-10", Kind: core.InboxRetiring, Model: "small-1",
		Touches: []core.InboxRef{{Kind: "vendor", Name: "fake-a"}, {Kind: "operation", Name: "support.reply"}}}}
	impactEnricher(d)(ctx, "demo", items)

	want := []core.InboxRef{
		{Kind: "group", Name: "support"},
		{Kind: "operation", Name: "support.classify"},
		{Kind: "operation", Name: "support.reply"},
		{Kind: "override", Name: "pin-t1"},
		{Kind: "rate_limit", Name: "small-rpm"},
		{Kind: "vendor", Name: "fake-a"},
	}
	if !slices.Equal(items[0].Touches, want) {
		t.Fatalf("touches %+v, want %+v", items[0].Touches, want)
	}
	if imp := items[0].Impact; imp == nil || imp.Operations != 2 {
		t.Fatalf("impact %+v, want 2 operations", imp)
	}
}

// impactCountingStore counts the object lists, which only where-used reads.
type impactCountingStore struct {
	core.Store
	lists *int
}

func (s impactCountingStore) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	*s.lists++
	return s.Store.ListObjects(ctx, project, kind)
}

// TestImpactTouchesReadOnce pins that where-used is read once per page and only for a page that has an item about a
// model or a vendor; that an item about neither keeps its touches as they are, order included; and that the
// collector's slice, which the service's cache shares, is not reordered in place.
func TestImpactTouchesReadOnce(t *testing.T) {
	d := newImpactDeps(t, true)
	ctx := context.Background()
	lists := 0
	d.Store = impactCountingStore{Store: d.Store, lists: &lists}

	alertTouches := []core.InboxRef{{Kind: "operation", Name: "support.reply"}, {Kind: "alert", Name: "slow"}}
	items := []core.InboxItem{
		{ID: "alert:slow:1", Kind: core.InboxAlert, Subject: core.InboxRef{Kind: "alert", Name: "slow"}, Touches: alertTouches},
		{ID: "budget:team-a:h:1", Kind: core.InboxBudget, Subject: core.InboxRef{Kind: "budget", Name: "team-a"},
			Touches: []core.InboxRef{{Kind: "budget", Name: "team-a"}}},
	}
	impactEnricher(d)(ctx, "demo", items)
	if lists != 0 {
		t.Fatalf("a page with no model or vendor item listed objects %d times, want 0", lists)
	}
	if !slices.Equal(items[0].Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}, {Kind: "alert", Name: "slow"}}) ||
		!slices.Equal(items[1].Touches, []core.InboxRef{{Kind: "budget", Name: "team-a"}}) || items[0].Impact != nil || items[1].Impact != nil {
		t.Fatalf("items about neither a model nor a vendor changed: %+v", items)
	}

	// Room to grow, so an append or a sort in place would show in it.
	cached := append(make([]core.InboxRef, 0, 16), core.InboxRef{Kind: "vendor", Name: "fake-a"}, core.InboxRef{Kind: "operation", Name: "support.reply"})
	items = []core.InboxItem{
		{ID: "price_drift:fake-a/small-1:1", Kind: core.InboxPriceDrift, Model: "small-1", Vendor: "fake-a", Touches: cached},
		{ID: "price_drift:fake-b/small-1:1", Kind: core.InboxPriceDrift, Model: "small-1", Vendor: "fake-b", Touches: []core.InboxRef{}},
		{ID: "retiring:large-1:2027-01-10", Kind: core.InboxRetiring, Model: "large-1", Touches: []core.InboxRef{}},
		{ID: "vendor_key:fake-b:1", Kind: core.InboxVendorKey, Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"}, Vendor: "fake-b",
			Touches: []core.InboxRef{{Kind: "vendor", Name: "fake-b"}}},
	}
	impactEnricher(d)(ctx, "demo", items)
	if lists != len(core.AllKinds) {
		t.Fatalf("a page of four items listed objects %d times, want %d (one read of every kind)", lists, len(core.AllKinds))
	}
	if !slices.Equal(cached, []core.InboxRef{{Kind: "vendor", Name: "fake-a"}, {Kind: "operation", Name: "support.reply"}}) {
		t.Fatalf("the collector's touches were changed in place: %+v", cached)
	}
	if !slices.Equal(items[2].Touches, []core.InboxRef{{Kind: "operation", Name: "agents.plan"}}) {
		t.Fatalf("large-1 touches %+v", items[2].Touches)
	}
}

// A new_model item is about a model the project does not use yet: adding it changes no object that exists, so it
// touches nothing, and a page of only new models reads no where-used.
func TestImpactNewModelTouchesNothing(t *testing.T) {
	d := newImpactDeps(t, true)
	lists := 0
	d.Store = impactCountingStore{Store: d.Store, lists: &lists}
	items := []core.InboxItem{{ID: "new_model:fake-b/embed-2", Kind: core.InboxNewModel, Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"},
		Vendor: "fake-b", VendorModel: "embed-2", Touches: []core.InboxRef{}}}
	impactEnricher(d)(context.Background(), "demo", items)
	if len(items[0].Touches) != 0 || items[0].Impact != nil {
		t.Fatalf("new model item %+v", items[0])
	}
	if lists != 0 {
		t.Fatalf("a page of one new model listed objects %d times, want 0", lists)
	}
}

// Only new_model leaves where-used out: on one page with a new model at fake-b, the other items about fake-b still
// gain the models that route to it, from one read of the objects.
func TestImpactNewModelBesideVendorItems(t *testing.T) {
	d := newImpactDeps(t, true)
	lists := 0
	d.Store = impactCountingStore{Store: d.Store, lists: &lists}
	fakeB := core.InboxRef{Kind: "vendor", Name: "fake-b"}
	items := []core.InboxItem{
		{ID: "new_model:fake-b/embed-2", Kind: core.InboxNewModel, Subject: fakeB, Vendor: "fake-b", VendorModel: "embed-2", Touches: []core.InboxRef{}},
		{ID: "vendor_key:fake-b:1", Kind: core.InboxVendorKey, Subject: fakeB, Vendor: "fake-b", Touches: []core.InboxRef{fakeB}},
		{ID: "source_failing:vendors/fake-b:0", Kind: core.InboxSourceFailing, Subject: fakeB, Touches: []core.InboxRef{}},
	}
	impactEnricher(d)(context.Background(), "demo", items)
	if len(items[0].Touches) != 0 {
		t.Fatalf("new model touches %+v, want none", items[0].Touches)
	}
	if want := []core.InboxRef{{Kind: "model", Name: "small-1"}, fakeB}; !slices.Equal(items[1].Touches, want) {
		t.Fatalf("vendor key touches %+v, want %+v", items[1].Touches, want)
	}
	if want := []core.InboxRef{{Kind: "model", Name: "small-1"}}; !slices.Equal(items[2].Touches, want) {
		t.Fatalf("source failing touches %+v, want %+v", items[2].Touches, want)
	}
	if lists != len(core.AllKinds) {
		t.Fatalf("listed objects %d times, want %d (one read of every kind)", lists, len(core.AllKinds))
	}
}

// impactFailingStore fails every usage read and, with objects set, every object list.
type impactFailingStore struct {
	core.Store
	objects bool
}

func (impactFailingStore) UsageSums(context.Context, core.UsageQuery) ([]core.UsageSum, error) {
	return nil, errors.New("the ledger is away")
}

func (s impactFailingStore) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	if s.objects {
		return nil, errors.New("the registry is away")
	}
	return s.Store.ListObjects(ctx, project, kind)
}

// impactNoSnapshotStore fails every snapshot load.
type impactNoSnapshotStore struct{ core.Store }

func (impactNoSnapshotStore) LoadSnapshot(context.Context, string) (*core.Snapshot, error) {
	return nil, errors.New("the registry is away")
}

func TestImpactReadFails(t *testing.T) {
	d := newImpactDeps(t, true)
	st := d.Store
	// The usage read fails: no impact, and the touches still name what uses the model.
	d.Store = impactFailingStore{Store: st}
	items := []core.InboxItem{{ID: "price_drift:fake-a/small-1:1", Kind: core.InboxPriceDrift, Model: "small-1", Vendor: "fake-a", Touches: []core.InboxRef{}}}
	impactEnricher(d)(context.Background(), "demo", items)
	want := []core.InboxRef{{Kind: "operation", Name: "support.classify"}, {Kind: "operation", Name: "support.reply"}, {Kind: "override", Name: "pin-t1"}}
	if it := items[0]; it.Impact != nil || !slices.Equal(it.Touches, want) {
		t.Fatalf("a failed usage read left impact %+v, touches %+v, want touches %+v", it.Impact, it.Touches, want)
	}

	// Where-used fails too: the touches are the item's own and the operations that run the model.
	d.Store = impactFailingStore{Store: st, objects: true}
	items = []core.InboxItem{
		{ID: "price_drift:fake-a/small-1:1", Kind: core.InboxPriceDrift, Model: "small-1", Vendor: "fake-a",
			Touches: []core.InboxRef{{Kind: "vendor", Name: "fake-a"}}},
		{ID: "vendor_key:fake-b:1", Kind: core.InboxVendorKey, Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"}, Vendor: "fake-b",
			Touches: []core.InboxRef{{Kind: "vendor", Name: "fake-b"}}},
	}
	impactEnricher(d)(context.Background(), "demo", items)
	want = []core.InboxRef{{Kind: "operation", Name: "support.classify"}, {Kind: "operation", Name: "support.reply"}, {Kind: "vendor", Name: "fake-a"}}
	if !slices.Equal(items[0].Touches, want) {
		t.Fatalf("model item touches %+v, want %+v", items[0].Touches, want)
	}
	if !slices.Equal(items[1].Touches, []core.InboxRef{{Kind: "vendor", Name: "fake-b"}}) {
		t.Fatalf("vendor item touches %+v, want its own", items[1].Touches)
	}

	// The registry snapshot fails: no item gets an impact, and every item still gets where-used's touches.
	d.Store = st
	d.Registry = registry.New(impactNoSnapshotStore{st}, time.Minute, slog.New(slog.DiscardHandler))
	if _, err := d.Registry.Snapshot("demo"); err == nil {
		t.Fatal("the snapshot of a registry that cannot load did not fail")
	}
	items = []core.InboxItem{
		{ID: "price_drift:fake-a/small-1:1", Kind: core.InboxPriceDrift, Model: "small-1", Vendor: "fake-a", Touches: []core.InboxRef{}},
		{ID: "vendor_key:fake-b:1", Kind: core.InboxVendorKey, Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"}, Vendor: "fake-b",
			Touches: []core.InboxRef{{Kind: "vendor", Name: "fake-b"}}},
	}
	impactEnricher(d)(context.Background(), "demo", items)
	want = []core.InboxRef{{Kind: "operation", Name: "support.classify"}, {Kind: "operation", Name: "support.reply"}, {Kind: "override", Name: "pin-t1"}}
	if it := items[0]; it.Impact != nil || !slices.Equal(it.Touches, want) {
		t.Fatalf("no snapshot: impact %+v, touches %+v, want touches %+v", it.Impact, it.Touches, want)
	}
	if !slices.Equal(items[1].Touches, []core.InboxRef{{Kind: "model", Name: "small-1"}, {Kind: "vendor", Name: "fake-b"}}) {
		t.Fatalf("no snapshot: vendor item touches %+v", items[1].Touches)
	}
}

// TestImpactResolvesLikeACall pins that an operation counts for the model its calls run: through a family the
// operation names, and by its stable variant, not by the model its own settings name.
func TestImpactResolvesLikeACall(t *testing.T) {
	d := newImpactDeps(t, true)
	ctx := context.Background()
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindFamily, "small", `{"catalog_family":"acme/small","current":"small-1"}`},
		{core.KindOperation, "agents.plan", `{"group":"agents","type":"chat","settings":{"model":"small"}}`},
		{core.KindOperation, "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1"},
			"variants":[{"name":"a","weight":10},{"name":"b","weight":90,"settings":{"model":"large-1"}}]}`},
	} {
		if _, _, err := d.Store.Put(ctx, core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	if err := d.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	items := []core.InboxItem{
		{ID: "price_change:t-1", Kind: core.InboxPriceChange, Model: "small-1", Vendor: "fake-a",
			PriceAfter: &core.Price{Input: 1, Output: 4}, Touches: []core.InboxRef{}},
		{ID: "retiring:large-1:2027-01-10", Kind: core.InboxRetiring, Model: "large-1", Touches: []core.InboxRef{}},
	}
	impactEnricher(d)(ctx, "demo", items)

	small, large := items[0], items[1]
	if small.Impact == nil || small.Impact.Operations != 2 {
		t.Fatalf("small-1 impact %+v, want 2 operations (agents.plan through family small, support.reply)", small.Impact)
	}
	wantSmall := []core.InboxRef{{Kind: "family", Name: "small"}, {Kind: "operation", Name: "agents.plan"},
		{Kind: "operation", Name: "support.classify"}, {Kind: "operation", Name: "support.reply"}, {Kind: "override", Name: "pin-t1"}}
	if !slices.Equal(small.Touches, wantSmall) {
		t.Fatalf("small-1 touches %+v, want %+v", small.Touches, wantSmall)
	}
	if large.Impact == nil || large.Impact.Operations != 1 {
		t.Fatalf("large-1 impact %+v, want 1 operation (support.classify's stable variant)", large.Impact)
	}
	// Variant b names large-1: where-used names the operation that holds it.
	wantLarge := []core.InboxRef{{Kind: "operation", Name: "support.classify"}}
	if !slices.Equal(large.Touches, wantLarge) {
		t.Fatalf("large-1 touches %+v, want %+v", large.Touches, wantLarge)
	}
}

// TestImpactLeavesTheCacheAlone pins that the impact is filled on the page's copies: the service's cached derived
// items keep no impact and their empty touches, so a later page computes both again.
func TestImpactLeavesTheCacheAlone(t *testing.T) {
	d := newImpactDeps(t, true)
	ctx := context.Background()
	s := New(d)
	s.Register(core.InboxPriceChange, func(_ context.Context, _ string, now time.Time) ([]core.InboxItem, error) {
		return []core.InboxItem{{ID: "price_change:t-1", Kind: core.InboxPriceChange, Title: "fake-a cut small-1.",
			Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Touches: []core.InboxRef{}, Actions: []string{core.InboxActOpen},
			Model: "small-1", Vendor: "fake-a", PriceAfter: &core.Price{Input: 1, Output: 4}, CreatedAt: now}}, nil
	})
	for range 2 {
		page, err := s.List(ctx, "demo", ListQuery{Kinds: []string{core.InboxPriceChange}})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].Impact == nil || page.Items[0].Impact.Operations != 2 ||
			!impactNear(page.Items[0].Impact.NewCostUSD7d, 21) || len(page.Items[0].Touches) != 3 {
			t.Fatalf("page %+v", page.Items)
		}
	}
	cached, _ := s.derived(ctx, "demo")
	for _, it := range cached {
		if it.Impact != nil || len(it.Touches) != 0 {
			t.Fatalf("the cached item %s changed: impact %+v, touches %+v", it.ID, it.Impact, it.Touches)
		}
	}
}

// TestImpactNewCostByLane: a new price bills the calls of the entries it changes. Batch calls at an entry with its
// own batch price keep their recorded cost; batch calls at an entry that bills at the model's price take the new one.
func TestImpactNewCostByLane(t *testing.T) {
	spec := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Price: core.Price{Input: 2, Output: 8},
		Route: []core.Tier{{Vendors: []core.RouteVendor{
			{Vendor: "fake-a", VendorModel: "small-1"},
			{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch, Price: &core.Price{Input: 1, Output: 4}},
			{Vendor: "fake-b", VendorModel: "small-1"},
		}}}}
	after := core.Price{Input: 1.5, Output: 6}
	sums := []core.UsageSum{
		{Operation: "support.reply", Vendor: "fake-a", Lane: core.LaneSync, Calls: 1, InputTokens: 1_000_000, CostUSD: 2},
		{Operation: "support.reply", Vendor: "fake-a", Lane: core.LaneBatch, Calls: 1, InputTokens: 1_000_000, CostUSD: 1},
		{Operation: "support.reply", Vendor: "fake-b", Lane: core.LaneSync, Calls: 1, InputTokens: 1_000_000, CostUSD: 2},
	}
	// fake-a sync at $1.5, fake-a batch keeps its $1, fake-b keeps its $2.
	if got := impactNewCost(spec, "fake-a", after, sums); !impactNear(got, 4.5) {
		t.Errorf("own batch price: %v, want 4.5", got)
	}
	// The batch entry bills at the model's price: its calls take the new price too. The pricer applies no batch
	// discount of its own (an entry's price is what it bills), so that is $1.5 + $1.5 + fake-b's $2.
	spec.Route[0].Vendors[1].Price = nil
	if got := impactNewCost(spec, "fake-a", after, sums); !impactNear(got, 5) {
		t.Errorf("batch at the model's price: %v, want 5", got)
	}
	// A row with no lane (an older read) is a sync row.
	sums[0].Lane = ""
	if got := impactNewCost(spec, "fake-a", after, sums); !impactNear(got, 5) {
		t.Errorf("no lane: %v, want 5", got)
	}
}

// TestImpactKeepsOwnBatchCalls: the enricher reads the calls by lane, so batch calls at an entry with a batch price of
// its own keep their recorded cost in the new cost, as Apply price leaves that entry. The read without lanes would
// reprice them at the new standard price.
func TestImpactKeepsOwnBatchCalls(t *testing.T) {
	d := newImpactDeps(t, true)
	ctx := context.Background()
	obj, err := d.Store.GetObject(ctx, "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	v := obj.Version
	if _, _, err := d.Store.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: "small-1", ExpectedVersion: &v,
		Spec: json.RawMessage(`{"types":["chat"],"price":{"input":2,"output":8},"route":[{"vendors":[
			{"vendor":"fake-a","vendor_model":"small-1"},
			{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":1,"output":4}},
			{"vendor":"fake-b","vendor_model":"small-1"}]}]}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	// Three batch calls at fake-a, each of 1,000,000 input tokens recorded at the batch price's $1.
	var rows []core.CallRow
	for day := range 3 {
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo",
			StartedAt: impactNow.Add(-time.Duration(day)*24*time.Hour - 2*time.Hour), Operation: "support.reply", Group: "support",
			Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch,
			Status: "ok", Usage: core.Usage{InputTokens: 1_000_000}, CostSource: core.CostPriceTable, CostUSD: 1, Trusted: true,
			Source: core.SourceGateway, Payer: core.PayerOperator})
	}
	if _, err := d.Store.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	items := []core.InboxItem{{ID: "price_change:t-3", Kind: core.InboxPriceChange, Model: "small-1", Vendor: "fake-a",
		PriceBefore: &core.Price{Input: 2, Output: 8}, PriceAfter: &core.Price{Input: 1.5, Output: 6}, Touches: []core.InboxRef{}}}
	impactEnricher(d)(ctx, "demo", items)
	imp := items[0].Impact
	if imp == nil || imp.Calls7d != 17 || !impactNear(imp.CostUSD7d, 31) {
		t.Fatalf("impact %+v, want 17 calls and $31", imp)
	}
	// fake-a's 7 standard calls at $1.5 each, its 3 batch calls keep their $1, fake-b's 7 keep their $2.
	if got := imp.NewCostUSD7d; !impactNear(got, 10.5+3+14) {
		if got == nil {
			t.Fatal("new cost absent, want 27.5")
		}
		t.Fatalf("new cost %v, want 27.5", *got)
	}
}
