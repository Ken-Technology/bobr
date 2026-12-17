// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// factsRule sets project demo's price_change rule; "" leaves it unset (ask).
func factsRule(t *testing.T, e *dbEnv, rule string) {
	t.Helper()
	spec := `{}`
	if rule != "" {
		spec = `{"catalog":{"upstream":{"price_change":"` + rule + `"}}}`
	}
	factsPut(t, e, core.KindSettings, "project", spec)
}

// factsItems is project demo's price_change items, the most recently updated first.
func factsItems(t *testing.T, e *dbEnv) []core.InboxItem {
	t.Helper()
	items, err := e.st.ListInboxItems(context.Background(), core.InboxQuery{Project: "demo", Kinds: []string{core.InboxPriceChange}})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// factsCutB is demo-v4 with demo-b's swift-3 input at 2.7 too: the last {input: 3, output: 12} before swift-4 is
// demo-b's swift-3.
func factsCutB(t *testing.T) []byte {
	t.Helper()
	v4 := string(demoFile(t, "demo-v4.yaml"))
	cut := strings.Index(v4, "- id: acme/swift-4")
	at := strings.LastIndex(v4[:cut], "price: {input: 3, output: 12}")
	return []byte(v4[:at] + "price: {input: 2.7, output: 12}" + v4[at+len("price: {input: 3, output: 12}"):])
}

// factsTwoVendors is swift-3 routed to fake-a, then fake-b, both billed at the model's catalog price.
const factsTwoVendors = `{"catalog":"acme/swift-3","types":["chat"],"capabilities":{"context_window":128000,"max_output_tokens":8192},` +
	`"price":` + factsCatalogPrice + `,"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3"}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"swift-3"}]}]}`

// factsAgain runs the same catalog file again, fetched anew (a comment line n makes the payload new).
func factsAgain(t *testing.T, e *dbEnv, file string, n int) {
	t.Helper()
	factsWriteFile(t, e, append(demoFile(t, file), []byte(fmt.Sprintf("# fetched again, %d\n", n))...))
	factsRunOK(t, e)
}

// The project's rule unset is ask: demo-v4's new price for fake-a writes nothing and opens one item with Apply
// price, the price before (fake-a's bill) and after; no notice is sent.
func TestFactsPriceAsk(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 1 || m.Price.Input != 3 {
		t.Fatalf("swift-3 is version %d at input %v, want version 1 at 3: ask writes nothing", v, m.Price.Input)
	}
	items := factsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("items %+v, want one", items)
	}
	it := items[0]
	if it.State != core.InboxOpen || it.Vendor != "fake-a" || it.Model != "swift-3" || it.VendorModel != "swift-3" || it.SetByHand ||
		it.Subject != (core.InboxRef{Kind: "model", Name: "swift-3"}) ||
		!slices.Equal(it.Actions, []string{core.InboxActApplyPrice, core.InboxActDismiss}) || len(it.ChangeIDs) != 0 {
		t.Errorf("item %+v", it)
	}
	if it.PriceBefore == nil || !reflect.DeepEqual(*it.PriceBefore, m.Price) {
		t.Errorf("price_before %+v, want fake-a's bill, the model's price %+v", it.PriceBefore, m.Price)
	}
	if p := it.PriceAfter; p == nil || p.Input != 2.4 || p.Output != 12 || p.Source != "catalog" || p.SourceURL != factsSourceURL {
		t.Errorf("price_after %+v, want demo-a's 2.4, source catalog", p)
	}
	if want := "fake-a lowered the price of swift-3: input $3.00 -> $2.40 per 1M tokens."; it.Title != want {
		t.Errorf("title %q, want %q", it.Title, want)
	}
	if prefix := "price_change:swift-3:fake-a:"; !strings.HasPrefix(it.ID, prefix) || len(it.ID) != len(prefix)+12 {
		t.Errorf("key %q, want %s and 12 hex", it.ID, prefix)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 0 {
		t.Errorf("notices %+v, want none: nothing was written", n)
	}
}

// auto writes the price as before and lists it as applied automatically, with the write's change id and an undo.
func TestFactsPriceAuto(t *testing.T) {
	e := factsEnv(t) // the project's rule is auto
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 2.4 {
		t.Fatalf("swift-3 is version %d at input %v, want version 2 at 2.4", v, m.Price.Input)
	}
	changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "swift-3", 0, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes %+v %v", changes, err)
	}
	items := factsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("items %+v, want one", items)
	}
	it := items[0]
	if it.State != core.InboxAutoApplied || !slices.Equal(it.ChangeIDs, []int64{changes[0].ID}) ||
		!slices.Equal(it.Actions, []string{core.InboxActUndo}) || it.PriceBefore == nil || it.PriceBefore.Input != 3 ||
		it.PriceAfter == nil || it.PriceAfter.Input != 2.4 || it.Title != "fake-a lowered the price of swift-3: input $3.00 -> $2.40 per 1M tokens." {
		t.Errorf("item %+v", it)
	}
	if n := factsNotices(t, e, "price.changed"); len(n) != 1 {
		t.Errorf("%d price.changed notices, want 1 for the write", len(n))
	}
}

// ignore writes nothing and stores nothing.
func TestFactsPriceIgnore(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ignore")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	if _, v := factsModel(t, e, "swift-3"); v != 1 {
		t.Errorf("swift-3 is version %d, want 1", v)
	}
	if items := factsItems(t, e); len(items) != 0 {
		t.Errorf("items %+v, want none", items)
	}
}

// A vendor's own rule wins over the project's. With the project on ask and fake-a on auto, and both vendors' prices
// cut, fake-a's price is written and fake-b's waits in the inbox: fake-b keeps its old bill as its own.
func TestFactsPriceVendorRule(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",`+
		`"catalog":{"provider":"demo-a","list":"off"},"upstream":{"price_change":"auto"}}`)
	factsPut(t, e, core.KindModel, "swift-3", factsTwoVendors)
	factsWriteFile(t, e, factsCutB(t))
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 2.4 || m.Route[0].Vendors[0].Price != nil {
		t.Fatalf("swift-3 version %d: %+v, want the model's price at fake-a's 2.4 and fake-a billed at it", v, m)
	}
	if p := m.Route[1].Vendors[0].Price; p == nil || p.Input != 3 {
		t.Fatalf("fake-b's price %+v, want its old bill, input 3, as its own", p)
	}
	byVendor := map[string]core.InboxItem{}
	for _, it := range factsItems(t, e) {
		byVendor[it.Vendor] = it
	}
	if a := byVendor["fake-a"]; len(byVendor) != 2 || a.State != core.InboxAutoApplied || a.PriceAfter == nil || a.PriceAfter.Input != 2.4 {
		t.Errorf("fake-a's item %+v (of %d vendors)", a, len(byVendor))
	}
	if b := byVendor["fake-b"]; b.State != core.InboxOpen || b.PriceBefore == nil || b.PriceBefore.Input != 3 ||
		b.PriceAfter == nil || b.PriceAfter.Input != 2.7 || b.Title != "fake-b lowered the price of swift-3: input $3.00 -> $2.70 per 1M tokens." {
		t.Errorf("fake-b's item %+v", b)
	}
}

