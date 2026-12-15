// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestVersionStamp(t *testing.T) {
	for _, c := range []struct {
		id, stem, form string
		n              uint64
		ok             bool
	}{
		{"small-1-1017", "small-1", "d4", 1017, true},
		{"Small.1-1214", "small-1", "d4", 1214, true},
		{"small-1-20261214", "small-1", "d8", 20261214, true},
		{"small-1-2026-12-14", "small-1", "date", 20261214, true},
		{"embed-1-001", "embed-1", "d3", 1, true},
		{"embed-1-v10", "embed-1", "v", 10, true},
		{"large-1", "", "", 0, false},
	} {
		stem, form, n, ok := versionStamp(c.id)
		if stem != c.stem || form != c.form || n != c.n || ok != c.ok {
			t.Errorf("versionStamp(%q) = %q %q %d %v, want %q %q %d %v", c.id, stem, form, n, ok, c.stem, c.form, c.n, c.ok)
		}
	}
}

func TestNewestByStamp(t *testing.T) {
	for _, c := range []struct {
		id   string
		ids  []string
		want string
	}{
		{"small-1-1017", []string{"small-1-1017", "small-1-1101", "small-1-1214", "small-1-20261214", "small-2-1300"}, "small-1-1214"},
		{"embed-1-v2", []string{"embed-1-v10", "embed-1-v3"}, "embed-1-v10"},
		{"small-1-1214", []string{"small-1-1017"}, ""},     // a smaller stamp is older
		{"small-1-1017", []string{"small-1-20261214"}, ""}, // another stamp form is not compared
		{"large-1", []string{"large-1-1214"}, ""},          // no stamp, no guess
		{"small-1-2026-10-17", []string{"small-1-2026-12-14"}, "small-1-2026-12-14"},
	} {
		got, ok := newestByStamp(c.id, c.ids)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("newestByStamp(%q) = %q %v, want %q", c.id, got, ok, c.want)
		}
	}
}

// versionsSpec is a chat model priced 2 and 8 whose route sends, tier by tier, each vendor=id.
func versionsSpec(entries ...string) string {
	var tiers []string
	for _, e := range entries {
		vendor, id, _ := strings.Cut(e, "=")
		tiers = append(tiers, fmt.Sprintf(`{"vendors":[{"vendor":%q,"vendor_model":%q}]}`, vendor, id))
	}
	return `{"types":["chat"],"price":{"input":2,"output":8},"route":[` + strings.Join(tiers, ",") + `]}`
}

