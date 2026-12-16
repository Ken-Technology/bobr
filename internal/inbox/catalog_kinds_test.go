// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// catNow is the catalog kinds' test clock: noon UTC on 1 December 2026.
var catNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type catClock struct{ t time.Time }

func (c catClock) Now() time.Time { return c.t }

// catEnv is project demo on a fresh database, with a registry and a model catalog on catNow.
type catEnv struct {
	st  *store.PG
	reg *registry.Memory
	d   Deps
}

func newCatEnv(t *testing.T) *catEnv {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	reg := registry.New(st, time.Minute, log)
	clock := catClock{catNow}
	cat := modelcat.New(modelcat.Options{Store: st, Registry: reg, Client: outbound.NewClient(false), Clock: clock, Log: log})
	return &catEnv{st: st, reg: reg, d: Deps{Store: st, Registry: reg, Catalog: cat, Clock: clock, Log: log}}
}

// put writes one object of demo, refreshes the registry and answers the object's version.
func (e *catEnv) put(t *testing.T, kind core.Kind, name, spec string) int64 {
	t.Helper()
	ctx := context.Background()
	obj, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
	if err := e.reg.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	return obj.Version
}

// collect runs one kind's collector for demo at catNow.
func (e *catEnv) collect(t *testing.T, build func(Deps) Collector) []core.InboxItem {
	t.Helper()
	items, err := build(e.d)(context.Background(), "demo", catNow)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func catIDs(items []core.InboxItem) []string {
	ids := []string{}
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	return ids
}

const catVendor = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`

// catUnlistable is an adapter no lister serves, as a speech or a mapped adapter is.
const catUnlistable = "unlistable"

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: catUnlistable, Types: []core.OperationType{core.TypeChat}})
}

func TestRetiringKind(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	identity := func(id, family, released string) core.CatalogModel {
		lab, name, _ := strings.Cut(id, "/")
		return core.CatalogModel{ID: id, Lab: lab, Name: name, Family: family, ReleaseDate: released, Status: "ga",
			InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Source: "file"}
	}
	offer := func(model, identity, retires, successor string) core.Offer {
		return core.Offer{Provider: "fake-a", ProviderModel: model, ModelID: identity, LinkedBy: "file", Status: "ga",
			Price: core.Price{Input: 2, Output: 8, SourceURL: "https://example.com/prices"}, RetiresAt: retires, Successor: successor}
	}
	run, err := e.st.StartRun(ctx, "inbox-test", "", catNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ApplyBatch(ctx, run, core.SourceBatch{
		Models: []core.CatalogModel{identity("acme/small-1", "acme/small", "2026-03-01"),
			identity("acme/small-1-1214", "acme/small", "2026-11-14"), identity("acme/large-1", "acme/large", "2026-02-01")},
		Offers: []core.Offer{offer("small-1", "acme/small-1", "2027-01-01", "acme/small-1-1214"),
			offer("small-1-1214", "acme/small-1-1214", "", ""), offer("large-1", "acme/large-1", "2027-01-10", "")},
	}, nil); err != nil {
		t.Fatal(err)
	}
	model := func(identity, vendorModel string) string {
		return `{"types":["chat"],"catalog":"` + identity + `","price":{"input":2,"output":8},` +
			`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"` + vendorModel + `"}]}]}`
	}
	e.put(t, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"fake-a"}}`)
	e.put(t, core.KindModel, "small-1", model("acme/small-1", "small-1"))
	e.put(t, core.KindModel, "small-1-1214", model("acme/small-1-1214", "small-1-1214"))
	e.put(t, core.KindModel, "large-1", model("acme/large-1", "large-1"))
	e.put(t, core.KindGroup, "support", `{}`)
	e.put(t, core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	if _, err := e.st.PutListings(ctx, "demo", "fake-a", []core.Listing{
		{VendorModel: "small-1", ModelID: "acme/small-1", MatchedBy: "offer"},
		{VendorModel: "small-1-1214", ModelID: "acme/small-1-1214", MatchedBy: "offer"},
	}, catNow); err != nil {
		t.Fatal(err)
	}

	// large-1 retires too, but nothing names it: there is nothing to switch.
	items := e.collect(t, retiringCollector)
	if len(items) != 1 {
		t.Fatalf("items %v, want small-1's alone", catIDs(items))
	}
	it := items[0]
	title := "small-1 retires on 2027-01-01, in 31 days. The catalog names small-1-1214 as its successor."
	if it.ID != "retiring:small-1:2027-01-01" || it.Kind != core.InboxRetiring || it.Title != title || it.Due != "2027-01-01" ||
		it.Model != "small-1" || it.NewModel != "small-1-1214" || it.Subject != (core.InboxRef{Kind: "model", Name: "small-1"}) {
		t.Fatalf("item %+v", it)
	}
	if !slices.Equal(it.Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}}) ||
		!slices.Equal(it.Actions, []string{core.InboxActReviewSwitch, core.InboxActDismiss}) || it.CreatedAt.IsZero() {
		t.Fatalf("touches %+v, actions %v, created %v", it.Touches, it.Actions, it.CreatedAt)
	}

	// With the catalog off the kind answers nothing.
	if items, err := retiringCollector(Deps{Store: e.st, Registry: e.reg})(ctx, "demo", catNow); err != nil || items != nil {
		t.Fatalf("no catalog: %+v %v", items, err)
	}
}