// Two vendors of one model under auto are one write: both items are applied automatically and hold its one change
// id, so an undo of either (the inbox's undo reverts the change and moves every item holding it) undoes both.
func TestFactsPriceAutoOneWrite(t *testing.T) {
	e := factsEnv(t) // auto, for fake-a and fake-b alike
	factsPut(t, e, core.KindModel, "swift-3", factsTwoVendors)
	factsWriteFile(t, e, factsCutB(t))
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Price.Input != 2.4 {
		t.Fatalf("swift-3 is version %d at input %v, want one write: version 2 at fake-a's 2.4", v, m.Price.Input)
	}
	if p := m.Route[1].Vendors[0].Price; p == nil || p.Input != 2.7 {
		t.Fatalf("fake-b's price %+v, want its new 2.7 as its own", p)
	}
	changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "swift-3", 0, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes %+v %v", changes, err)
	}
	items := factsItems(t, e)
	vendors := map[string]bool{}
	for _, it := range items {
		vendors[it.Vendor] = true
		if it.State != core.InboxAutoApplied || !slices.Equal(it.ChangeIDs, []int64{changes[0].ID}) {
			t.Errorf("item %+v, want auto_applied with change id %d", it, changes[0].ID)
		}
	}
	if len(items) != 2 || !vendors["fake-a"] || !vendors["fake-b"] {
		t.Errorf("items %+v, want one for fake-a and one for fake-b", items)
	}
}

// A price a person set is never written, whatever the rule. A run that changes its offer's price asks, with
// set_by_hand and Follow price; a run that only creates the offers asks nothing.
func TestFactsPriceSetByHand(t *testing.T) {
	e := factsEnv(t) // auto
	factsPut(t, e, core.KindModel, "plain-3", factsSwift3(`{"input":3,"output":12}`))
	factsPut(t, e, core.KindModel, "manual-3", factsSwift3(`{"input":3.5,"output":12,"source":"manual"}`))
	factsRunOK(t, e) // demo-v3: the offers are created, no offer's price changed
	if items := factsItems(t, e); len(items) != 0 {
		t.Fatalf("items after demo-v3 %+v, want none", items)
	}
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	for _, name := range []string{"plain-3", "manual-3"} {
		if _, v := factsModel(t, e, name); v != 1 {
			t.Errorf("%s is version %d, want 1: a person's price is never written", name, v)
		}
	}
	titles := map[string]string{}
	for _, it := range factsItems(t, e) {
		titles[it.Model] = it.Title
		if it.State != core.InboxOpen || !it.SetByHand || it.PriceAfter == nil || it.PriceAfter.Input != 2.4 ||
			!slices.Equal(it.Actions, []string{core.InboxActApplyPrice, core.InboxActDismiss, core.InboxActFollowPrice}) {
			t.Errorf("item %+v", it)
		}
	}
	if want := "fake-a lowered the price of manual-3: input $3.50 -> $2.40 per 1M tokens. You set this price by hand."; titles["manual-3"] != want {
		t.Errorf("manual-3's title %q, want %q", titles["manual-3"], want)
	}
	if len(titles) != 2 {
		t.Errorf("items for %v, want plain-3 and manual-3", titles)
	}
}

// A carried price follows the rule once a catalog lists one: under auto it is written with source catalog, and its
// item says a catalog now lists the price.
func TestFactsPriceCarried(t *testing.T) {
	e := factsEnv(t) // auto
	factsPut(t, e, core.KindModel, "carried-3", factsSwift3(`{"input":3,"output":12,"source":"carried"}`))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	if m, v := factsModel(t, e, "carried-3"); v != 2 || m.Price.Input != 2.4 || m.Price.Source != "catalog" {
		t.Fatalf("carried-3 version %d at %+v, want version 2 at demo-a's 2.4, source catalog", v, m.Price)
	}
	items := factsItems(t, e)
	if len(items) != 1 || items[0].State != core.InboxAutoApplied ||
		items[0].Title != "A catalog now lists the price of carried-3 at fake-a: input $3.00 -> $2.40 per 1M tokens." {
		t.Fatalf("items %+v", items)
	}
}

// The same price seen again changes nothing, and a price a person dismissed never comes back.
func TestFactsPriceItemOnce(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	factsAgain(t, e, "demo-v4.yaml", 1)
	items := factsItems(t, e)
	if len(items) != 1 || items[0].State != core.InboxOpen {
		t.Fatalf("items after the same price twice %+v, want one open", items)
	}
	if _, err := e.st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{items[0].ID}, From: []string{core.InboxOpen},
		To: core.InboxDismissed, By: "ana@example.com"}); err != nil {
		t.Fatal(err)
	}
	factsAgain(t, e, "demo-v4.yaml", 2)
	items = factsItems(t, e)
	if len(items) != 1 || items[0].State != core.InboxDismissed || items[0].ResolvedBy != "ana@example.com" {
		t.Fatalf("items after a dismissal and another run %+v, want the one, still dismissed by ana", items)
	}
	if _, v := factsModel(t, e, "swift-3"); v != 1 {
		t.Errorf("swift-3 is version %d, want 1", v)
	}
}

// A newer price at the same vendor supersedes the older open item, so only the newest can be applied; a catalog that
// goes back to the price the model bills at leaves no item open.
func TestFactsPriceSupersedes(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 {
		t.Fatalf("items after demo-v4 %+v, want one", first)
	}
	v4 := string(demoFile(t, "demo-v4.yaml"))
	factsWriteFile(t, e, []byte(strings.Replace(v4, "price: {input: 2.4, output: 12}", "price: {input: 2, output: 12}", 1)))
	factsRunOK(t, e)

	byID := map[string]core.InboxItem{}
	for _, it := range factsItems(t, e) {
		byID[it.ID] = it
	}
	if old := byID[first[0].ID]; len(byID) != 2 || old.State != core.InboxDismissed || old.ResolvedBy != "" {
		t.Fatalf("the older item %+v (of %d), want dismissed by bobr", old, len(byID))
	}
	for id, it := range byID {
		if id != first[0].ID && (it.State != core.InboxOpen || it.PriceAfter == nil || it.PriceAfter.Input != 2 ||
			it.Title != "fake-a lowered the price of swift-3: input $3.00 -> $2.00 per 1M tokens.") {
			t.Errorf("the newer item %+v", it)
		}
	}

	factsFile(t, e, "demo-v3.yaml") // back to 3, the model's price
	factsRunOK(t, e)
	for _, it := range factsItems(t, e) {
		if it.State == core.InboxOpen {
			t.Errorf("item %s is still open after the catalog went back to the model's price", it.ID)
		}
	}
}

