// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// newModelsLater is the time of the second vendors run in these tests.
var newModelsLater = now.Add(time.Hour)

// newModelsList stores what vendor lists at at: id to identity.
func newModelsList(t *testing.T, e *dbEnv, at time.Time, vendor string, ids map[string]string) {
	t.Helper()
	var ls []core.Listing
	for id, identity := range ids {
		ls = append(ls, core.Listing{VendorModel: id, ModelID: identity, MatchedBy: "offer"})
	}
	if _, err := e.st.PutListings(context.Background(), "demo", vendor, ls, at); err != nil {
		t.Fatal(err)
	}
}

// newModelsRun runs the step as after a vendors run of demo started at at, and answers the stored new_model items, by key.
func newModelsRun(t *testing.T, e *dbEnv, at time.Time) map[string]core.InboxItem {
	t.Helper()
	ctx := context.Background()
	rr := &RunResult{Run: core.CatalogRun{Source: "vendors", Project: "demo", StartedAt: at, Status: "ok"}}
	if err := upstreamModels(ctx, e.s, "demo", rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	items, err := e.st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Kinds: []string{core.InboxNewModel}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.InboxItem{}
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

// newModelsEnv is project demo with fake-a (catalog provider demo-a) and fake-b (demo-b, with fakeB as its upstream
// rules, "" for none), the settings' catalog block ("" for none), identity acme/large-1 offered at demo-b as large-1
// at 2 and 8, model small-1 sending small-1-1017 at fake-b and model embed-1 sending embed-1-v2 there. fake-b's first
// list, at now, holds small-1-1017; the step after it stores nothing, since fake-b had no list before.
func newModelsEnv(t *testing.T, catalog, fakeB string) *dbEnv {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/large-1", "acme/large", "2026-11-01", "ga")},
		[]core.Offer{retireOffer("demo-b", "large-1", "acme/large-1", "")})
	b := `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-b","list":"off"}`
	if fakeB != "" {
		b += `,"upstream":` + fakeB
	}
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off"}}`},
		{core.KindVendor, "fake-b", b + `}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1-1017"}]}]}`},
		{core.KindModel, "embed-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"embed-1-v2"}]}]}`},
	} {
		retirePut(t, e, o.kind, o.name, o.spec)
	}
	if catalog != "" {
		retirePut(t, e, core.KindSettings, "project", `{"catalog":`+catalog+`}`)
	}
	newModelsList(t, e, now, "fake-b", map[string]string{"small-1-1017": ""})
	if items := newModelsRun(t, e, now); len(items) != 0 {
		t.Fatalf("a vendor's first list stored %v", slices.Sorted(maps.Keys(items)))
	}
	return e
}

func TestUpstreamModelsAsk(t *testing.T) {
	e := newModelsEnv(t, "", "")
	// fake-b lists one more id; fake-a lists for the first time, so nothing of fake-a's is new.
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "large-1": "acme/large-1"})
	newModelsList(t, e, newModelsLater, "fake-a", map[string]string{"other-1": ""})
	items := newModelsRun(t, e, newModelsLater)
	if got := slices.Sorted(maps.Keys(items)); !slices.Equal(got, []string{"new_model:fake-b/large-1"}) {
		t.Fatalf("items %v", got)
	}
	it := items["new_model:fake-b/large-1"]
	if it.State != core.InboxOpen || it.Group != "vendors" || it.Title != "fake-b lists large-1, a model this project does not use yet." ||
		it.Subject != (core.InboxRef{Kind: "vendor", Name: "fake-b"}) || len(it.Touches) != 0 ||
		!slices.Equal(it.Actions, []string{core.InboxActAddModel, core.InboxActDismiss}) || it.Vendor != "fake-b" ||
		it.VendorModel != "large-1" || it.PriceConfirmed == nil || !*it.PriceConfirmed || it.NewModel != "" || it.Model != "" {
		t.Errorf("item %+v", it)
	}
	if _, err := e.st.GetObject(context.Background(), "demo", core.KindModel, "large-1"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("ask wrote model large-1: %v", err)
	}
	// The same run again, and a server source run (no project), store nothing more.
	if again := newModelsRun(t, e, newModelsLater); len(again) != 1 {
		t.Errorf("a second run: %v", slices.Sorted(maps.Keys(again)))
	}
	if err := upstreamModels(context.Background(), e.s, "demo", &RunResult{Run: core.CatalogRun{Source: "demo", StartedAt: now}}, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if again := newModelsRun(t, e, newModelsLater.Add(time.Hour)); len(again) != 1 {
		t.Errorf("after a later run with nothing new: %v", slices.Sorted(maps.Keys(again)))
	}
}

