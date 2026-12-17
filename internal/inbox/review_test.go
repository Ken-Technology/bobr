// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestReviewItem(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		kind, subject, details string
		title                  string
		subject2               core.InboxRef
	}{
		{"unmatched", "fake-a/small-1-1214", `{"vendor":"fake-a","id":"small-1-1214","reason":"no catalog model has this id"}`,
			"fake-a lists small-1-1214, and no catalog model matches it.", core.InboxRef{Kind: "vendor", Name: "fake-a"}},
		{"conflict", "offer:openrouter/small-1", `{"kept":"acme/small-1","kept_by":"source","refused":"nimbus/small-1","refused_by":"name"}`,
			"Two sources link openrouter/small-1 to different catalog models: bobr kept acme/small-1 and set nimbus/small-1 aside.",
			core.InboxRef{Kind: "model", Name: "acme/small-1"}},
		{"tie", "family:small:acme/small-1-1214", `{"family":"small","current":"small-1","model":"acme/small-1-1214","reason":"x","release_date":"2026-12-14"}`,
			"Family small waits for a person: acme/small-1-1214 came out the same day as another version.", core.InboxRef{Kind: "family", Name: "small"}},
		{"hold", "family:small:acme/small-1-1214", `{"family":"small","current":"small-1","model":"acme/small-1-1214","reason":"acme/small-1-1214 lacks tools, which small-1 has"}`,
			"Family small will not move to acme/small-1-1214 on its own: acme/small-1-1214 lacks tools, which small-1 has.", core.InboxRef{Kind: "family", Name: "small"}},
		{"probe", "family:small:acme/small-1-1214", `{"family":"small","model":"small-1-1214","identity":"acme/small-1-1214","vendor":"fake-a","reason":"three probes in a row failed"}`,
			"Family small will not move to acme/small-1-1214: its test calls on fake-a keep failing.", core.InboxRef{Kind: "family", Name: "small"}},
		{"guard", "openrouter:churn", `{"run_id":7,"source":"openrouter","guard":"churn","text":"the run would create 90 models, more than 50 in one run of a public source"}`,
			"The catalog source openrouter needs a check: the run would create 90 models, more than 50 in one run of a public source.",
			core.InboxRef{Kind: "source", Name: "openrouter"}},
		{"guard", "demo:offer:fake-a/swift-3 price.input",
			`{"run_id":7,"source":"demo","guard":"price","text":"offer fake-a/swift-3 price.input would change from 3 to 3000: more than 3x, and outside 0.001 to 1000 USD per million tokens"}`,
			"The catalog source demo needs a check: offer fake-a/swift-3 input price would change from $3.00 to $3,000.00: more than 3x, and outside 0.001 to 1000 USD per million tokens.",
			core.InboxRef{Kind: "source", Name: "demo"}},
		{"guard", "demo:offer:fake-b/swift-2 price.cache_read",
			`{"source":"demo","guard":"price","text":"offer fake-b/swift-2 price.cache_read would be 0.0001: outside 0.001 to 1000 USD per million tokens"}`,
			"The catalog source demo needs a check: offer fake-b/swift-2 cache read price would be $0.0001: outside 0.001 to 1000 USD per million tokens.",
			core.InboxRef{Kind: "source", Name: "demo"}},
		{"guard", "demo:offer:fake-a/swift-3 price",
			`{"run_id":7,"source":"demo","guard":"price","text":"offer fake-a/swift-3 price.input would change from 3 to 30: more than 3x","scope":"price","offer":"fake-a/swift-3"}`,
			"The catalog source demo held a price: offer fake-a/swift-3 input price would change from $3.00 to $30.00: more than 3x. " +
				"The catalog keeps the stored price until an admin accepts the new one.",
			core.InboxRef{Kind: "source", Name: "demo"}},
		{"hold", "family:small:x", `{}`,
			"The catalog review queue has a hold item about family:small:x.", core.InboxRef{Kind: "source", Name: "catalog"}},
	} {
		it := reviewItem(core.ReviewItem{ID: 12, Kind: c.kind, Subject: c.subject, Details: []byte(c.details), OpenedAt: at})
		if it.Title != c.title || it.Subject != c.subject2 {
			t.Errorf("%s: %q %+v\nwant %q %+v", c.kind, it.Title, it.Subject, c.title, c.subject2)
		}
		if it.ID != "catalog_review:12" || it.Kind != core.InboxCatalogReview || !it.CreatedAt.Equal(at) ||
			len(it.Actions) != 2 || it.Actions[0] != core.InboxActOpen || it.Actions[1] != core.InboxActDismiss {
			t.Errorf("%s: %+v", c.kind, it)
		}
	}
}