// The catalog leaves a stale price item open while an inbox write holds the project's inbox lock, and dismisses
// it on a later run.
func TestFactsSettleWaitsForTheInbox(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 {
		t.Fatalf("items after demo-v4 %+v, want one", first)
	}
	unlock, ok, err := e.st.TryLock(context.Background(), core.InboxLock("demo"))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	v4 := string(demoFile(t, "demo-v4.yaml"))
	factsWriteFile(t, e, []byte(strings.Replace(v4, "price: {input: 2.4, output: 12}", "price: {input: 2, output: 12}", 1)))
	factsRunOK(t, e)
	stateOf := func(id string) string {
		for _, it := range factsItems(t, e) {
			if it.ID == id {
				return it.State
			}
		}
		return ""
	}
	if got := stateOf(first[0].ID); got != core.InboxOpen {
		t.Fatalf("the older item is %s under the inbox lock, want open", got)
	}
	unlock()
	factsWriteFile(t, e, []byte(strings.Replace(v4, "price: {input: 2.4, output: 12}", "price: {input: 2, output: 12.0}", 1)))
	factsRunOK(t, e)
	if got := stateOf(first[0].ID); got != core.InboxDismissed {
		t.Fatalf("the older item is %s after the lock, want dismissed", got)
	}
}

// The inbox lock holds back only the dismissal of stale price items: a run while an inbox write holds it still
// stores each new price item it finds, open, and leaves the older one open beside it.
func TestFactsStoresItemsWhileTheInboxIsBusy(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	unlock, ok, err := e.st.TryLock(context.Background(), core.InboxLock("demo"))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	defer unlock()
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 || first[0].State != core.InboxOpen {
		t.Fatalf("items after demo-v4 under the inbox lock %+v, want one open", first)
	}
	v4 := string(demoFile(t, "demo-v4.yaml"))
	factsWriteFile(t, e, []byte(strings.Replace(v4, "price: {input: 2.4, output: 12}", "price: {input: 2, output: 12}", 1)))
	factsRunOK(t, e)
	items := factsItems(t, e)
	if len(items) != 2 {
		t.Fatalf("items after a newer price under the inbox lock %+v, want two", items)
	}
	for _, it := range items {
		if it.State != core.InboxOpen {
			t.Errorf("item %s is %s under the inbox lock, want open", it.ID, it.State)
		}
	}
}

// A price a person set asks when its offer's price changes even under ignore, and is still never written.
func TestFactsPriceSetByHandIgnore(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ignore")
	factsPut(t, e, core.KindModel, "manual-3", factsSwift3(`{"input":3,"output":12,"source":"manual"}`))
	factsRunOK(t, e) // demo-v3: the offers are created
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	if _, v := factsModel(t, e, "manual-3"); v != 1 {
		t.Errorf("manual-3 is version %d, want 1", v)
	}
	items := factsItems(t, e)
	if len(items) != 1 || items[0].State != core.InboxOpen || !items[0].SetByHand || items[0].Model != "manual-3" {
		t.Fatalf("items %+v, want one open item for manual-3, set by hand", items)
	}
}

// A price a person set asks only about the offer's own price. When the run changed the offer's price but the entry
// would take its vendor's listing price (the offer has none left), nothing asks: the catalog has no price to apply.
func TestFactsPriceSetByHandListing(t *testing.T) {
	e := factsEnv(t)
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	f := &factsRun{s: e.s, project: "demo", snap: snap, rr: &RunResult{}, moved: map[string]bool{"offer:demo-a/swift-3": true}}
	offer := core.Offer{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3"}
	old := core.ModelSpec{Catalog: "acme/swift-3", Price: core.Price{Input: 3.5, Output: 12, Source: "manual"}}
	rv := core.RouteVendor{Vendor: "fake-a", VendorModel: "swift-3"}
	for _, c := range []struct {
		source string
		items  int
	}{{"listing", 0}, {"catalog", 1}} {
		d, err := f.decide(context.Background(), "manual-3", old, rv, offer, true, factsPrice{price: core.Price{Input: 2, Output: 9, Source: c.source}})
		if err != nil || d.write || d.applied != nil {
			t.Fatalf("a new %s price: decision %+v %v, want nothing written", c.source, d, err)
		}
		if items := factsItems(t, e); len(items) != c.items {
			t.Errorf("after a new %s price: items %+v, want %d", c.source, items, c.items)
		}
	}
}

// The title says raised when every amount bills higher, lowered when every one bills lower, else changed (an unset
// rate bills at the one it falls back to); a price per unit
// reads as one, a carried price says a catalog now lists it, and a person's price says so.
func TestFactsPriceTitle(t *testing.T) {
	for _, c := range []struct {
		before, after core.Price
		hand          bool
		want          string
	}{
		{core.Price{Input: 2, Output: 8}, core.Price{Input: 1, Output: 4}, false,
			"fake-a lowered the price of small-1: input $2.00 -> $1.00, output $8.00 -> $4.00 per 1M tokens."},
		{core.Price{Input: 1, Output: 4}, core.Price{Input: 1.5, Output: 4.25}, false,
			"fake-a raised the price of small-1: input $1.00 -> $1.50, output $4.00 -> $4.25 per 1M tokens."},
		{core.Price{Input: 2, Output: 8}, core.Price{Input: 1, Output: 10}, false,
			"fake-a changed the price of small-1: input $2.00 -> $1.00, output $8.00 -> $10.00 per 1M tokens."},
		{core.Price{Input: 2, CacheRead: 0.5}, core.Price{Input: 2}, false, // unset bills at input, $2
			"fake-a raised the price of small-1: cache read $0.50 -> unset per 1M tokens."},
		{core.Price{Input: 2, Output: 8, Reasoning: 8}, core.Price{Input: 1, Output: 8}, false, // unset bills at output, $8
			"fake-a changed the price of small-1: input $2.00 -> $1.00, reasoning $8.00 -> unset per 1M tokens."},
		{core.Price{PerUnit: 0.01, UnitKind: "image"}, core.Price{PerUnit: 0.02, UnitKind: "image"}, false,
			"fake-a raised the price of small-1: per unit $0.01 -> $0.02."},
		{core.Price{PerUnit: 0.01, UnitKind: "image"}, core.Price{PerUnit: 0.01, UnitKind: "second"}, false,
			"fake-a changed the price of small-1: unit kind image -> second."},
		{core.Price{Input: 2, PerUnit: 0.01, UnitKind: "image"}, core.Price{Input: 1, PerUnit: 0.005, UnitKind: "image"}, false,
			"fake-a lowered the price of small-1: input $2.00 -> $1.00 per 1M tokens; per unit $0.01 -> $0.005."},
		{core.Price{Input: 2, Output: 8, Source: "carried"}, core.Price{Input: 1, Output: 4, Source: "catalog"}, false,
			"A catalog now lists the price of small-1 at fake-a: input $2.00 -> $1.00, output $8.00 -> $4.00 per 1M tokens."},
		{core.Price{Input: 2, Output: 8, Source: "manual"}, core.Price{Input: 1, Output: 4, Source: "catalog"}, true,
			"fake-a lowered the price of small-1: input $2.00 -> $1.00, output $8.00 -> $4.00 per 1M tokens. You set this price by hand."},
	} {
		if got := factsPriceTitle("small-1", "fake-a", c.before, c.after, c.hand); got != c.want {
			t.Errorf("title %q\nwant  %q", got, c.want)
		}
	}
}

// The key is price_change:<model>:<vendor>:<12 hex> of the new price's amounts: where and when the price was read, and
// who set it, are no part of it, so the same amounts fetched another day are the same key.
func TestFactsPriceKey(t *testing.T) {
	read := core.Price{Input: 2.4, Output: 12, Source: "catalog", SourceURL: factsSourceURL, AsOf: "2026-11-20"}
	again := core.Price{Input: 2.4, Output: 12, Source: "listing", AsOf: "2026-11-21"}
	key := factsPriceKey("small-1", "fake-a", read)
	if prefix := "price_change:small-1:fake-a:"; !strings.HasPrefix(key, prefix) || len(key) != len(prefix)+12 ||
		strings.Trim(key[len(prefix):], "0123456789abcdef") != "" {
		t.Errorf("key %q, want %s and 12 hex", key, prefix)
	}
	if k := factsPriceKey("small-1", "fake-a", again); k != key {
		t.Errorf("the same amounts read again are key %q, want %q", k, key)
	}
	for _, k := range []string{
		factsPriceKey("small-1", "fake-a", core.Price{Input: 2, Output: 12}),
		factsPriceKey("small-1", "fake-b", read),
		factsPriceKey("large-1", "fake-a", read),
	} {
		if k == key {
			t.Errorf("key %q for another price, vendor or model", k)
		}
	}
}

// Under auto, a price whose automatic write was undone never comes back: the same price fetched again writes
// nothing and stores nothing, and the item stays undone.
func TestFactsPriceUndoneStaysUndone(t *testing.T) {
	e := factsEnv(t) // auto
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	items := factsItems(t, e)
	if len(items) != 1 || items[0].State != core.InboxAutoApplied {
		t.Fatalf("items %+v, want one applied automatically", items)
	}
	// The undo, as the inbox carries it out: the model back at its old price, the item undone.
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	if _, err := e.st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{items[0].ID},
		From: []string{core.InboxAutoApplied}, To: core.InboxUndone, By: "ana@example.com"}); err != nil {
		t.Fatal(err)
	}
	_, undoneAt := factsModel(t, e, "swift-3")
	factsAgain(t, e, "demo-v4.yaml", 1)
	if m, v := factsModel(t, e, "swift-3"); v != undoneAt || m.Price.Input != 3 {
		t.Errorf("swift-3 version %d at input %v, want version %d at 3: an undone price is never applied again", v, m.Price.Input, undoneAt)
	}
	if items := factsItems(t, e); len(items) != 1 || items[0].State != core.InboxUndone {
		t.Errorf("items %+v, want the one, still undone", items)
	}
}