func TestUpstreamModelsAuto(t *testing.T) {
	e := newModelsEnv(t, "", `{"new_model":"auto"}`)
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "large-1": "acme/large-1"})
	items := newModelsRun(t, e, newModelsLater)
	it, ok := items["new_model:fake-b/large-1"]
	if !ok || len(items) != 1 || it.State != core.InboxAutoApplied || it.NewModel != "large-1" || len(it.ChangeIDs) != 1 ||
		!slices.Equal(it.Actions, []string{core.InboxActUndo}) {
		t.Fatalf("items %+v", items)
	}
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	m, ok := snap.Models["large-1"]
	if !ok || m.Catalog != "acme/large-1" || !slices.Equal(m.Types, []core.OperationType{core.TypeChat}) || len(m.Route) != 1 ||
		m.Route[0].Vendors[0].Vendor != "fake-b" || m.Route[0].Vendors[0].VendorModel != "large-1" || m.Price.Input != 2 || m.Price.Source != "catalog" {
		t.Errorf("large-1: %+v", m)
	}
	changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "large-1", 0, 10)
	if err != nil || len(changes) != 1 || changes[0].Actor != "catalog" || changes[0].ActorKind != "system" || changes[0].Reason != "add large-1 from fake-b" {
		t.Errorf("changes %+v %v", changes, err)
	}
}

func TestUpstreamModelsIgnore(t *testing.T) {
	e := newModelsEnv(t, `{"upstream":{"new_model":"ignore"}}`, "")
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "large-1": "acme/large-1"})
	if items := newModelsRun(t, e, newModelsLater); len(items) != 0 {
		t.Errorf("ignore stored %v", slices.Sorted(maps.Keys(items)))
	}
}

func TestUpstreamModelsSkips(t *testing.T) {
	e := newModelsEnv(t, "", "")
	// small-1-1214 has a newer-version item already; embed-1-v2 is new to the list, but model embed-1 already sends it there.
	if _, _, err := e.st.AddInboxItem(context.Background(), "demo", core.InboxItem{ID: "new_version:fake-b/small-1-1214:small-1",
		Kind: core.InboxNewVersion, Title: "fake-b lists small-1-1214, a newer version of small-1.", Vendor: "fake-b", Model: "small-1",
		VendorModel: "small-1-1214"}); err != nil {
		t.Fatal(err)
	}
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "small-1-1214": "", "embed-1-v2": "", "large-1": "acme/large-1"})
	if got := slices.Sorted(maps.Keys(newModelsRun(t, e, newModelsLater))); !slices.Equal(got, []string{"new_model:fake-b/large-1"}) {
		t.Errorf("items %v, want only large-1", got)
	}
}