// versionsEnv is project demo with fake-a (catalog provider demo-a) and fake-b (demo-b), the settings' catalog block
// ("" for none), and these models, all in use but idle-1 and taken-2:
//
//	small-1  fake-a then fake-b, both small-1-1017, family small  operation support.reply
//	large-1  fake-a large-1, whose demo-a offer names the successor acme/large-2  group support
//	old-1    fake-a old-1-1214                                      operation support.classify
//	form-1   fake-a form-1-1017                                     the project's default model
//	taken-1  fake-a taken-1-1017                                    override pin-acme
//	idle-1   fake-a idle-1-1017                                     nothing
//	taken-2  fake-a taken-1-1214                                    nothing
//
// fake-a lists each id above, and small-1-1214, large-2 (acme/large-2, offered at 3 and 12), old-1-1017,
// form-1-20261214 and idle-1-1214; fake-b lists small-1-1017 and small-1-1214.
func versionsEnv(t *testing.T, catalog string) *dbEnv {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	succeeded := retireOffer("demo-a", "large-1", "acme/large-1", "")
	succeeded.Successor = "acme/large-2"
	successor := retireOffer("demo-a", "large-2", "acme/large-2", "")
	successor.Price.Input, successor.Price.Output = 3, 12
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/large-1", "acme/large", "2026-06-01", "ga"),
		retireIdentity("acme/large-2", "acme/large", "2026-11-01", "ga")}, []core.Offer{succeeded, successor})
	settings := `{"defaults":{"model":"form-1"}}`
	if catalog != "" {
		settings = `{"defaults":{"model":"form-1"},"catalog":` + catalog + `}`
	}
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off"}}`},
		{core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-b","list":"off"}}`},
		{core.KindModel, "small-1", `{"family":"small","aliases":["small"],"types":["chat"],"price":{"input":1,"output":4},
			"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-1017"}]},
				{"vendors":[{"vendor":"fake-b","vendor_model":"small-1-1017","price":{"input":2,"output":5}}]}]}`},
		{core.KindModel, "large-1", versionsSpec("fake-a=large-1")},
		{core.KindModel, "old-1", versionsSpec("fake-a=old-1-1214")},
		{core.KindModel, "form-1", versionsSpec("fake-a=form-1-1017")},
		{core.KindModel, "taken-1", versionsSpec("fake-a=taken-1-1017")},
		{core.KindModel, "idle-1", versionsSpec("fake-a=idle-1-1017")},
		{core.KindModel, "taken-2", versionsSpec("fake-a=taken-1-1214")},
		{core.KindGroup, "support", `{"settings":{"model":"large-1"}}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
		{core.KindOperation, "support.classify", `{"group":"support","type":"chat","settings":{"model":"old-1"}}`},
		{core.KindOverride, "pin-acme", `{"tenant":"acme","settings":{"model":"taken-1"}}`},
		{core.KindSettings, "project", settings},
	} {
		retirePut(t, e, o.kind, o.name, o.spec)
	}
	retireListings(t, e, "fake-a", map[string]string{"small-1-1017": "", "small-1-1214": "", "large-1": "acme/large-1",
		"large-2": "acme/large-2", "old-1-1214": "", "old-1-1017": "", "form-1-1017": "", "form-1-20261214": "",
		"taken-1-1017": "", "taken-1-1214": "", "idle-1-1017": "", "idle-1-1214": ""})
	retireListings(t, e, "fake-b", map[string]string{"small-1-1017": "", "small-1-1214": ""})
	return e
}

// versionsRun runs the step for project demo and answers the stored new_version items, by key.
func versionsRun(t *testing.T, e *dbEnv) map[string]core.InboxItem {
	t.Helper()
	ctx := context.Background()
	if err := upstreamVersions(ctx, e.s, "demo", &RunResult{}, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	items, err := e.st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Kinds: []string{core.InboxNewVersion}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.InboxItem{}
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

// versionsKeys is the keys of items, sorted.
func versionsKeys(items map[string]core.InboxItem) []string { return slices.Sorted(maps.Keys(items)) }

func TestUpstreamVersionsAsk(t *testing.T) {
	e := versionsEnv(t, "")
	items := versionsRun(t, e)
	want := []string{"new_version:fake-a/large-2:large-1", "new_version:fake-a/small-1-1214:small-1", "new_version:fake-b/small-1-1214:small-1"}
	if got := versionsKeys(items); !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	ask := []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss}
	it := items["new_version:fake-a/large-2:large-1"] // the catalog's successor: not a guess, priced by the catalog
	if it.State != core.InboxOpen || it.Group != "models" || it.Guess || !slices.Equal(it.Actions, ask) ||
		it.Title != "fake-a lists large-2, a newer version of large-1." || it.Subject != (core.InboxRef{Kind: "model", Name: "large-1"}) ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "group", Name: "support"}}) || it.Vendor != "fake-a" || it.Model != "large-1" ||
		it.VendorModel != "large-2" || it.PriceConfirmed == nil || !*it.PriceConfirmed || it.NewModel != "" {
		t.Errorf("successor item: %+v", it)
	}
	it = items["new_version:fake-a/small-1-1214:small-1"] // a guess from the name, its price copied from small-1
	if !it.Guess || it.Title != "fake-a lists small-1-1214, which looks like a newer version of small-1 (a guess from its name)." ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}}) || it.PriceConfirmed == nil || *it.PriceConfirmed {
		t.Errorf("guess item: %+v", it)
	}

	// Asking wrote no model and moved nothing; a second run stores nothing more.
	ctx := context.Background()
	for _, name := range []string{"large-2", "small-1-1214"} {
		if _, err := e.st.GetObject(ctx, "demo", core.KindModel, name); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("ask wrote model %s: %v", name, err)
		}
	}
	if again := versionsRun(t, e); len(again) != 3 {
		t.Errorf("a second run: %v", versionsKeys(again))
	}

	// A dismissed item stays dismissed.
	if _, err := e.st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{"new_version:fake-a/large-2:large-1"},
		To: core.InboxDismissed, By: "ana@example.com"}); err != nil {
		t.Fatal(err)
	}
	if again := versionsRun(t, e); again["new_version:fake-a/large-2:large-1"].State != core.InboxDismissed {
		t.Errorf("a dismissed item reopened: %+v", again["new_version:fake-a/large-2:large-1"])
	}
}

func TestUpstreamVersionsAuto(t *testing.T) {
	e := versionsEnv(t, `{"upstream":{"new_version":"auto"}}`)
	items := versionsRun(t, e)
	// fake-b's small-1-1214 is skipped: the model added for fake-a's already sends it at fake-b.
	want := []string{"new_version:fake-a/large-2:large-1", "new_version:fake-a/small-1-1214:small-1"}
	if got := versionsKeys(items); !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	for _, it := range items {
		if it.State != core.InboxAutoApplied || len(it.ChangeIDs) != 1 || it.NewModel != it.VendorModel ||
			!slices.Equal(it.Actions, []string{core.InboxActReviewSwitch, core.InboxActUndo}) {
			t.Errorf("auto item: %+v", it)
		}
	}
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	small, ok := snap.Models["small-1-1214"]
	if !ok || small.Family != "" || small.Aliases != nil || len(small.Route) != 2 ||
		small.Route[0].Vendors[0].VendorModel != "small-1-1214" || small.Route[1].Vendors[0].Vendor != "fake-b" {
		t.Errorf("small-1-1214: %+v", small)
	}
	if large, ok := snap.Models["large-2"]; !ok || large.Catalog != "acme/large-2" || large.Price.Input != 3 || large.Price.Source != "catalog" {
		t.Errorf("large-2: %+v", large)
	}
	// Nothing moved.
	if snap.Operations["support.reply"].Settings.Model != "small-1" || snap.Groups["support"].Settings.Model != "large-1" ||
		snap.Settings.Defaults.Model != "form-1" {
		t.Errorf("an operation, group or the defaults moved")
	}
	// The change is bobr's own, with the title as its note.
	changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "small-1-1214", 0, 10)
	if err != nil || len(changes) != 1 || changes[0].Actor != "catalog" || changes[0].ActorKind != "system" ||
		changes[0].Reason != "fake-a lists small-1-1214, which looks like a newer version of small-1 (a guess from its name)" {
		t.Errorf("changes %+v %v", changes, err)
	}
	if again := versionsRun(t, e); len(again) != 2 {
		t.Errorf("a second run: %v", versionsKeys(again))
	}
}

// The vendor's own word wins over a guess from the name, and the catalog's word reaches the id a vendor lists for
// the successor under a name of its own.
func TestUpstreamVersionsNamedSuccessor(t *testing.T) {
	e := versionsEnv(t, "")
	ctx := context.Background()
	named := retireOffer("demo-b", "large-1", "acme/large-1", "")
	named.Successor = "acme/large-2"
	retireBatch(t, e, nil, []core.Offer{named, retireOffer("demo-b", "large-2", "acme/large-2", "")})
	retirePut(t, e, core.KindModel, "large-1", versionsSpec("fake-a=large-1", "fake-b=acme-large-1"))
	retireListings(t, e, "fake-b", map[string]string{"small-1-1017": "", "small-1-1214": "", "acme-large-1": "acme/large-1",
		"acme-large-2": "acme/large-2"})
	listed, err := e.st.ListListings(ctx, "demo", "fake-a")
	if err != nil {
		t.Fatal(err)
	}
	for i := range listed {
		if listed[i].VendorModel == "small-1-1017" {
			listed[i].Facts = json.RawMessage(`{"successor":"small-2"}`)
		}
	}
	if _, err := e.st.PutListings(ctx, "demo", "fake-a", append(listed, core.Listing{VendorModel: "small-2"}), now); err != nil {
		t.Fatal(err)
	}

	items := versionsRun(t, e)
	want := []string{"new_version:fake-a/large-2:large-1", "new_version:fake-a/small-2:small-1",
		"new_version:fake-b/acme-large-2:large-1", "new_version:fake-b/small-1-1214:small-1"}
	if got := versionsKeys(items); !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if it := items["new_version:fake-a/small-2:small-1"]; it.Guess || it.Title != "fake-a lists small-2, a newer version of small-1." {
		t.Errorf("the vendor's successor: %+v", it)
	}
	if it := items["new_version:fake-b/acme-large-2:large-1"]; it.Guess || it.VendorModel != "acme-large-2" {
		t.Errorf("the catalog's successor at fake-b: %+v", it)
	}
}

// A vendor bound to no catalog still has its own word: its listing of next-1-1017 names next-2 the successor, so
// next-1-1214 is not offered, and rule auto adds next-2 with the price copied from next-1, not confirmed.
func TestUpstreamVersionsUnboundVendor(t *testing.T) {
	e := versionsEnv(t, `{"upstream":{"new_version":"auto"}}`)
	retirePut(t, e, core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	retirePut(t, e, core.KindModel, "next-1", versionsSpec("fake-c=next-1-1017"))
	retirePut(t, e, core.KindOverride, "pin-nimbus", `{"tenant":"nimbus","settings":{"model":"next-1"}}`)
	if _, err := e.st.PutListings(context.Background(), "demo", "fake-c", []core.Listing{
		{VendorModel: "next-1-1017", Facts: json.RawMessage(`{"successor":"next-2"}`)}, {VendorModel: "next-2"}, {VendorModel: "next-1-1214"},
	}, now); err != nil {
		t.Fatal(err)
	}
	items := versionsRun(t, e)
	if it := items["new_version:fake-c/next-2:next-1"]; it.State != core.InboxAutoApplied || it.Guess || it.NewModel != "next-2" ||
		it.Title != "fake-c lists next-2, a newer version of next-1." || it.PriceConfirmed == nil || *it.PriceConfirmed ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "override", Name: "pin-nimbus"}}) {
		t.Errorf("the vendor's successor: %+v", it)
	}
	if it, ok := items["new_version:fake-c/next-1-1214:next-1"]; ok {
		t.Errorf("a guess beat the vendor's word: %+v", it)
	}
}

// When rule auto cannot build the newer version, the item waits for a person, with the ask actions.
func TestUpstreamVersionsAutoFallsBackToAsk(t *testing.T) {
	e := versionsEnv(t, `{"upstream":{"new_version":"auto"}}`)
	retirePut(t, e, core.KindModel, "large-2", versionsSpec("fake-b=large-2-old"))
	retirePut(t, e, core.KindModel, "large-2-fake-a", versionsSpec("fake-b=large-2-older"))
	it := versionsRun(t, e)["new_version:fake-a/large-2:large-1"]
	if it.State != core.InboxOpen || it.NewModel != "" || it.ChangeIDs != nil || it.PriceConfirmed != nil ||
		!slices.Equal(it.Actions, []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss}) {
		t.Errorf("item %+v, want open with the ask actions", it)
	}
}

func TestUpstreamVersionsIgnore(t *testing.T) {
	if items := versionsRun(t, versionsEnv(t, `{"upstream":{"new_version":"ignore"}}`)); len(items) != 0 {
		t.Errorf("ignore stored %v", versionsKeys(items))
	}
	// A vendor's own rule wins over the project's: fake-b ignores, fake-a asks.
	e := versionsEnv(t, "")
	retirePut(t, e, core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",
		"catalog":{"provider":"demo-b","list":"off"},"upstream":{"new_version":"ignore"}}`)
	want := []string{"new_version:fake-a/large-2:large-1", "new_version:fake-a/small-1-1214:small-1"}
	if got := versionsKeys(versionsRun(t, e)); !slices.Equal(got, want) {
		t.Errorf("fake-b ignores: %v, want %v", got, want)
	}
}