func TestGoneKind(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-a", catVendor)
	for _, m := range []string{"small-1", "large-1"} {
		e.put(t, core.KindModel, m, `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-v"}]}]}`)
	}
	list := func(at time.Time, ids ...string) {
		t.Helper()
		var ls []core.Listing
		for _, id := range ids {
			ls = append(ls, core.Listing{VendorModel: id})
		}
		if _, err := e.st.PutListings(ctx, "demo", "fake-a", ls, at); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(id string, at time.Time) {
		t.Helper()
		if ok, err := e.st.MarkGone(ctx, "demo", "fake-a", id, "listing", at); err != nil || !ok {
			t.Fatalf("mark %s gone: %v %v", id, ok, err)
		}
	}
	list(catNow.Add(-72*time.Hour), "small-1-v", "unused-v")
	first := catNow.Add(-48 * time.Hour)
	gone("small-1-v", first)
	gone("unused-v", first) // no route sends to it: no item

	// No catalog needed: the listings are the project's own.
	items, err := goneCollector(Deps{Store: e.st, Registry: e.reg})(ctx, "demo", catNow)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("gone:fake-a/small-1-v:%d", first.Unix())
	if len(items) != 1 || items[0].ID != want {
		t.Fatalf("items %v, want %s", catIDs(items), want)
	}
	it := items[0]
	if it.Title != "fake-a no longer lists small-1-v, which the models large-1 and small-1 route to." || it.Vendor != "fake-a" ||
		it.VendorModel != "small-1-v" || it.Model != "large-1" || !it.CreatedAt.Equal(first) ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "model", Name: "large-1"}, {Kind: "model", Name: "small-1"}}) ||
		!slices.Equal(it.Actions, []string{core.InboxActReviewSwitch, core.InboxActDismiss}) {
		t.Fatalf("item %+v", it)
	}

	// Listed again, then gone again: a new episode with a new key.
	list(catNow.Add(-24*time.Hour), "small-1-v")
	again := catNow.Add(-time.Hour)
	gone("small-1-v", again)
	if ids := catIDs(e.collect(t, goneCollector)); !slices.Equal(ids, []string{fmt.Sprintf("gone:fake-a/small-1-v:%d", again.Unix())}) {
		t.Fatalf("ids %v", ids)
	}
}

