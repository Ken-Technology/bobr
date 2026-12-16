// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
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

// An unmatched id that a new_model or new_version item already names, in any state, stays out of the inbox: one id
// is one item, the one with the action. The review queue keeps the review item open.
func TestReviewCollectorLeavesOutIdsWithAnUpstreamItem(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, id := range []string{"large-1", "small-1-1214", "other-1"} {
		details := fmt.Sprintf(`{"vendor":"fake-a","id":%q,"reason":"no catalog model has this id"}`, id)
		if _, _, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/" + id,
			Details: []byte(details), OpenedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	for _, it := range []core.InboxItem{
		{ID: "new_model:fake-a/large-1", Kind: core.InboxNewModel, Title: "fake-a lists large-1, a model this project does not use yet.",
			Subject: core.InboxRef{Kind: "vendor", Name: "fake-a"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
			Vendor: "fake-a", VendorModel: "large-1", CreatedAt: at},
		{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion, State: core.InboxDismissed,
			Title: "fake-a lists small-1-1214, a newer version of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
			Actions: []string{}, Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214", CreatedAt: at},
	} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	items, err := reviewCollector(Deps{Store: st})(ctx, "demo", at)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.VendorModel)
	}
	if !slices.Equal(got, []string{"other-1"}) {
		t.Fatalf("catalog_review items for %v, want only other-1", got)
	}
	open, err := st.ListReview(ctx, core.ReviewQuery{Project: "demo", Status: "open"})
	if err != nil || len(open) != 3 {
		t.Errorf("open review items %d %v, want all 3 still open", len(open), err)
	}
}

// What the filter must not touch: the same id at another vendor, an upstream item of another project, and review
// items of other kinds all stay in the inbox.
func TestReviewCollectorKeepsOtherIds(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	for _, p := range []string{"demo", "other"} {
		admin := core.APIKey{ID: core.NewID(), Project: p, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + p}
		if _, err := st.CreateProject(ctx, p, admin, "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, r := range []struct{ kind, subject, details string }{
		{"unmatched", "fake-b/large-1", `{"vendor":"fake-b","id":"large-1","reason":"no catalog model has this id"}`},
		{"unmatched", "fake-a/embed-1", `{"vendor":"fake-a","id":"embed-1","reason":"no catalog model has this id"}`},
		{"tie", "family:small", `{"family":"small","model":"small-1"}`},
	} {
		if _, _, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: r.kind, Subject: r.subject,
			Details: []byte(r.details), OpenedAt: at}); err != nil {
			t.Fatal(err)
		}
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
		if _, _, err := st.AddInboxItem(ctx, add.project, add.it); err != nil {
			t.Fatal(err)
		}
	}
	items, err := reviewCollector(Deps{Store: st})(ctx, "demo", at)
	if err != nil {
		t.Fatal(err)
	}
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