// Setting the rule to auto does not apply a price already waiting in the inbox: the item stays open and the model
// keeps its price until a person applies it.
func TestFactsPriceAutoLeavesWaiting(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	factsRule(t, e, "auto")
	factsAgain(t, e, "demo-v4.yaml", 1)
	if m, v := factsModel(t, e, "swift-3"); v != 1 || m.Price.Input != 3 {
		t.Errorf("swift-3 version %d at input %v, want version 1 at 3: a waiting price is applied by a person", v, m.Price.Input)
	}
	if items := factsItems(t, e); len(items) != 1 || items[0].State != core.InboxOpen {
		t.Errorf("items %+v, want the one, still open", items)
	}
}

// A carried price under ask is not written: its item waits with Apply price and Dismiss, holds the carried price
// before and the catalog's after, and says a catalog now lists the price.
func TestFactsPriceCarriedAsk(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "carried-3", factsSwift3(`{"input":3,"output":12,"source":"carried"}`))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	if m, v := factsModel(t, e, "carried-3"); v != 1 || m.Price.Input != 3 || m.Price.Source != "carried" {
		t.Fatalf("carried-3 version %d at %+v, want version 1, still carried at 3", v, m.Price)
	}
	items := factsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("items %+v, want one", items)
	}
	it := items[0]
	if it.State != core.InboxOpen || it.SetByHand || !slices.Equal(it.Actions, []string{core.InboxActApplyPrice, core.InboxActDismiss}) ||
		it.PriceBefore == nil || it.PriceBefore.Source != "carried" ||
		it.PriceAfter == nil || it.PriceAfter.Input != 2.4 || it.PriceAfter.Source != "catalog" || it.PriceAfter.SourceURL != factsSourceURL ||
		it.PriceAfter.AsOf == "" || it.CreatedAt.IsZero() ||
		it.Title != "A catalog now lists the price of carried-3 at fake-a: input $3.00 -> $2.40 per 1M tokens." {
		t.Errorf("item %+v", it)
	}
}

// The price rule leaves the limits to their own rule: under price ask and price ignore, with limits on auto, a model
// with a catalog price still takes the catalog's new context window in a write of its own, its price unchanged and
// no notice sent. A vendor whose catalog prices are manual asks nothing, even about a price a person set.
func TestFactsPriceRuleKeepsLimits(t *testing.T) {
	for _, c := range []struct {
		rule  string
		items int
	}{{"ask", 1}, {"ignore", 0}} {
		t.Run(c.rule, func(t *testing.T) {
			e := factsEnv(t)
			factsPut(t, e, core.KindSettings, "project", `{"catalog":{"upstream":{"price_change":"`+c.rule+`","limits_change":"auto"}}}`)
			factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
			factsPut(t, e, core.KindModel, "hand-m3", `{"catalog":"acme/swift-3","types":["chat"],`+
				`"capabilities":{"context_window":128000,"max_output_tokens":8192},"price":{"input":3.5,"output":12},`+
				`"route":[{"vendors":[{"vendor":"fake-m","vendor_model":"swift-3"}]}]}`)
			factsRunOK(t, e) // demo-v3: the offers are created
			v4 := string(demoFile(t, "demo-v4.yaml"))
			factsWriteFile(t, e, []byte(strings.ReplaceAll(v4, "context_window: 128000", "context_window: 200000")))
			factsRunOK(t, e)

			m, v := factsModel(t, e, "swift-3")
			if v != 2 || m.Capabilities.ContextWindow != 200000 || m.Price.Input != 3 || m.Route[0].Vendors[0].Price != nil {
				t.Errorf("swift-3 version %d: %+v, want the context window at 200000 and the price at 3", v, m)
			}
			if m, v := factsModel(t, e, "hand-m3"); v != 1 || m.Capabilities.ContextWindow != 128000 {
				t.Errorf("hand-m3 version %d with limits %+v, want version 1 at 128000", v, m.Capabilities)
			}
			items := factsItems(t, e)
			if len(items) != c.items {
				t.Errorf("items %+v, want %d", items, c.items)
			}
			for _, it := range items {
				if it.Model != "swift-3" || it.Vendor != "fake-a" || it.State != core.InboxOpen {
					t.Errorf("item %+v, want swift-3 at fake-a, open", it)
				}
			}
			if n := factsNotices(t, e, "price.changed"); len(n) != 0 {
				t.Errorf("notices %+v, want none", n)
			}
		})
	}
}