func TestSourceFailingKind(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-b", catVendor)
	// fake-c's list failed before it was turned off: the vendors source no longer lists it, so its old state never shows.
	e.put(t, core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"list":"off"}}`)
	okAt := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	staleAt := catNow.Add(-30 * time.Hour)
	for _, st := range []core.SourceState{
		{Name: "vendors:demo", LastOKAt: okAt, Failures: 3, LastError: "fake-b: 503 Service Unavailable."},
		{Name: "vendors:demo/fake-b", Failures: 4, LastError: strings.Repeat("x", 300)},
		{Name: "vendors:demo/fake-c", Failures: 6, LastError: "fake-c: 404 Not Found"},
		{Name: "litellm", LastOKAt: staleAt},                               // no good run for 30 hours: stale
		{Name: "modelsdev", LastOKAt: catNow.Add(-time.Hour), Failures: 2}, // two failures: not yet
		{Name: "openrouter", Failures: 5},                                  // off by default: never shows
	} {
		if err := e.st.PutSourceState(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	items := e.collect(t, sourceFailingCollector)
	byID := map[string]core.InboxItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if len(items) != 3 {
		t.Fatalf("ids %v, want the vendors source, fake-b's list and litellm", catIDs(items))
	}
	vendors := byID[fmt.Sprintf("source_failing:vendors:%d", okAt.Unix())]
	if vendors.Title != "The check of your vendors' lists has failed 3 times in a row since its last good run on 2026-11-20: fake-b: 503 Service Unavailable." ||
		vendors.Subject != (core.InboxRef{Kind: "source", Name: "vendors"}) ||
		!slices.Equal(vendors.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("vendors %+v", vendors)
	}
	fakeB := byID["source_failing:vendors/fake-b:0"]
	if fakeB.Subject != (core.InboxRef{Kind: "vendor", Name: "fake-b"}) || fakeB.Vendor != "fake-b" ||
		fakeB.Title != "Listing fake-b's models has failed 4 times in a row and never worked: "+strings.Repeat("x", 120)+"..." {
		t.Fatalf("fake-b %+v", fakeB)
	}
	litellm := byID[fmt.Sprintf("source_failing:litellm:%d", staleAt.Unix())]
	if litellm.Title != "The LiteLLM catalog has had no good run since 2026-11-30 06:00 UTC." {
		t.Fatalf("litellm %+v", litellm)
	}
	if items, err := sourceFailingCollector(Deps{Store: e.st, Registry: e.reg})(ctx, "demo", catNow); err != nil || items != nil {
		t.Fatalf("no catalog: %+v %v", items, err)
	}
}

// A vendor the vendors source does not list opens no source_failing item, and an open item goes by the next run
// once its vendor stops being listed. fake-b is on an adapter no lister serves, with a catalog block that sets only
// prices: three runs leave it out. fake-c's and fake-d's lists fail three times, which opens their items; then
// fake-c's list is turned off and fake-d is deleted.
func TestSourceFailingKindUnlistedVendors(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-b", `{"adapter":"`+catUnlistable+`","base_url":"http://127.0.0.1:9/v1","catalog":{"prices":"manual"}}`)
	e.put(t, core.KindVendor, "fake-c", catVendor)
	e.put(t, core.KindVendor, "fake-d", catVendor)
	run := func(failed int) {
		t.Helper()
		rr, err := e.d.Catalog.Run(ctx, "vendors", "demo", modelcat.RunOptions{})
		if err != nil || rr.Run.Counts["failed_vendors"] != failed || strings.Contains(rr.Run.Error, "fake-b") {
			t.Fatalf("vendors run %+v %v, want %d failed and fake-b not tried", rr.Run, err, failed)
		}
	}
	for range 3 {
		run(2)
	}
	if ids := catIDs(e.collect(t, sourceFailingCollector)); !slices.Equal(ids, []string{"source_failing:vendors/fake-c:0", "source_failing:vendors/fake-d:0"}) {
		t.Fatalf("after three runs: ids %v, want fake-c's and fake-d's lists only", ids)
	}
	if st, err := e.st.GetSourceState(ctx, modelcat.VendorStateName("demo", "fake-b")); err != nil || st.LastRun != 0 {
		t.Fatalf("fake-b state %+v %v, want none", st, err)
	}

	e.put(t, core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"list":"off"}}`)
	if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-d", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	run(0)
	if ids := catIDs(e.collect(t, sourceFailingCollector)); len(ids) != 0 {
		t.Fatalf("after fake-c's list was turned off and fake-d deleted: ids %v, want none", ids)
	}
}