// Rule auto whose build fails (large-1 and large-1-fake-b are both taken) stores the item open with the ask actions,
// no price_confirmed, and writes nothing.
func TestUpstreamModelsAutoBuildFails(t *testing.T) {
	e := newModelsEnv(t, "", `{"new_model":"auto"}`)
	retirePut(t, e, core.KindModel, "large-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-x"}]}]}`)
	retirePut(t, e, core.KindModel, "large-1-fake-b", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-y"}]}]}`)
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "large-1": "acme/large-1"})
	items := newModelsRun(t, e, newModelsLater)
	it, ok := items["new_model:fake-b/large-1"]
	if !ok || len(items) != 1 || it.State != core.InboxOpen || it.NewModel != "" || len(it.ChangeIDs) != 0 || it.PriceConfirmed != nil ||
		!slices.Equal(it.Actions, []string{core.InboxActAddModel, core.InboxActDismiss}) {
		t.Fatalf("items %+v", items)
	}
	for _, name := range []string{"large-1", "large-1-fake-b"} {
		if changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, name, 0, 10); err != nil || len(changes) != 1 {
			t.Errorf("%s changes %+v %v, want only the test's own", name, changes, err)
		}
	}
}

// Two new ids that make one name in one auto run: the second sees the model the first added, and takes
// <name>-<vendor>.
func TestUpstreamModelsAutoSameName(t *testing.T) {
	e := newModelsEnv(t, "", `{"new_model":"auto"}`)
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "LARGE-1": "acme/large-1", "large-1": "acme/large-1"})
	items := newModelsRun(t, e, newModelsLater)
	for id, name := range map[string]string{"LARGE-1": "large-1", "large-1": "large-1-fake-b"} {
		if it := items["new_model:fake-b/"+id]; it.State != core.InboxAutoApplied || it.NewModel != name {
			t.Errorf("%s: %+v, want %s added", id, it, name)
		}
	}
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := routedAt(snap, "fake-b", "LARGE-1"); got != "large-1" {
		t.Errorf("LARGE-1 is sent by %q", got)
	}
	if got := routedAt(snap, "fake-b", "large-1"); got != "large-1-fake-b" {
		t.Errorf("large-1 is sent by %q", got)
	}
}

// The vendor's own rule wins over the project's: ask on fake-b beats ignore on the project.
func TestUpstreamModelsVendorRuleWins(t *testing.T) {
	e := newModelsEnv(t, `{"upstream":{"new_model":"ignore"}}`, `{"new_model":"ask"}`)
	newModelsList(t, e, newModelsLater, "fake-b", map[string]string{"small-1-1017": "", "large-1": "acme/large-1"})
	if got := slices.Sorted(maps.Keys(newModelsRun(t, e, newModelsLater))); !slices.Equal(got, []string{"new_model:fake-b/large-1"}) {
		t.Errorf("items %v", got)
	}
}

// An id the vendor listed before, that went gone and is listed again, is not new: it opens nothing.
func TestUpstreamModelsBackIsNotNew(t *testing.T) {
	e := newModelsEnv(t, "", "")
	newModelsList(t, e, now, "fake-b", map[string]string{"small-1-1017": "", "old-1": ""})
	old := func() core.Listing {
		t.Helper()
		ls, err := e.st.ListListings(context.Background(), "demo", "fake-b")
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ls {
			if l.VendorModel == "old-1" {
				return l
			}
		}
		t.Fatal("no listing of old-1")
		return core.Listing{}
	}
	for i, ids := range []map[string]string{{"small-1-1017": ""}, {"small-1-1017": ""}, {"small-1-1017": "", "old-1": ""}} {
		at := now.Add(time.Duration(i+1) * time.Hour)
		newModelsList(t, e, at, "fake-b", ids)
		if items := newModelsRun(t, e, at); len(items) != 0 {
			t.Fatalf("list %d stored %v", i+1, slices.Sorted(maps.Keys(items)))
		}
		if l := old(); i == 1 && l.GoneSince.IsZero() {
			t.Fatalf("old-1 after two lists that left it out: %+v, want gone", l)
		}
	}
	if l := old(); !l.GoneSince.IsZero() || !l.FirstSeen.Equal(now) {
		t.Errorf("old-1 %+v, want back and first seen at now", l)
	}
}