// A carried price the catalog lists at the same amounts bills the same, so nothing asks: under ask, as under auto,
// one write marks it source catalog, with no item and no notice. Under ignore it stays carried.
func TestFactsPriceSourceOnly(t *testing.T) {
	for _, c := range []struct {
		rule    string
		version int64
		source  string
	}{{"ask", 2, "catalog"}, {"auto", 2, "catalog"}, {"ignore", 1, "carried"}} {
		t.Run(c.rule, func(t *testing.T) {
			e := factsEnv(t) // auto
			if c.rule != core.UpstreamAuto {
				factsRule(t, e, c.rule)
			}
			factsPut(t, e, core.KindModel, "carried-3", factsSwift3(`{"input":3,"output":12,"source":"carried"}`))
			factsRunOK(t, e) // demo-v3: demo-a lists swift-3 at the carried amounts, 3 and 12
			if m, v := factsModel(t, e, "carried-3"); v != c.version || m.Price.Input != 3 || m.Price.Output != 12 || m.Price.Source != c.source {
				t.Errorf("carried-3 version %d at %+v, want version %d at 3 and 12, source %s", v, m.Price, c.version, c.source)
			}
			if items := factsItems(t, e); len(items) != 0 {
				t.Errorf("items %+v, want none: the bill did not change", items)
			}
			if n := factsNotices(t, e, "price.changed"); len(n) != 0 {
				t.Errorf("notices %+v, want none", n)
			}
		})
	}
}

// A price that returns is a new change. The catalog's input for swift-3 at fake-a moves 3 -> 2.4 -> 3 -> 2.4 over
// four runs. Under auto each move is applied: the model ends billing 2.4, with one auto_applied item per write, each
// holding its own change id. Under ask nothing is written: the item for the first 2.4 is dismissed by bobr when the
// catalog goes back to the model's price, and the second 2.4 waits in an item of its own.
func TestFactsPriceReturns(t *testing.T) {
	steps := func(t *testing.T, e *dbEnv) {
		t.Helper()
		factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
		factsRunOK(t, e) // demo-v3: 3, the model's price
		for _, file := range []string{"demo-v4.yaml", "demo-v3.yaml", "demo-v4.yaml"} {
			factsFile(t, e, file)
			factsRunOK(t, e)
		}
	}
	t.Run("auto", func(t *testing.T) {
		e := factsEnv(t) // auto
		steps(t, e)
		m, v := factsModel(t, e, "swift-3")
		if v != 4 || m.Price.Input != 2.4 || m.Route[0].Vendors[0].Price != nil {
			t.Fatalf("swift-3 is version %d at input %v, want version 4 at 2.4: each move written", v, m.Price.Input)
		}
		changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "swift-3", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		writes := map[int64]bool{}
		for _, c := range changes {
			writes[c.ID] = true
		}
		items := factsItems(t, e) // newest first
		slices.Reverse(items)
		ids, keys := map[int64]bool{}, map[string]bool{}
		for i, want := range []float64{2.4, 3, 2.4} {
			if i >= len(items) {
				t.Fatalf("items %+v, want 3, one per write", items)
			}
			it := items[i]
			if it.State != core.InboxAutoApplied || it.PriceAfter == nil || it.PriceAfter.Input != want || len(it.ChangeIDs) != 1 ||
				!writes[it.ChangeIDs[0]] || !slices.Equal(it.Actions, []string{core.InboxActUndo}) {
				t.Errorf("item %d %+v, want auto_applied at %v with one change id of the model's writes and an undo", i, it, want)
				continue
			}
			ids[it.ChangeIDs[0]], keys[it.ID] = true, true
		}
		if len(items) != 3 || len(ids) != 3 || len(keys) != 3 {
			t.Errorf("items %+v, want 3 with 3 keys and 3 change ids", items)
		}
		if n := factsNotices(t, e, "price.changed"); len(n) != 3 {
			t.Errorf("%d price.changed notices, want 3, one per write", len(n))
		}
	})
	t.Run("ask", func(t *testing.T) {
		e := factsEnv(t)
		factsRule(t, e, "ask")
		steps(t, e)
		if m, v := factsModel(t, e, "swift-3"); v != 1 || m.Price.Input != 3 {
			t.Fatalf("swift-3 is version %d at input %v, want version 1 at 3: ask writes nothing", v, m.Price.Input)
		}
		items := factsItems(t, e) // newest first
		if len(items) != 2 {
			t.Fatalf("items %+v, want 2: the first 2.4, dismissed, and the second, open", items)
		}
		open, old := items[0], items[1]
		if open.State != core.InboxOpen || open.PriceAfter == nil || open.PriceAfter.Input != 2.4 || open.PriceBefore == nil ||
			open.PriceBefore.Input != 3 || !slices.Equal(open.Actions, []string{core.InboxActApplyPrice, core.InboxActDismiss}) ||
			open.Title != "fake-a lowered the price of swift-3: input $3.00 -> $2.40 per 1M tokens." {
			t.Errorf("the newer item %+v, want open at 2.4", open)
		}
		if old.State != core.InboxDismissed || old.ResolvedBy != "" || old.PriceAfter == nil || old.PriceAfter.Input != 2.4 || old.ID == open.ID {
			t.Errorf("the older item %+v, want the first 2.4, dismissed by bobr, under a key of its own", old)
		}
	})
}