// A server that ran before vendors on an adapter no lister serves were left out keeps their failing state rows. The
// item such a row opened goes on the next read, with no run in between; a vendor on that adapter that names a lister
// in catalog.list is listed, so the same state still opens its item.
func TestSourceFailingKindOldStateOfUnlistedVendor(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-b", `{"adapter":"`+catUnlistable+`","base_url":"http://127.0.0.1:9/v1","catalog":{"prices":"manual"}}`)
	e.put(t, core.KindVendor, "fake-c", `{"adapter":"`+catUnlistable+`","base_url":"http://127.0.0.1:9/v1","catalog":{"list":"openai"}}`)
	for _, vendor := range []string{"fake-b", "fake-c"} {
		if err := e.st.PutSourceState(ctx, core.SourceState{Name: modelcat.VendorStateName("demo", vendor), Failures: 3,
			LastError: "no lister named " + catUnlistable}); err != nil {
			t.Fatal(err)
		}
	}
	if ids := catIDs(e.collect(t, sourceFailingCollector)); !slices.Equal(ids, []string{"source_failing:vendors/fake-c:0"}) {
		t.Fatalf("ids %v, want fake-c's list only", ids)
	}
	states, err := e.d.Catalog.VendorStates(ctx, "demo")
	if err != nil || len(states) != 1 || states[0].Vendor != "fake-c" || states[0].Failures != 3 {
		t.Fatalf("VendorStates %+v %v, want fake-c's only", states, err)
	}
}