// guardText says a price guard's prices in dollars and its price class in words; any other text stays as it is.
func TestGuardText(t *testing.T) {
	for in, want := range map[string]string{
		"offer fake-a/swift-3 price.output would change from 15 to 2":                     "offer fake-a/swift-3 output price would change from $15.00 to $2.00",
		"offer fake-a/swift-3 price.input would change from x to 2: why":                  "offer fake-a/swift-3 input price would change from x to $2.00: why",
		"offer fake-a/swift-3 price.input would change from NaN to 2":                     "offer fake-a/swift-3 input price would change from NaN to $2.00",
		"the source shrank from 4 to 2 models, below 80% of its last run":                 "the source shrank from 4 to 2 models, below 80% of its last run",
		"offer fake-a/swift-3 price.input would change from 0.1113 to 3000: more than 3x": "offer fake-a/swift-3 input price would change from $0.1113 to $3,000.00: more than 3x",
		// The bounds a guard names are its own words, not prices: only the price takes the app's format.
		"offer fake-a/swift-3 price.output would be 1500: outside 0.001 to 1000 USD per million tokens": "offer fake-a/swift-3 output price would be $1,500.00: outside 0.001 to 1000 USD per million tokens",
		// A held price's text joins every refusal of its offer with "; ": each part is said on its own.
		"offer fake-a/swift-3 price.input would change from 3 to 30: more than 3x; offer fake-a/swift-3 price.output would change from 15 to 150: more than 3x": "offer fake-a/swift-3 input price would change from $3.00 to $30.00: more than 3x; offer fake-a/swift-3 output price would change from $15.00 to $150.00: more than 3x",
	} {
		if got := guardText(in); got != want {
			t.Errorf("guardText(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

// DescribeReview gives each item the inbox's sentence and says of an unmatched id whether a route of the project
// sends it; with no snapshot it says nothing about routes.
func TestDescribeReview(t *testing.T) {
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindModel, "other-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"other-1"}]}]}`)
	snap, err := e.reg.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	items := func() []core.ReviewItem {
		return []core.ReviewItem{
			{ID: 1, Kind: "unmatched", Subject: "fake-a/other-1", Details: []byte(`{"vendor":"fake-a","id":"other-1"}`)},
			{ID: 2, Kind: "unmatched", Subject: "fake-a/gw-1", Details: []byte(`{"vendor":"fake-a","id":"gw-1"}`)},
			{ID: 3, Kind: "hold", Subject: "family:small:x", Details: []byte(`{}`)},
		}
	}
	routed := func(b *bool) string {
		if b == nil {
			return "unset"
		}
		return fmt.Sprint(*b)
	}
	got := items()
	DescribeReview(got, snap)
	for i, want := range []struct{ sentence, routed string }{
		{"fake-a lists other-1, and no catalog model matches it.", "true"},
		{"fake-a lists gw-1, and no catalog model matches it.", "false"},
		{"The catalog review queue has a hold item about family:small:x.", "unset"},
	} {
		if got[i].Sentence != want.sentence || routed(got[i].Routed) != want.routed {
			t.Errorf("item %d: %q routed %s, want %q routed %s", got[i].ID, got[i].Sentence, routed(got[i].Routed), want.sentence, want.routed)
		}
	}
	got = items()
	DescribeReview(got, nil)
	if got[0].Sentence == "" || got[0].Routed != nil || got[1].Routed != nil {
		t.Errorf("with no snapshot: %+v", got)
	}
}

// routed keys on the vendor and the id a route sends: the same id at another vendor is not routed, and a decided item
// is answered like an open one. An unmatched item whose details lack the id has no unmatched sentence, so routed
// stays unset.
func TestDescribeReviewRoutedIsPerVendor(t *testing.T) {
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindModel, "plain-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"plain-1"}]}]}`)
	snap, err := e.reg.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	items := []core.ReviewItem{
		{ID: 1, Kind: "unmatched", Subject: "fake-a/plain-1", Details: []byte(`{"vendor":"fake-a","id":"plain-1"}`)},
		{ID: 2, Kind: "unmatched", Subject: "fake-b/plain-1", Details: []byte(`{"vendor":"fake-b","id":"plain-1"}`)},
		{ID: 3, Kind: "unmatched", Subject: "fake-a/plain-1", Status: "rejected", Details: []byte(`{"vendor":"fake-a","id":"plain-1"}`)},
		{ID: 4, Kind: "unmatched", Subject: "fake-a/plain-1", Details: []byte(`{"vendor":"fake-a"}`)},
	}
	DescribeReview(items, snap)
	routed := func(b *bool) string {
		if b == nil {
			return "unset"
		}
		return fmt.Sprint(*b)
	}
	for i, want := range []string{"true", "false", "true", "unset"} {
		if got := routed(items[i].Routed); got != want {
			t.Errorf("item %d (%s): routed %s, want %s", items[i].ID, items[i].Details, got, want)
		}
	}
	if want := "The catalog review queue has a unmatched item about fake-a/plain-1."; items[3].Sentence != want {
		t.Errorf("item 4: %q, want %q", items[3].Sentence, want)
	}
}

// An unmatched id that a new_model or new_version item already names, in any state, stays out of the inbox: one id
// is one item, the one with the action. It is not counted as unrouted either. The review queue keeps the review item
// open.
func TestReviewCollectorLeavesOutIdsWithAnUpstreamItem(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindModel, "other-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"other-1"}]}]}`)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, id := range []string{"large-1", "small-1-1214", "other-1"} {
		addUnmatched(t, e.st, "demo", "fake-a", id, at)
	}
	for _, it := range []core.InboxItem{
		{ID: "new_model:fake-a/large-1", Kind: core.InboxNewModel, Title: "fake-a lists large-1, a model this project does not use yet.",
			Subject: core.InboxRef{Kind: "vendor", Name: "fake-a"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
			Vendor: "fake-a", VendorModel: "large-1", CreatedAt: at},
		{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion, State: core.InboxDismissed,
			Title: "fake-a lists small-1-1214, a newer version of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
			Actions: []string{}, Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214", CreatedAt: at},
	} {
		if _, _, err := e.st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	items, unrouted, err := reviewSplit(ctx, e.d, "demo")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.VendorModel)
	}
	if !slices.Equal(got, []string{"other-1"}) || unrouted != 0 {
		t.Fatalf("catalog_review items for %v, %d unrouted; want only other-1 and 0", got, unrouted)
	}
	open, err := e.st.ListReview(ctx, core.ReviewQuery{Project: "demo", Status: "open"})
	if err != nil || len(open) != 3 {
		t.Errorf("open review items %d %v, want all 3 still open", len(open), err)
	}
}

// What the filter must not touch: the same id at another vendor, an upstream item of another project, and review
// items of other kinds all stay in the inbox.
func TestReviewCollectorKeepsOtherIds(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	admin := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := e.st.CreateProject(ctx, "other", admin, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindVendor, "fake-b", catVendor)
	e.put(t, core.KindModel, "large-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"large-1"},
		{"vendor":"fake-a","vendor_model":"embed-1"}]}]}`)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	addUnmatched(t, e.st, "demo", "fake-b", "large-1", at)
	addUnmatched(t, e.st, "demo", "fake-a", "embed-1", at)
	if _, _, err := e.st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "tie", Subject: "family:small",
		Details: []byte(`{"family":"small","model":"small-1"}`), OpenedAt: at}); err != nil {
		t.Fatal(err)
	}
	// fake-a/large-1 at demo, and fake-a/embed-1 at another project: neither names an open review item of demo.
	for _, add := range []struct {
		project string
		it      core.InboxItem
	}{
		{"demo", core.InboxItem{ID: "new_model:fake-a/large-1", Kind: core.InboxNewModel, Title: "fake-a lists large-1, a model this project does not use yet.",
			Subject: core.InboxRef{Kind: "vendor", Name: "fake-a"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
			Vendor: "fake-a", VendorModel: "large-1", CreatedAt: at}},
		{"other", core.InboxItem{ID: "new_model:fake-a/embed-1", Kind: core.InboxNewModel, Title: "fake-a lists embed-1, a model this project does not use yet.",
			Subject: core.InboxRef{Kind: "vendor", Name: "fake-a"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
			Vendor: "fake-a", VendorModel: "embed-1", CreatedAt: at}},
	} {
		if _, _, err := e.st.AddInboxItem(ctx, add.project, add.it); err != nil {
			t.Fatal(err)
		}
	}
	items := e.collect(t, reviewCollector)
	var got []string
	for _, it := range items {
		got = append(got, it.Title)
	}
	slices.Sort(got)
	want := []string{"Family small waits for a person: small-1 came out the same day as another version.",
		"fake-a lists embed-1, and no catalog model matches it.", "fake-b lists large-1, and no catalog model matches it."}
	if !slices.Equal(got, want) {
		t.Fatalf("catalog_review items %q, want %q", got, want)
	}
}

// An unmatched id no route of the project sends waits in the review queue: the inbox leaves it out and counts it.
// One a route sends is an item, and so is every review item of another kind. A route added later brings its id in.
func TestReviewCollectorLeavesUnroutedIdsInTheQueue(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindVendor, "fake-b", catVendor)
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-v"}]}]}`)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, id := range []string{"gw-1", "gw-2", "small-1-v"} {
		addUnmatched(t, e.st, "demo", "fake-a", id, at)
	}
	addUnmatched(t, e.st, "demo", "fake-b", "small-1-v", at) // the routed id, at a vendor that does not send it
	for _, r := range []struct{ kind, subject, details string }{
		{"conflict", "offer:fake-a/small-1", `{"kept":"acme/small-1","refused":"nimbus/small-1"}`},
		{"tie", "family:small:acme/small-1-1214", `{"family":"small","model":"acme/small-1-1214"}`},
		{"hold", "family:small:acme/small-1-1215", `{"family":"small","model":"acme/small-1-1215","reason":"it lacks tools"}`},
		{"probe", "family:large:acme/large-2", `{"family":"large","identity":"acme/large-2","vendor":"fake-a"}`},
		{"guard", "fake-src:churn", `{"source":"fake-src","text":"the run would create 90 models"}`},
		{"hold", "family:small:x", `{}`}, // the fallback sentence
	} {
		if _, _, err := e.st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: r.kind, Subject: r.subject,
			Details: []byte(r.details), OpenedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	split := func() ([]string, int) {
		t.Helper()
		items, unrouted, err := reviewSplit(ctx, e.d, "demo")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range items {
			got = append(got, it.Title)
		}
		slices.Sort(got)
		return got, unrouted
	}
	others := []string{
		"Family large will not move to acme/large-2: its test calls on fake-a keep failing.",
		"Family small waits for a person: acme/small-1-1214 came out the same day as another version.",
		"Family small will not move to acme/small-1-1215 on its own: it lacks tools.",
		"The catalog review queue has a hold item about family:small:x.",
		"The catalog source fake-src needs a check: the run would create 90 models.",
		"Two sources link fake-a/small-1 to different catalog models: bobr kept acme/small-1 and set nimbus/small-1 aside.",
	}
	got, unrouted := split()
	want := slices.Sorted(slices.Values(append([]string{"fake-a lists small-1-v, and no catalog model matches it."}, others...)))
	if !slices.Equal(got, want) || unrouted != 3 {
		t.Fatalf("items %q, %d unrouted\nwant %q, 3", got, unrouted, want)
	}
	if c := e.collect(t, reviewCollector); len(c) != len(want) {
		t.Fatalf("the collector answers %d items, want %d", len(c), len(want))
	}

	e.put(t, core.KindModel, "gw-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"gw-1"}]}]}`)
	got, unrouted = split()
	want = slices.Sorted(slices.Values(append([]string{"fake-a lists gw-1, and no catalog model matches it.",
		"fake-a lists small-1-v, and no catalog model matches it."}, others...)))
	if !slices.Equal(got, want) || unrouted != 2 {
		t.Fatalf("after a route to gw-1: items %q, %d unrouted\nwant %q, 2", got, unrouted, want)
	}
	if open, err := e.st.ListReview(ctx, core.ReviewQuery{Project: "demo", Status: "open"}); err != nil || len(open) != 10 {
		t.Errorf("open review items %d %v, want all 10 still open", len(open), err)
	}

	// With no registry no route sends anything: every unmatched id waits.
	if _, unrouted, err := reviewSplit(ctx, Deps{Store: e.st}, "demo"); err != nil || unrouted != 4 {
		t.Fatalf("no registry: %d unrouted %v, want 4", unrouted, err)
	}
}

// The inbox answers the count of unrouted ids whatever the state, kind and limit asked, with the items it read; a
// planted catalog_review collector leaves nothing in the queue. Another project sees its own count.
func TestListReviewUnrouted(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	admin := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := e.st.CreateProject(ctx, "other", admin, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-v"}]}]}`)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, id := range []string{"gw-1", "gw-2", "small-1-v"} {
		addUnmatched(t, e.st, "demo", "fake-a", id, at)
	}
	s := New(e.d)
	for _, q := range []ListQuery{{}, {State: core.InboxDismissed}, {Kinds: []string{core.InboxAlert}}, {Limit: 1}} {
		page, err := s.List(ctx, "demo", q)
		if err != nil || page.ReviewUnrouted != 2 {
			t.Fatalf("%+v: review_unrouted %d %v, want 2", q, page.ReviewUnrouted, err)
		}
	}
	page, err := s.List(ctx, "demo", ListQuery{Kinds: []string{core.InboxCatalogReview}})
	if err != nil || len(page.Items) != 1 || page.Items[0].VendorModel != "small-1-v" || page.Counts.ByKind[core.InboxCatalogReview] != 1 {
		t.Fatalf("catalog_review items %v %+v %v", itemIDs(page.Items), page.Counts, err)
	}
	if page, err := s.List(ctx, "other", ListQuery{}); err != nil || page.ReviewUnrouted != 0 {
		t.Fatalf("other project: review_unrouted %d %v, want 0", page.ReviewUnrouted, err)
	}
	s.Register(core.InboxCatalogReview, func(context.Context, string, time.Time) ([]core.InboxItem, error) { return nil, nil })
	if page, err := s.List(ctx, "demo", ListQuery{}); err != nil || page.ReviewUnrouted != 0 {
		t.Fatalf("planted collector: review_unrouted %d %v, want 0", page.ReviewUnrouted, err)
	}
}

// A route entry with no vendor_model sends the model's name, as a call does (core.RouteVendor.SentID): that id is
// routed at its vendor.
func TestRoutedModelsSendTheModelName(t *testing.T) {
	snap := &core.Snapshot{Models: map[string]core.ModelSpec{
		"small-1": {Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a"}, {Vendor: "fake-b", VendorModel: "b-small"}}}}},
		"large-1": {Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-small"}}}}},
	}}
	got := routedModels(snap)
	for k, v := range got {
		slices.Sort(v)
		got[k] = v
	}
	want := map[[2]string][]string{{"fake-a", "small-1"}: {"small-1"}, {"fake-b", "b-small"}: {"large-1", "small-1"}}
	if len(got) != len(want) {
		t.Fatalf("routed %v, want %v", got, want)
	}
	for k, v := range want {
		if !slices.Equal(got[k], v) {
			t.Fatalf("routed %v, want %v", got, want)
		}
	}
}

// addUnmatched opens an unmatched review item of project for id at vendor.
func addUnmatched(t *testing.T, st core.Store, project, vendor, id string, at time.Time) {
	t.Helper()
	details := fmt.Sprintf(`{"vendor":%q,"id":%q,"reason":"no catalog model has this id"}`, vendor, id)
	if _, _, err := st.AddReview(context.Background(), core.ReviewItem{Project: project, Kind: "unmatched", Subject: vendor + "/" + id,
		Details: []byte(details), OpenedAt: at}); err != nil {
		t.Fatal(err)
	}
}

// The count follows the items' scope: an unmatched id of the server's review queue (project "") is counted for a
// project that does not route it and listed for one that does; a rejected unmatched id is not open, so it is
// neither listed nor counted.
func TestReviewSplitScope(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", catVendor)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	addUnmatched(t, e.st, "", "fake-a", "srv-1", at)
	addUnmatched(t, e.st, "demo", "fake-a", "gw-1", at)
	r, _, err := e.st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/gw-2",
		Details: []byte(`{"vendor":"fake-a","id":"gw-2","reason":"no catalog model has this id"}`), OpenedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ResolveReview(ctx, "demo", r.ID, "rejected", "admin", "not a model", at); err != nil {
		t.Fatal(err)
	}
	if items, unrouted, err := reviewSplit(ctx, e.d, "demo"); err != nil || len(items) != 0 || unrouted != 2 {
		t.Fatalf("items %v, %d unrouted %v; want none and 2 (srv-1 and gw-1)", itemIDs(items), unrouted, err)
	}
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"srv-1"}]}]}`)
	items, unrouted, err := reviewSplit(ctx, e.d, "demo")
	if err != nil || len(items) != 1 || items[0].VendorModel != "srv-1" || unrouted != 1 {
		t.Fatalf("after a route to srv-1: items %v, %d unrouted %v; want srv-1 and 1", itemIDs(items), unrouted, err)
	}
}

// A vendor that lists more ids than one read of the review queue holds (a big gateway) is counted in full, and an
// unmatched id a route sends is listed however many newer ids opened after it.
func TestReviewSplitPastTheQueueCap(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", catVendor)
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-v"}]}]}`)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	addUnmatched(t, e.st, "demo", "fake-a", "small-1-v", at) // the oldest
	const n = 620
	for i := range n {
		addUnmatched(t, e.st, "demo", "fake-a", fmt.Sprintf("gw-%d", i), at.Add(time.Minute))
	}
	items, unrouted, err := reviewSplit(ctx, e.d, "demo")
	if err != nil || len(items) != 1 || items[0].VendorModel != "small-1-v" || unrouted != n {
		t.Fatalf("items %v, %d unrouted %v; want small-1-v and %d", itemIDs(items), unrouted, err, n)
	}
}