// factsMove moves a stored item as a person would in the inbox, a second after the clock's time.
func factsMove(t *testing.T, e *dbEnv, key, from, to string) {
	t.Helper()
	e.clock.Add(time.Second)
	if _, err := e.st.MoveInboxItems(context.Background(), core.InboxMove{Project: "demo", Keys: []string{key},
		From: []string{from}, To: to, By: "ana@example.com", At: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
}

// factsInput2 is demo-v4 with demo-a's swift-3 input at 2.
func factsInput2(t *testing.T) []byte {
	t.Helper()
	return []byte(strings.Replace(string(demoFile(t, "demo-v4.yaml")), "price: {input: 2.4, output: 12}", "price: {input: 2, output: 12}", 1))
}

// factsAt is swift-3's price at demo-a's input in, as a write from the catalog sets it.
func factsAt(in string) string {
	return `{"input":` + in + `,"output":12,"source":"catalog","source_url":"` + factsSourceURL + `","as_of":"` + factsAsOf + `"}`
}

// A price a person dismissed stays dismissed while nothing is applied, even when the catalog moves off it and back,
// to the model's price or to another price that only waits. Once a person applies another price of the model at that
// vendor, the dismissed price coming back asks again, in an item of its own; the dismissed one stays as it was.
func TestFactsPriceDismissedReturns(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 || first[0].State != core.InboxOpen {
		t.Fatalf("items %+v, want one open", first)
	}
	factsMove(t, e, first[0].ID, core.InboxOpen, core.InboxDismissed)
	factsFile(t, e, "demo-v3.yaml") // back to 3, the model's price
	factsRunOK(t, e)
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	if items := factsItems(t, e); len(items) != 1 || items[0].State != core.InboxDismissed || items[0].ResolvedBy != "ana@example.com" {
		t.Fatalf("items %+v, want the one, still dismissed by ana: nothing was applied", items)
	}

	// Another price that only waits is not applied: 2.4 coming back after it stays dismissed, and bobr dismisses 2.
	factsWriteFile(t, e, factsInput2(t))
	factsRunOK(t, e)
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	items := factsItems(t, e)
	if len(items) != 2 || items[0].State != core.InboxDismissed || items[0].ResolvedBy != "" || items[0].PriceAfter == nil ||
		items[0].PriceAfter.Input != 2 || items[1].ID != first[0].ID || items[1].State != core.InboxDismissed ||
		items[1].ResolvedBy != "ana@example.com" {
		t.Fatalf("items %+v, want 2 dismissed by bobr and the first 2.4 still dismissed by ana: nothing was applied", items)
	}
	replaced := items[0].ID

	// 2 comes back in an item of its own, since bobr dismissed the first. A person applies it: the model bills 2.
	factsWriteFile(t, e, factsInput2(t))
	factsRunOK(t, e)
	items = factsItems(t, e)
	if len(items) != 3 || items[0].State != core.InboxOpen || items[0].PriceAfter == nil || items[0].PriceAfter.Input != 2 ||
		items[0].ID == replaced {
		t.Fatalf("items %+v, want a new open item for 2 first", items)
	}
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsAt("2")))
	factsMove(t, e, items[0].ID, core.InboxOpen, core.InboxApplied)

	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	items = factsItems(t, e)
	if len(items) != 4 {
		t.Fatalf("items %+v, want 4: 2.4 again, 2 applied, 2 dismissed by bobr and the first 2.4 dismissed", items)
	}
	again := items[0]
	if again.State != core.InboxOpen || again.ID == first[0].ID || again.PriceBefore == nil || again.PriceBefore.Input != 2 ||
		again.PriceAfter == nil || again.PriceAfter.Input != 2.4 || again.Title != "fake-a raised the price of swift-3: input $2.00 -> $2.40 per 1M tokens." {
		t.Errorf("the returning price's item %+v, want open, 2 -> 2.4, under a key of its own", again)
	}
	if old := items[3]; old.ID != first[0].ID || old.State != core.InboxDismissed || old.ResolvedBy != "ana@example.com" {
		t.Errorf("the first item %+v, want it as it was, dismissed by ana", old)
	}
	if m, _ := factsModel(t, e, "swift-3"); m.Price.Input != 2 {
		t.Errorf("swift-3 bills %v, want 2 until a person applies 2.4", m.Price.Input)
	}
}

// Under auto, a price whose write was undone stays undone while nothing else is applied. Once another price of the
// model at that vendor is applied, the undone price coming back is applied again, in an item of its own.
func TestFactsPriceUndoneReturns(t *testing.T) {
	e := factsEnv(t) // auto
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 || first[0].State != core.InboxAutoApplied {
		t.Fatalf("items %+v, want one applied automatically", first)
	}
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice)) // the undo: back at 3
	factsMove(t, e, first[0].ID, core.InboxAutoApplied, core.InboxUndone)
	factsAgain(t, e, "demo-v4.yaml", 1)
	if m, _ := factsModel(t, e, "swift-3"); m.Price.Input != 3 || len(factsItems(t, e)) != 1 {
		t.Fatalf("swift-3 at %v with items %+v, want 3 and the one undone item", m.Price.Input, factsItems(t, e))
	}

	factsWriteFile(t, e, factsInput2(t))
	factsRunOK(t, e) // 2 is applied
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e) // 2.4 comes back
	if m, _ := factsModel(t, e, "swift-3"); m.Price.Input != 2.4 {
		t.Errorf("swift-3 bills %v, want 2.4 applied again after 2", m.Price.Input)
	}
	items := factsItems(t, e)
	if len(items) != 3 || items[0].State != core.InboxAutoApplied || items[0].PriceAfter == nil || items[0].PriceAfter.Input != 2.4 ||
		items[0].ID == first[0].ID || len(items[0].ChangeIDs) != 1 || items[1].State != core.InboxAutoApplied ||
		items[2].ID != first[0].ID || items[2].State != core.InboxUndone {
		t.Errorf("items %+v, want 2.4 applied under a new key, 2 applied, and the first 2.4 still undone", items)
	}
}

// Under auto, the price applied last is not applied again on its own: when the bill moved off it outside the inbox
// (a revert of the write), the same price read again changes nothing until another price is applied.
func TestFactsPriceAppliedLastStays(t *testing.T) {
	e := factsEnv(t) // auto
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice)) // a revert: back at 3, the item untouched
	_, reverted := factsModel(t, e, "swift-3")
	factsAgain(t, e, "demo-v4.yaml", 1)
	if m, v := factsModel(t, e, "swift-3"); v != reverted || m.Price.Input != 3 {
		t.Errorf("swift-3 version %d at %v, want version %d at 3: the price applied last is not applied again", v, m.Price.Input, reverted)
	}
	if items := factsItems(t, e); len(items) != 1 || items[0].State != core.InboxAutoApplied {
		t.Errorf("items %+v, want the one, still applied automatically", items)
	}
}