func TestPriceDriftKind(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindVendor, "fake-b", catVendor)
	version := e.put(t, core.KindModel, "small-1", `{"types":["chat"],"price":{"input":1,"output":1},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	// Each call is 1000 input tokens: $0.001 at the list price. fake-a reports 18% more, fake-b 5% more.
	calls := func(vendor string, n int, reported float64) []core.CallRow {
		rows := make([]core.CallRow, n)
		for i := range rows {
			id, cost := core.NewID(), reported
			rows[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: catNow.Add(-time.Hour),
				Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
				ModelVersion: version, Vendor: vendor, VendorModel: "small-1", Status: "ok",
				Usage: core.Usage{InputTokens: 1000, VendorCostUSD: &cost}, CostSource: core.CostVendorReported, CostUSD: cost,
				Trusted: true, Source: core.SourceGateway, Payer: core.PayerOperator}
		}
		return rows
	}
	if _, err := e.st.InsertCalls(ctx, append(calls("fake-a", 12, 0.00118), calls("fake-b", 12, 0.00105)...)); err != nil {
		t.Fatal(err)
	}
	items := e.collect(t, priceDriftCollector)
	want := fmt.Sprintf("price_drift:fake-a/small-1:%d", version)
	if len(items) != 1 || items[0].ID != want {
		t.Fatalf("items %v, want %s", catIDs(items), want)
	}
	it := items[0]
	if it.Title != "fake-a charged 18% more than its list price for small-1 over 7 days (12 calls)." || it.Vendor != "fake-a" ||
		it.Model != "small-1" || it.Subject != (core.InboxRef{Kind: "model", Name: "small-1"}) ||
		!slices.Equal(it.Actions, []string{core.InboxActOpen, core.InboxActDismiss}) {
		t.Fatalf("item %+v", it)
	}
	// With no notice yet, the item is dated at the start of the 7 days the drift is measured over.
	if !it.CreatedAt.Equal(catNow.Add(-7 * 24 * time.Hour)) {
		t.Fatalf("created_at with no notice %s", it.CreatedAt)
	}
	// With notices, it is dated by the oldest of the last 30 days about this vendor, model and version.
	notice := func(vendor string, version int64, at time.Time) {
		t.Helper()
		data := fmt.Sprintf(`{"vendor":%q,"model":"small-1","model_version":%d,"days":7}`, vendor, version)
		if _, err := e.st.AddNotice(ctx, core.Notice{Project: "demo", Type: "price.drift", Subject: "model:small-1",
			Text: vendor + " drifts on small-1.", Data: json.RawMessage(data), CreatedAt: at, Delivery: "off"}); err != nil {
			t.Fatal(err)
		}
	}
	notice("fake-a", version, catNow.Add(-40*24*time.Hour))   // older than 30 days: not read
	notice("fake-a", version, catNow.Add(-10*24*time.Hour))   // the first in the window
	notice("fake-a", version, catNow.Add(-3*24*time.Hour))    // a later reminder
	notice("fake-a", version+1, catNow.Add(-20*24*time.Hour)) // another version
	notice("fake-b", version, catNow.Add(-25*24*time.Hour))   // another vendor
	for range 2 {
		items = e.collect(t, priceDriftCollector)
		if len(items) != 1 || !items[0].CreatedAt.Equal(catNow.Add(-10*24*time.Hour)) {
			t.Fatalf("created_at with notices: %+v", items)
		}
	}
}

// TestCatTitles covers the title wordings the collector tests do not reach.
func TestCatTitles(t *testing.T) {
	newest := &modelcat.RetiringSuccessor{Identity: "acme/small-1-1214", Rule: "newest"}
	for _, c := range []struct{ got, want string }{
		{catRetiringTitle(modelcat.RetiringModel{Model: "small-1", RetiresAt: "2027-01-15", DaysLeft: 1}),
			"small-1 retires on 2027-01-15, in 1 day."},
		{catRetiringTitle(modelcat.RetiringModel{Model: "small-1", RetiresAt: "2027-01-15", DaysLeft: 0}),
			"small-1 retires today, 2027-01-15."},
		{catRetiringTitle(modelcat.RetiringModel{Model: "small-1", RetiresAt: "2026-12-01", DaysLeft: -14, Successor: newest}),
			"small-1 retired on 2026-12-01, 14 days ago. The newest version its vendors serve is acme/small-1-1214."},
		{catGoneTitle(core.Listing{Vendor: "fake-a", VendorModel: "small-1-v"}, []string{"small-1"}),
			"fake-a no longer lists small-1-v, which the model small-1 routes to."},
		{catGoneTitle(core.Listing{Vendor: "fake-a", VendorModel: "small-1-v", GoneReason: "ledger"}, []string{"embed-1", "large-1", "small-1"}),
			"fake-a answers that it no longer serves small-1-v, which the models embed-1, large-1 and small-1 route to."},
		{catDriftTitle(modelcat.DriftRow{Vendor: "fake-b", Model: "small-1", Calls: 1, Ratio: 0.874}, 7),
			"fake-b charged 13% less than its list price for small-1 over 7 days (1 call)."},
		{catSourceTitle("vendor", "fake-b", core.SourceState{LastOKAt: catNow.Add(-30 * time.Hour), LastError: "fake-b: 401\n  key revoked."}),
			"Listing fake-b's models has had no good list since 2026-11-30 06:00 UTC: fake-b: 401 key revoked."},
		// A cut that falls right after a period ends in three dots, not four.
		{catSourceTitle("source", "litellm", core.SourceState{Failures: 3, LastError: strings.Repeat("x", 119) + ". Then more."}),
			"The LiteLLM catalog has failed 3 times in a row and never worked: " + strings.Repeat("x", 119) + "..."},
		// An HTTP answer reads in words: a vendor's refused key, a catalog's refused access, any other code.
		{catSourceTitle("vendor", "fake-c", core.SourceState{Failures: 3, LastError: "GET https://fake-c.example.com/v1/models: HTTP 401"}),
			"Listing fake-c's models has failed 3 times in a row and never worked: the key was refused (HTTP 401)."},
		{catSourceTitle("source", "vendors", core.SourceState{Failures: 3,
			LastError: "fake-b: GET https://fake-b.example.com/v1/models: HTTP 403; fake-c: GET https://fake-c.example.com/v1/models: HTTP 502"}),
			"The check of your vendors' lists has failed 3 times in a row and never worked: fake-b: the key was refused (HTTP 403); fake-c: could not be read (HTTP 502)."},
		{catSourceTitle("source", "modelsdev", core.SourceState{Failures: 4, LastError: "GET https://models.dev/api.json: HTTP 401"}),
			"The models.dev catalog has failed 4 times in a row and never worked: access was refused (HTTP 401)."},
		{catSourceTitle("source", "extra", core.SourceState{Failures: 3, LastError: "dial tcp: connection refused"}),
			"The extra source has failed 3 times in a row and never worked: dial tcp: connection refused."},
	} {
		if c.got != c.want {
			t.Errorf("title %q, want %q", c.got, c.want)
		}
	}
}

// The HTTP answers TestCatTitles leaves out: a catalog's refused 403, a vendor's list that answered another code, an
// answer inside a longer error, and text that names a URL with no HTTP answer, which stays as written.
func TestCatErrorWords(t *testing.T) {
	for _, c := range []struct {
		in   string
		key  bool
		want string
	}{
		{"GET https://litellm.example.com/prices.json: HTTP 403", false, "access was refused (HTTP 403)"},
		{"GET https://fake-a.example.com/v1/models: HTTP 429", true, "could not be read (HTTP 429)"},
		{"fetch prices: GET https://litellm.example.com/prices.json: HTTP 404", false, "fetch prices: could not be read (HTTP 404)"},
		{"GET https://fake-a.example.com/v1/models: context deadline exceeded", true, "GET https://fake-a.example.com/v1/models: context deadline exceeded"},
		{"", true, ""},
	} {
		if got := catErrorWords(c.in, c.key); got != c.want {
			t.Errorf("catErrorWords(%q, %v) = %q, want %q", c.in, c.key, got, c.want)
		}
	}
}

// What the words leave alone: a failing source's item keeps its id, subject and touches by the source's name, the
// two built-in catalogs TestCatTitles does not name go by their labels, and a vendor list goes by its vendor even
// when the vendor shares a built-in source's name.
func TestCatSourceItemKeepsNames(t *testing.T) {
	st := core.SourceState{Failures: 3, LastError: "GET https://openrouter.example.com/api/v1/models: HTTP 403"}
	for name, label := range map[string]string{"openrouter": "The OpenRouter catalog", "vercel": "The Vercel AI Gateway catalog"} {
		it := catSourceItem("source", name, name, st, catNow)
		ref := core.InboxRef{Kind: "source", Name: name}
		if it.ID != "source_failing:"+name+":0" || it.Subject != ref || !slices.Equal(it.Touches, []core.InboxRef{ref}) ||
			it.Title != label+" has failed 3 times in a row and never worked: access was refused (HTTP 403)." {
			t.Errorf("%s: %+v", name, it)
		}
	}
	v := catSourceItem("vendor", "openrouter", "vendors/openrouter", st, catNow)
	if v.ID != "source_failing:vendors/openrouter:0" || v.Vendor != "openrouter" ||
		v.Title != "Listing openrouter's models has failed 3 times in a row and never worked: the key was refused (HTTP 403)." {
		t.Errorf("vendor openrouter: %+v", v)
	}
}

// catCalls are n production calls of model small-1 at one version on one vendor, each 1000 input tokens that the
// vendor reported at the cost given.
func catCalls(vendor string, version int64, n int, reported float64) []core.CallRow {
	rows := make([]core.CallRow, n)
	for i := range rows {
		id, cost := core.NewID(), reported
		rows[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: catNow.Add(-time.Hour),
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
			ModelVersion: version, Vendor: vendor, VendorModel: "small-1", Status: "ok",
			Usage: core.Usage{InputTokens: 1000, VendorCostUSD: &cost}, CostSource: core.CostVendorReported, CostUSD: cost,
			Trusted: true, Source: core.SourceGateway, Payer: core.PayerOperator}
	}
	return rows
}

// TestPriceDriftKindNewestVersion: one item per vendor and model, for its newest drifting version, as the catalog's
// drift pass sends one notice. A newer version that does not drift leaves the older drifting one's item.
func TestPriceDriftKindNewestVersion(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindVendor, "fake-b", catVendor)
	route := `"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},{"vendor":"fake-b","vendor_model":"small-1"}]}]}`
	v1 := e.put(t, core.KindModel, "small-1", `{"types":["chat"],"price":{"input":1,"output":1},`+route)
	v2 := e.put(t, core.KindModel, "small-1", `{"types":["chat"],"price":{"input":2,"output":2},`+route)
	// v1 lists $0.001 a call and v2 $0.002. fake-a drifts on both versions (20% more, then 15% less); fake-b drifts
	// on v1 only.
	var rows []core.CallRow
	rows = append(rows, catCalls("fake-a", v1, 12, 0.0012)...)
	rows = append(rows, catCalls("fake-a", v2, 12, 0.0017)...)
	rows = append(rows, catCalls("fake-b", v1, 12, 0.0012)...)
	rows = append(rows, catCalls("fake-b", v2, 12, 0.002)...)
	if _, err := e.st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	byID := map[string]core.InboxItem{}
	items := e.collect(t, priceDriftCollector)
	for _, it := range items {
		byID[it.ID] = it
	}
	a, b := fmt.Sprintf("price_drift:fake-a/small-1:%d", v2), fmt.Sprintf("price_drift:fake-b/small-1:%d", v1)
	if len(items) != 2 || byID[a].ID == "" || byID[b].ID == "" {
		t.Fatalf("items %v, want %s and %s", catIDs(items), a, b)
	}
	if got := byID[a].Title; got != "fake-a charged 15% less than its list price for small-1 over 7 days (12 calls)." {
		t.Fatalf("fake-a title %q", got)
	}
	if got := byID[b].Title; got != "fake-b charged 20% more than its list price for small-1 over 7 days (12 calls)." {
		t.Fatalf("fake-b title %q", got)
	}
}