// An undone add is never redone, by its own key or by another vendor's: small-1 sends small-1-1017 at fake-a and
// fake-b, both list small-1-1214, and the model added for fake-a's entry also sent it at fake-b. Once a person
// undoes that add, or deletes the model by hand, fake-b's entry adds nothing and opens nothing.
func TestUpstreamVersionsUndoneNeverRedone(t *testing.T) {
	for _, undo := range []bool{true, false} {
		e := versionsEnv(t, `{"upstream":{"new_version":"auto"}}`)
		key := "new_version:fake-a/small-1-1214:small-1"
		if it := versionsRun(t, e)[key]; it.State != core.InboxAutoApplied || it.NewModel != "small-1-1214" {
			t.Fatalf("item %+v, want auto_applied with new model small-1-1214", it)
		}
		ctx := context.Background()
		if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: "small-1-1214", Delete: true,
			Reason: "not now", Actor: "ana@example.com", ActorKind: "user"}); err != nil {
			t.Fatal(err)
		}
		if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
			t.Fatal(err)
		}
		want := core.InboxAutoApplied
		if undo {
			want = core.InboxUndone
			if _, err := e.st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{key}, To: core.InboxUndone,
				By: "ana@example.com"}); err != nil {
				t.Fatal(err)
			}
		}

		items := versionsRun(t, e)
		if it := items[key]; it.State != want {
			t.Errorf("undo %v: fake-a's item %+v, want %s", undo, it, want)
		}
		if it, ok := items["new_version:fake-b/small-1-1214:small-1"]; ok {
			t.Errorf("undo %v: fake-b's entry stored %+v after a person removed the model", undo, it)
		}
		snap, err := e.s.registry.Snapshot("demo")
		if err != nil {
			t.Fatal(err)
		}
		if name := routedAt(snap, "fake-a", "small-1-1214") + routedAt(snap, "fake-b", "small-1-1214"); name != "" {
			t.Errorf("undo %v: model %s sends small-1-1214 again after a person removed it", undo, name)
		}
	}
}