// Keys stored before a price could come back keep working. factsOldKey is the key such a build stored for demo-a's
// swift-3 at 2.4: the same amounts read again, with nothing applied since the item was stored or last moved, store
// and apply nothing more, whatever the item's state, so a deploy neither applies nor opens a stored price again. A
// price applied after the item makes the price coming back a new change, as for any key.
func TestFactsPriceOldKeys(t *testing.T) {
	const factsOldKey = "price_change:swift-3:fake-a:472ae117f3d5"
	if k := factsPriceKey("swift-3", "fake-a", core.Price{Input: 2.4, Output: 12, Source: "catalog"}); k != factsOldKey {
		t.Fatalf("the first key of 2.4 is %q, want the stored %q", k, factsOldKey)
	}
	for _, c := range []struct {
		name, rule, state string
		later             bool // 2.7 was applied after the item last moved, not before
		want              bool // 2.4 is a new change
	}{
		{"waiting", "auto", core.InboxOpen, false, false},
		{"dismissed", "auto", core.InboxDismissed, false, false},
		{"dismissed ask", "ask", core.InboxDismissed, false, false},
		{"undone", "auto", core.InboxUndone, false, false},
		{"applied last", "auto", core.InboxAutoApplied, false, false},
		{"dismissed then 2.7 applied", "auto", core.InboxDismissed, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := factsEnv(t) // auto
			ctx := context.Background()
			if c.rule != core.UpstreamAuto {
				factsRule(t, e, c.rule)
			}
			factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
			start := e.clock.Now()
			item := func(key string, in float64, state string, at time.Time) {
				t.Helper()
				it := core.InboxItem{ID: key, Kind: core.InboxPriceChange, State: state, Title: "fake-a changed the price of swift-3.",
					Subject: core.InboxRef{Kind: "model", Name: "swift-3"}, Vendor: "fake-a", Model: "swift-3", VendorModel: "swift-3",
					PriceBefore: &core.Price{Input: 3, Output: 12}, PriceAfter: &core.Price{Input: in, Output: 12}, CreatedAt: at}
				if _, _, err := e.st.AddInboxItem(ctx, "demo", it); err != nil {
					t.Fatal(err)
				}
			}
			applied := func(at time.Time) { item("price_change:swift-3:fake-a:0123456789ab", 2.7, core.InboxAutoApplied, at) }
			if !c.later {
				applied(start.Add(-3 * time.Hour))
			}
			switch c.state {
			case core.InboxOpen, core.InboxAutoApplied:
				item(factsOldKey, 2.4, c.state, start.Add(-2*time.Hour))
			default:
				from := core.InboxOpen
				if c.state == core.InboxUndone {
					from = core.InboxAutoApplied
				}
				item(factsOldKey, 2.4, from, start.Add(-2*time.Hour))
				if _, err := e.st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{factsOldKey}, From: []string{from},
					To: c.state, By: "ana@example.com", At: start.Add(-time.Hour)}); err != nil {
					t.Fatal(err)
				}
			}
			if c.later {
				applied(start.Add(-30 * time.Minute))
			}
			before := factsItems(t, e)
			factsFile(t, e, "demo-v4.yaml")
			factsRunOK(t, e)

			m, v := factsModel(t, e, "swift-3")
			items := factsItems(t, e)
			old := slices.IndexFunc(items, func(it core.InboxItem) bool { return it.ID == factsOldKey })
			if old < 0 || items[old].State != c.state {
				t.Fatalf("items %+v, want the stored item still %s", items, c.state)
			}
			if !c.want {
				if v != 1 || m.Price.Input != 3 || !reflect.DeepEqual(items, before) {
					t.Errorf("swift-3 version %d at %v, items %+v: want version 1 at 3 and the items as they were %+v", v, m.Price.Input, items, before)
				}
				return
			}
			if v != 2 || m.Price.Input != 2.4 || len(items) != 3 || items[0].ID == factsOldKey || items[0].State != core.InboxAutoApplied ||
				!strings.HasPrefix(items[0].ID, "price_change:swift-3:fake-a:") || len(items[0].ID) != len(factsOldKey) {
				t.Errorf("swift-3 version %d at %v, items %+v: want 2.4 applied under a new key of the same shape", v, m.Price.Input, items)
			}
		})
	}
}

// A price a person dismissed comes back only after another price of that model at that vendor is applied: prices
// applied after the dismissal at another vendor of the model, or for another model at the vendor, leave it dismissed.
func TestFactsPriceDismissedOtherApplied(t *testing.T) {
	e := factsEnv(t)
	ctx := context.Background()
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",`+
		`"catalog":{"provider":"demo-b","list":"off"},"upstream":{"price_change":"auto"}}`)
	factsPut(t, e, core.KindModel, "swift-3", factsTwoVendors)
	factsFile(t, e, "demo-v4.yaml") // fake-a 2.4, asks; fake-b 3, its bill
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 || first[0].Vendor != "fake-a" || first[0].State != core.InboxOpen {
		t.Fatalf("items %+v, want one open for fake-a", first)
	}
	factsMove(t, e, first[0].ID, core.InboxOpen, core.InboxDismissed)

	factsWriteFile(t, e, factsCutB(t)) // fake-b 2.7, applied
	factsRunOK(t, e)
	factsFile(t, e, "demo-v3.yaml") // fake-a 3, its bill; fake-b 3, applied
	factsRunOK(t, e)
	e.clock.Add(time.Second)
	if _, _, err := e.st.AddInboxItem(ctx, "demo", core.InboxItem{ID: "price_change:swift-2:fake-a:0123456789ab",
		Kind: core.InboxPriceChange, State: core.InboxAutoApplied, Title: "fake-a lowered the price of swift-2.",
		Subject: core.InboxRef{Kind: "model", Name: "swift-2"}, Vendor: "fake-a", Model: "swift-2", CreatedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	factsFile(t, e, "demo-v4.yaml") // fake-a 2.4 again
	factsRunOK(t, e)

	byPair := map[string][]core.InboxItem{}
	for _, it := range factsItems(t, e) {
		byPair[it.Model+"/"+it.Vendor] = append(byPair[it.Model+"/"+it.Vendor], it)
	}
	if a := byPair["swift-3/fake-a"]; len(a) != 1 || a[0].ID != first[0].ID || a[0].State != core.InboxDismissed ||
		a[0].ResolvedBy != "ana@example.com" {
		t.Errorf("fake-a's items %+v, want the one, still dismissed by ana", a)
	}
	if b := byPair["swift-3/fake-b"]; len(b) != 2 || b[0].State != core.InboxAutoApplied || b[1].State != core.InboxAutoApplied {
		t.Errorf("fake-b's items %+v, want 2.7 and 3, both applied automatically", b)
	}
	m, _ := factsModel(t, e, "swift-3")
	bill := m.Price
	if p := m.Route[0].Vendors[0].Price; p != nil {
		bill = *p
	}
	if bill.Input != 3 {
		t.Errorf("fake-a bills %v, want 3: the dismissed price is not applied", bill.Input)
	}
}

// Under ask, a price a person applied is not asked about again while it is the price applied last. Once a person
// applies another price, the first price coming back asks again, in an item of its own; both applied items stay.
func TestFactsPriceAppliedReturnsAsk(t *testing.T) {
	e := factsEnv(t)
	factsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsFile(t, e, "demo-v4.yaml")
	factsRunOK(t, e)
	first := factsItems(t, e)
	if len(first) != 1 || first[0].State != core.InboxOpen {
		t.Fatalf("items %+v, want one open", first)
	}
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsAt("2.4"))) // Apply price, as the inbox writes it
	factsMove(t, e, first[0].ID, core.InboxOpen, core.InboxApplied)
	factsAgain(t, e, "demo-v4.yaml", 1)

	factsFile(t, e, "demo-v3.yaml") // back to 3: asks, and a person applies it
	factsRunOK(t, e)
	items := factsItems(t, e)
	if len(items) != 2 || items[0].State != core.InboxOpen || items[0].PriceAfter == nil || items[0].PriceAfter.Input != 3 {
		t.Fatalf("items %+v, want an open item for 3 first", items)
	}
	second := items[0]
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsMove(t, e, second.ID, core.InboxOpen, core.InboxApplied)

	factsFile(t, e, "demo-v4.yaml") // 2.4 comes back after 3 was applied
	factsRunOK(t, e)
	factsAgain(t, e, "demo-v4.yaml", 2) // read again: nothing more
	items = factsItems(t, e)
	if len(items) != 3 {
		t.Fatalf("items %+v, want 3: 2.4 again, then the two applied", items)
	}
	again := items[0]
	if again.State != core.InboxOpen || again.ID == first[0].ID || again.PriceBefore == nil || again.PriceBefore.Input != 3 ||
		again.PriceAfter == nil || again.PriceAfter.Input != 2.4 {
		t.Errorf("the returning price's item %+v, want open, 3 -> 2.4, under a key of its own", again)
	}
	for _, it := range items[1:] {
		if it.State != core.InboxApplied || it.ResolvedBy != "ana@example.com" || (it.ID != first[0].ID && it.ID != second.ID) {
			t.Errorf("item %+v, want the earlier items as they were, applied by ana", it)
		}
	}
	if m, _ := factsModel(t, e, "swift-3"); m.Price.Input != 3 {
		t.Errorf("swift-3 bills %v, want 3 until a person applies 2.4", m.Price.Input)
	}
}