// An unmatched item whose details lack its vendor or id gets the fallback sentence and stays an item, as before: the
// route rule needs both, so it neither leaves the inbox nor is counted.
func TestReviewSplitKeepsAnUnmatchedFallback(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	if _, _, err := e.st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/odd",
		Details: []byte(`{"vendor":"fake-a"}`), OpenedAt: at}); err != nil {
		t.Fatal(err)
	}
	items, unrouted, err := reviewSplit(ctx, e.d, "demo")
	if err != nil || len(items) != 1 || items[0].Title != "The catalog review queue has a unmatched item about fake-a/odd." || unrouted != 0 {
		t.Fatalf("items %v, %d unrouted %v; want the fallback item and 0", items, unrouted, err)
	}
}

// addHeldPrice opens a server guard item of a price demo held at offer key.
func addHeldPrice(t *testing.T, st core.Store, key string) core.ReviewItem {
	t.Helper()
	details, _ := json.Marshal(map[string]any{"run_id": 7, "source": "demo", "guard": "price", "scope": "price", "offer": key,
		"text":   "offer " + key + " price.input would change from 1 to 10: more than 3x",
		"stored": core.Price{Input: 1, Output: 4}, "price": core.Price{Input: 10, Output: 4}})
	it, _, err := st.AddReview(context.Background(), core.ReviewItem{Kind: "guard", Subject: "demo:offer:" + key + " price", Details: details,
		OpenedAt: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// A held price is an inbox item where a model's route uses its offer, touching that model; elsewhere the inbox counts
// it in review_unrouted_prices. A run-wide guard item is listed as before.
func TestReviewHeldPrices(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a"}}`)
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-h3"}]}]}`)
	used := addHeldPrice(t, e.st, "demo-a/swift-h3")
	addHeldPrice(t, e.st, "demo-a/swift-h7")
	details, _ := json.Marshal(map[string]any{"run_id": 7, "source": "demo", "guard": "shrink", "scope": "run", "text": "the batch is empty: it has no models and no offers"})
	size, _, err := e.st.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: "demo:size", Details: details, OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}

	items, left, err := reviewSplitLeft(ctx, e.d, "demo")
	if err != nil || left != (reviewLeft{Prices: 1}) {
		t.Fatalf("left %+v %v, want 1 price", left, err)
	}
	ids := catIDs(items)
	slices.Sort(ids)
	want := []string{fmt.Sprintf("catalog_review:%d", used.ID), fmt.Sprintf("catalog_review:%d", size.ID)}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("items %v, want %v", ids, want)
	}
	for _, it := range items {
		if it.ID != fmt.Sprintf("catalog_review:%d", used.ID) {
			continue
		}
		if !slices.Equal(it.Touches, []core.InboxRef{{Kind: "model", Name: "small-1"}}) ||
			it.Title != "The catalog source demo held a price: offer demo-a/swift-h3 input price would change from $1.00 to $10.00: more than 3x. "+
				"The catalog keeps the stored price until an admin accepts the new one." {
			t.Errorf("held item %+v", it)
		}
	}
	page, err := New(e.d).List(ctx, "demo", ListQuery{})
	if err != nil || page.ReviewUnroutedPrices != 1 || page.ReviewUnrouted != 0 {
		t.Fatalf("page: prices %d, ids %d, %v; want 1 and 0", page.ReviewUnroutedPrices, page.ReviewUnrouted, err)
	}
}

// A held price's offer is the one the route entry's live listing names by its base id, as the catalog's price pass
// reads it, not the entry's vendor model; a guard item stored before items had a scope is listed as before and
// counted nowhere.
func TestReviewHeldPriceByBaseID(t *testing.T) {
	ctx := context.Background()
	e := newCatEnv(t)
	e.put(t, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a"}}`)
	e.put(t, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-h3-0611"}]}]}`)
	if _, err := e.st.PutListings(ctx, "demo", "fake-a", []core.Listing{{Project: "demo", Vendor: "fake-a", VendorModel: "swift-h3-0611",
		BaseID: "swift-h3"}}, time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	used := addHeldPrice(t, e.st, "demo-a/swift-h3")
	addHeldPrice(t, e.st, "demo-a/swift-h3-0611") // the entry's vendor model: the listing's base id names the offer
	details, _ := json.Marshal(map[string]any{"run_id": 7, "source": "demo", "guard": "price",
		"text": "offer demo-a/swift-h7 price.input would change from 1 to 10: more than 3x"})
	old, _, err := e.st.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: "demo:offer:demo-a/swift-h7 price.input", Details: details,
		OpenedAt: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}

	items, left, err := reviewSplitLeft(ctx, e.d, "demo")
	if err != nil || left != (reviewLeft{Prices: 1}) {
		t.Fatalf("left %+v %v, want 1 price", left, err)
	}
	ids := catIDs(items)
	slices.Sort(ids)
	want := []string{fmt.Sprintf("catalog_review:%d", used.ID), fmt.Sprintf("catalog_review:%d", old.ID)}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("items %v, want %v", ids, want)
	}
	for _, it := range items {
		switch it.ID {
		case fmt.Sprintf("catalog_review:%d", used.ID):
			if !slices.Equal(it.Touches, []core.InboxRef{{Kind: "model", Name: "small-1"}}) {
				t.Errorf("held item touches %v, want small-1", it.Touches)
			}
		case fmt.Sprintf("catalog_review:%d", old.ID):
			if len(it.Touches) != 0 || it.Title != "The catalog source demo needs a check: offer demo-a/swift-h7 input price would change from $1.00 to $10.00: more than 3x." {
				t.Errorf("a guard item with no scope: %+v, want it as before", it)
			}
		}
	}
}