// Rule auto adds a newer version of a model named only by a variant and an override, by a family, or by the project's
// defaults, lists what names it as touched, and moves none of them. The step runs between plan and review.opened.
func TestUpstreamVersionsMovesNothing(t *testing.T) {
	var order []string
	for _, st := range afterRuns {
		order = append(order, fmt.Sprintf("%d %s", st.order, st.name))
	}
	if i := slices.Index(order, "20 upstream.versions"); i < 0 || !slices.Contains(order[:i], "10 plan") ||
		!slices.Contains(order[i+1:], "90 review.opened") {
		t.Errorf("after-run steps %v: want upstream.versions at 20, after plan and before review.opened", order)
	}

	e := versionsEnv(t, `{"upstream":{"new_version":"auto"}}`)
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindModel, "mid-1", versionsSpec("fake-a=mid-1-1017")},
		{core.KindModel, "fam-1", versionsSpec("fake-a=fam-1-v2")},
		{core.KindOperation, "support.draft", `{"group":"support","type":"chat",
			"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"mid-1"}}]}`},
		{core.KindOverride, "pin-nimbus", `{"tenant":"nimbus","settings":{"model":"mid-1"}}`},
		{core.KindFamily, "fam", `{"catalog_family":"acme/fam","current":"fam-1"}`},
	} {
		retirePut(t, e, o.kind, o.name, o.spec)
	}
	retireListings(t, e, "fake-a", map[string]string{"small-1-1017": "", "small-1-1214": "", "large-1": "acme/large-1",
		"large-2": "acme/large-2", "old-1-1214": "", "old-1-1017": "", "form-1-1017": "", "form-1-1101": "",
		"taken-1-1017": "", "taken-1-1214": "", "idle-1-1017": "", "idle-1-1214": "",
		"mid-1-1017": "", "mid-1-1214": "", "fam-1-v2": "", "fam-1-v10": ""})

	items := versionsRun(t, e)
	for key, touches := range map[string][]core.InboxRef{
		"new_version:fake-a/mid-1-1214:mid-1":   {{Kind: "variant", Name: "support.draft/b"}, {Kind: "override", Name: "pin-nimbus"}},
		"new_version:fake-a/fam-1-v10:fam-1":    {{Kind: "family", Name: "fam"}},
		"new_version:fake-a/form-1-1101:form-1": {{Kind: "settings", Name: "project"}},
	} {
		if it := items[key]; it.State != core.InboxAutoApplied || it.NewModel != it.VendorModel || !slices.Equal(it.Touches, touches) {
			t.Errorf("%s: %+v, want auto_applied touching %v", key, it, touches)
		}
	}
	snap, err := e.s.registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mid-1-1214", "fam-1-v10", "form-1-1101"} {
		if m, ok := snap.Models[name]; !ok || m.Family != "" {
			t.Errorf("model %s: %+v %v, want added with no family", name, m, ok)
		}
	}
	overrides, err := retiringOverrides(context.Background(), e.st, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if v := snap.Operations["support.draft"].Variants; len(v) != 2 || v[1].Settings.Model != "mid-1" ||
		overrides["pin-nimbus"].Settings.Model != "mid-1" || snap.Families["fam"].Current != "fam-1" ||
		snap.Settings.Defaults.Model != "form-1" {
		t.Errorf("a variant, override, family or the defaults moved: %+v %+v %+v %q", snap.Operations["support.draft"].Variants,
			overrides["pin-nimbus"], snap.Families["fam"], snap.Settings.Defaults.Model)
	}
}