func TestPriceUSD(t *testing.T) {
	for v, want := range map[float64]string{2.4: "$2.40", 2: "$2.00", 4.25: "$4.25", 0.075: "$0.075", 1.23456: "$1.2346",
		0.0042: "$0.0042", 0.005: "$0.005", 0: "$0.00", -3: "-$3.00", 0.1113: "$0.1113", 1234.5: "$1,234.50",
		3000: "$3,000.00", 1234567.125: "$1,234,567.125", -1500: "-$1,500.00", 0.0001: "$0.0001"} {
		if got := PriceUSD(v); got != want {
			t.Errorf("PriceUSD(%v) = %q, want %q", v, got, want)
		}
	}
}

// An inbox title's amounts read as the app writes a price at every size: three significant digits under a cent,
// a thousands separator from $1,000, a field's label, and unset on either side of the arrow.
func TestFactsTitleAmount(t *testing.T) {
	for _, c := range []struct {
		change priceTextChange
		want   string
	}{
		{priceTextChange{Field: "cache_read", Before: 0, After: 0.3}, "cache read unset -> $0.30"},
		{priceTextChange{Field: "audio_input", Before: 0.00123456, After: 1234.5}, "audio input $0.00123 -> $1,234.50"},
		{priceTextChange{Field: "input", Before: 0, After: 0.5}, "input $0.00 -> $0.50"}, // input has no unset: 0 is a price
		{priceTextChange{Field: "per_unit", Before: 0.25, After: 0.0042}, "per unit $0.25 -> $0.0042"},
		{priceTextChange{Field: priceTextUnitKind, AfterKind: "image"}, "unit kind none -> image"},
	} {
		if got := factsTitleAmount(c.change); got != c.want {
			t.Errorf("factsTitleAmount(%+v) = %q, want %q", c.change, got, c.want)
		}
	}
}

// The change note's amounts read as the app writes a price: two decimals at least, a thousands separator, a label,
// and unset on either side of the arrow.
func TestFactsAmounts(t *testing.T) {
	got := factsAmounts([]priceTextChange{{Field: "input", Before: 3, After: 2.4}, {Field: "output", Before: 1500, After: 1.2},
		{Field: "cache_read", Before: 0, After: 0.3}, {Field: priceTextUnitKind, AfterKind: "image"}})
	if want := "input $3.00 -> $2.40, output $1,500.00 -> $1.20, cache read unset -> $0.30, unit kind none -> image"; got != want {
		t.Errorf("factsAmounts = %q, want %q", got, want)
	}
}

// A price that rounds up to a thousand takes its separator, as the app's priceUsd does; a price under a cent
// that rounds up to one reads as a cent.
func TestPriceUSDRoundsIntoAThousand(t *testing.T) {
	for v, want := range map[float64]string{999.99999: "$1,000.00", 999999.99999: "$1,000,000.00", 100: "$100.00",
		1000: "$1,000.00", 12345.6789: "$12,345.6789", -0.0042: "-$0.0042", 0.009999: "$0.01"} {
		if got := PriceUSD(v); got != want {
			t.Errorf("PriceUSD(%v) = %q, want %q", v, got, want)
		}
	}
}

// A model write's note writes a price over $1,000 with its separator, and a change of the source alone keeps its
// words; the notice of the same change keeps its shortest amounts, with no separator.
func TestFactsReasonThousands(t *testing.T) {
	var w factsWrite
	w.price("fake-b", "https://example.com/b", core.Price{Output: 1500, Source: "catalog"}, core.Price{Output: 3000, Source: "listing"})
	if got, want := w.reason(), "catalog facts from https://example.com/b: fake-b output $1,500.00 -> $3,000.00, source catalog -> listing"; got != want {
		t.Errorf("reason %q\nwant %q", got, want)
	}
	if got, want := priceTextAmount(priceTextChange{Field: "output", Before: 1500, After: 3000}, true), "output $1500 -> $3000"; got != want {
		t.Errorf("notice amount %q, want %q", got, want)
	}
}

// The catalog's own price.changed notice keeps its shortest amounts and "per million tokens": only the inbox title
// writes prices as the app does.
func TestPriceNoticeKeepsItsFormat(t *testing.T) {
	data := `{"model":"small-1","catalog":"acme/small-1","changes":[` +
		`{"where":"model","field":"input","before":3,"after":2.4},{"where":"model","field":"cache_read","before":0.5,"after":0},` +
		`{"where":"fake-a","field":"per_unit","before":0.01,"after":0.02}],"predicted":{}}`
	got := priceTextRender(core.Notice{Type: "price.changed", Subject: "model:small-1", Data: []byte(data)})
	for _, want := range []string{
		"small-1's catalog prices changed (acme/small-1).\n",
		"\nPrice per million tokens: input $3 -> $2.4, cache read $0.5 -> unset.\n",
		"\nPrice per unit on fake-a: $0.01 -> $0.02.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notice text %q\nwant it to hold %q", got, want)
		}
	}
	if strings.Contains(got, "1M tokens") || strings.Contains(got, "$2.40") {
		t.Errorf("notice text %q took the inbox title's format", got)
	}
}