// TestPriceDriftKindDatedByDriftPass: the item reads the notice the catalog's own drift pass sends, so a read two
// days later still dates it when the pass told a person, not at the read.
func TestPriceDriftKindDatedByDriftPass(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-a", catVendor)
	version := e.put(t, core.KindModel, "small-1", `{"types":["chat"],"price":{"input":1,"output":1},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
	if _, err := e.st.InsertCalls(ctx, catCalls("fake-a", version, 12, 0.0012)); err != nil {
		t.Fatal(err)
	}
	rr, err := e.d.Catalog.Run(ctx, "vendors", "demo", modelcat.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var sent []core.Notice
	for _, n := range rr.Notices {
		if n.Type == "price.drift" {
			sent = append(sent, n)
		}
	}
	if len(sent) != 1 || !sent[0].CreatedAt.Equal(catNow) {
		t.Fatalf("the drift pass sent %+v, want one price.drift notice at %s", sent, catNow)
	}
	items, err := priceDriftCollector(e.d)(ctx, "demo", catNow.Add(48*time.Hour))
	want := fmt.Sprintf("price_drift:fake-a/small-1:%d", version)
	if err != nil || len(items) != 1 || items[0].ID != want || !items[0].CreatedAt.Equal(catNow) {
		t.Fatalf("items %+v %v, want %s dated %s", items, err, want, catNow)
	}
}

// TestSourceFailingKindSettings: a source's own interval sets when it goes stale (twice it, when that is longer than
// a day), and a source that does not run never shows: one turned off, seed, or one neither built in nor a file.
func TestSourceFailingKindSettings(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	// demo is the oldest project, so it is the catalog admin project and its catalog_source objects count.
	e.put(t, core.KindCatalogSource, "litellm", `{"kind":"litellm","every_seconds":86400}`)
	e.put(t, core.KindCatalogSource, "modelsdev", `{"kind":"modelsdev","enabled":false}`)
	e.put(t, core.KindCatalogSource, "extra", `{"kind":"file","location":"extra.yaml"}`)
	e.put(t, core.KindCatalogSource, "mirror", `{"kind":"litellm","location":"https://example.com/litellm.json"}`)
	put := func(st core.SourceState) {
		t.Helper()
		if err := e.st.PutSourceState(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	put(core.SourceState{Name: "litellm", LastOKAt: catNow.Add(-30 * time.Hour)}) // daily: stale at 48 hours, not yet
	put(core.SourceState{Name: "modelsdev", Failures: 5, LastError: "turned off"})
	put(core.SourceState{Name: "seed", Failures: 9})
	put(core.SourceState{Name: "mirror", Failures: 4})
	put(core.SourceState{Name: "extra", Failures: 3, LastError: "extra.yaml: no such file"})

	items := e.collect(t, sourceFailingCollector)
	if len(items) != 1 || items[0].ID != "source_failing:extra:0" ||
		items[0].Title != "The extra source has failed 3 times in a row and never worked: extra.yaml: no such file." ||
		items[0].Subject != (core.InboxRef{Kind: "source", Name: "extra"}) || !items[0].CreatedAt.Equal(catNow) {
		t.Fatalf("items %+v, want the extra source alone", items)
	}

	okAt := catNow.Add(-50 * time.Hour)
	put(core.SourceState{Name: "litellm", LastOKAt: okAt})
	ids := catIDs(e.collect(t, sourceFailingCollector))
	slices.Sort(ids)
	if want := []string{"source_failing:extra:0", fmt.Sprintf("source_failing:litellm:%d", okAt.Unix())}; !slices.Equal(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
}

// TestCatKindsStoreNothing: the four kinds come in through the service from init, with their groups, and a list
// writes no inbox row; only a person's dismissal stores one, and it hides that item alone.
func TestCatKindsStoreNothing(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-v"}]}]}`)
	if _, err := e.st.PutListings(ctx, "demo", "fake-a", []core.Listing{{VendorModel: "small-1-v"}}, catNow.Add(-72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	goneAt := catNow.Add(-2 * time.Hour)
	if ok, err := e.st.MarkGone(ctx, "demo", "fake-a", "small-1-v", "ledger", goneAt); err != nil || !ok {
		t.Fatalf("mark gone: %v %v", ok, err)
	}
	if err := e.st.PutSourceState(ctx, core.SourceState{Name: "vendors:demo", LastOKAt: catNow.Add(-time.Hour), Failures: 3}); err != nil {
		t.Fatal(err)
	}
	rowCount := func() int {
		t.Helper()
		rows, err := e.st.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	s := New(e.d)
	page, err := s.List(ctx, "demo", ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	gone := fmt.Sprintf("gone:fake-a/small-1-v:%d", goneAt.Unix())
	source := fmt.Sprintf("source_failing:vendors:%d", catNow.Add(-time.Hour).Unix())
	groups := map[string]string{}
	for _, it := range page.Items {
		groups[it.ID] = it.Group
	}
	if len(page.Unavailable) != 0 || len(page.Items) != 2 || groups[gone] != core.InboxGroupModels || groups[source] != core.InboxGroupVendors {
		t.Fatalf("page %+v", page)
	}
	if page.Counts.ByKind[core.InboxGone] != 1 || page.Counts.ByKind[core.InboxSourceFailing] != 1 {
		t.Fatalf("counts %+v", page.Counts)
	}
	if n := rowCount(); n != 0 {
		t.Fatalf("a list stored %d inbox rows, want none", n)
	}

	if _, err := s.Dismiss(ctx, "demo", []string{gone}, false, "admin"); err != nil {
		t.Fatal(err)
	}
	if n := rowCount(); n != 1 {
		t.Fatalf("after one dismissal: %d inbox rows, want 1", n)
	}
	page, err = s.List(ctx, "demo", ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if ids := catIDs(page.Items); !slices.Equal(ids, []string{source}) {
		t.Fatalf("after dismissal: %v, want %s alone", ids, source)
	}
}

// A source or vendor list that never had a good run is dated by the first run of its failing streak, so it keeps its
// place in the newest-first list instead of reading "just now" on every read.
func TestSourceFailingDatedByItsFirstFailure(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-b", catVendor)
	starts := []time.Time{catNow.Add(-74 * time.Hour), catNow.Add(-50 * time.Hour), catNow.Add(-26 * time.Hour), catNow.Add(-2 * time.Hour)}
	for _, at := range starts {
		for _, src := range [][2]string{{"vendors", "demo"}, {"litellm", ""}} {
			run, err := e.st.StartRun(ctx, src[0], src[1], at)
			if err != nil {
				t.Fatal(err)
			}
			run.Status, run.FinishedAt, run.Error = "failed", at.Add(time.Minute), "refused"
			if err := e.st.FinishRun(ctx, run); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, st := range []core.SourceState{
		{Name: "vendors:demo/fake-b", Failures: 3, LastError: "GET http://127.0.0.1:9/v1/models: HTTP 401"},
		{Name: "litellm", Failures: 4, LastError: "GET http://127.0.0.1:9/litellm.json: HTTP 503"},
	} {
		if err := e.st.PutSourceState(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]time.Time{
		"source_failing:vendors/fake-b:0": starts[1], // its 3 failures: the newest 3 runs of the vendors source
		"source_failing:litellm:0":        starts[0], // its 4: every run
	}
	for _, read := range []int{1, 2} { // the same date on every read
		got := map[string]time.Time{}
		for _, it := range e.collect(t, sourceFailingCollector) {
			got[it.ID] = it.CreatedAt
		}
		for id, at := range want {
			if !got[id].Equal(at) {
				t.Errorf("read %d: %s dated %v, want %v", read, id, got[id], at)
			}
		}
	}
}
