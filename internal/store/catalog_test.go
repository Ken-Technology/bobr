// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var catalogAt = time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)

// demoBatch is demo-v1 as a batch: acme/swift-1 and acme/swift-2, each on demo-a and demo-b.
func demoBatch() core.SourceBatch {
	var b core.SourceBatch
	for i, release := range []string{"2026-01-15", "2026-06-01"} {
		n := i + 1
		id := fmt.Sprintf("acme/swift-%d", n)
		b.Models = append(b.Models, core.CatalogModel{ID: id, Lab: "acme", Name: fmt.Sprintf("swift-%d", n), Family: "acme/swift",
			ReleaseDate: release, Status: "ga", InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Source: "file"})
		for _, p := range []string{"demo-a", "demo-b"} {
			b.Offers = append(b.Offers, core.Offer{Provider: p, ProviderModel: fmt.Sprintf("swift-%d", n), ModelID: id, LinkedBy: "file",
				Price:         core.Price{Input: float64(n), Output: float64(4 * n), SourceURL: "https://example.com/acme/catalog"},
				ContextWindow: 128000, MaxOutput: 8192, Capabilities: core.Capabilities{Tools: true, ContextWindow: 128000}, Status: "ga"})
		}
	}
	return b
}

// startRun starts a run of source on st.
func startRun(t *testing.T, st *PG, source string) core.CatalogRun {
	t.Helper()
	run, err := st.StartRun(context.Background(), source, "", catalogAt)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// apply runs b as a new run of source and returns the run and its diff.
func apply(t *testing.T, st *PG, source string, b core.SourceBatch) (core.CatalogRun, core.CatalogDiff) {
	t.Helper()
	run := startRun(t, st, source)
	diff, err := st.ApplyBatch(context.Background(), run, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return run, diff
}

// markOK sets run as source's last good run.
func markOK(t *testing.T, st *PG, source string, run core.CatalogRun) {
	t.Helper()
	if err := st.PutSourceState(context.Background(), core.SourceState{Name: source, LastRun: run.ID, LastOKRun: run.ID, LastOKAt: catalogAt}); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, st *PG, table string) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestApplyBatchCreatesAndDiffs(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	run1, diff := apply(t, st, "demo", demoBatch())
	if len(diff.Changes) != 6 {
		t.Fatalf("first run: %d changes, want 6: %+v", len(diff.Changes), diff.Changes)
	}
	for _, c := range diff.Changes {
		if c.Field != "*" || string(c.Before) != "null" || c.RunID != run1.ID {
			t.Errorf("first run change %+v, want a created row", c)
		}
	}
	if !slices.IsSortedFunc(diff.Changes, func(a, b core.CatalogChange) int {
		if a.Subject < b.Subject {
			return -1
		}
		if a.Subject > b.Subject {
			return 1
		}
		return 0
	}) {
		t.Errorf("changes are not sorted by subject: %+v", diff.Changes)
	}
	if n, m := count(t, st, "catalog_models"), count(t, st, "catalog_offers"); n != 2 || m != 4 {
		t.Fatalf("%d models and %d offers, want 2 and 4", n, m)
	}
	m, err := st.GetCatalogModel(ctx, "acme/swift-2")
	if err != nil {
		t.Fatal(err)
	}
	if m.ReleaseDate != "2026-06-01" || m.Family != "acme/swift" || m.FirstSeenRun != run1.ID || m.UpdatedRun != run1.ID ||
		!slices.Equal(m.InputModalities, []string{"text"}) || m.Source != "file" {
		t.Errorf("acme/swift-2 = %+v", m)
	}

	run2, diff := apply(t, st, "demo", demoBatch())
	if len(diff.Changes) != 0 {
		t.Fatalf("the same batch again: changes %+v, want none", diff.Changes)
	}
	m, _ = st.GetCatalogModel(ctx, "acme/swift-2")
	offers, err := st.OffersFor(ctx, "", "acme/swift-2")
	if err != nil {
		t.Fatal(err)
	}
	if m.LastSeenRun != run2.ID || m.UpdatedRun != run1.ID || m.FirstSeenRun != run1.ID || len(offers) != 2 ||
		offers[0].LastSeenRun != run2.ID || offers[0].FirstSeenRun != run1.ID {
		t.Errorf("after the second run: model %+v, offers %+v", m, offers)
	}

	b := demoBatch()
	b.Offers[2].Price.Input = 2.5 // demo-a/swift-2
	run3, diff := apply(t, st, "demo", b)
	want := []core.CatalogChange{{RunID: run3.ID, Subject: "offer:demo-a/swift-2", Field: "price.input",
		Before: json.RawMessage("2"), After: json.RawMessage("2.5")}}
	if !reflect.DeepEqual(diff.Changes, want) {
		t.Fatalf("a price change: %+v, want %+v", diff.Changes, want)
	}
	offers, _ = st.OffersFor(ctx, "demo-a", "acme/swift-2")
	if len(offers) != 1 || offers[0].Price.Input != 2.5 {
		t.Errorf("demo-a/swift-2 after the price change: %+v", offers)
	}
}

func TestApplyBatchCheckRollsBack(t *testing.T) {
	st := catalogTestStore(t)
	run := startRun(t, st, "demo")
	refused := errors.New("guarded")
	diff, err := st.ApplyBatch(context.Background(), run, demoBatch(), func(d core.CatalogDiff) error {
		if len(d.Changes) != 6 {
			t.Errorf("check saw %d changes, want 6", len(d.Changes))
		}
		return refused
	})
	if !errors.Is(err, refused) || len(diff.Changes) != 6 {
		t.Fatalf("ApplyBatch = %d changes, %v; want the diff and the check's error", len(diff.Changes), err)
	}
	if n, m := count(t, st, "catalog_models"), count(t, st, "catalog_offers"); n != 0 || m != 0 {
		t.Fatalf("a refused batch wrote %d models and %d offers", n, m)
	}
}

func TestApplyBatchNeverDeletes(t *testing.T) {
	st := catalogTestStore(t)
	run1, _ := apply(t, st, "demo", demoBatch())
	markOK(t, st, "demo", run1)

	b := demoBatch()
	b.Models, b.Offers = b.Models[:1], b.Offers[:2] // only acme/swift-1
	_, diff := apply(t, st, "demo", b)
	want := []string{"model:acme/swift-2", "offer:demo-a/swift-2", "offer:demo-b/swift-2"}
	if !slices.Equal(diff.Missing, want) || len(diff.Changes) != 0 {
		t.Fatalf("Missing %v, changes %+v; want %v and no change", diff.Missing, diff.Changes, want)
	}
	m, err := st.GetCatalogModel(context.Background(), "acme/swift-2")
	if err != nil || m.LastSeenRun != run1.ID {
		t.Fatalf("acme/swift-2 after a run that left it out: %+v %v; want it kept with last_seen_run %d", m, err, run1.ID)
	}
	if n := count(t, st, "catalog_offers"); n != 4 {
		t.Errorf("%d offers, want 4", n)
	}
}

// linkBatch is one offer, demo-a/x, linked to model by linkedBy, with both identities a and b in the batch.
func linkBatch(model, linkedBy string) core.SourceBatch {
	return core.SourceBatch{
		Models: []core.CatalogModel{{ID: "acme/a", Lab: "acme", Name: "a", Status: "ga", Source: "file"},
			{ID: "acme/b", Lab: "acme", Name: "b", Status: "ga", Source: "file"}},
		Offers: []core.Offer{{Provider: "demo-a", ProviderModel: "x", ModelID: model, LinkedBy: linkedBy, Price: core.Price{Input: 1}}},
	}
}

func TestApplyBatchLinkRank(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name                 string
		first, second        core.SourceBatch
		wantModel, wantBy    string
		wantKept, wantRefuse string
	}{
		{"file then modelsdev", linkBatch("acme/a", "file"), linkBatch("acme/b", "modelsdev"), "acme/a", "file", "acme/a", "acme/b"},
		{"modelsdev then file", linkBatch("acme/b", "modelsdev"), linkBatch("acme/a", "file"), "acme/a", "file", "acme/a", "acme/b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := catalogTestStore(t)
			apply(t, st, "one", c.first)
			_, diff := apply(t, st, "two", c.second)
			offers, err := st.OffersFor(ctx, "demo-a", "")
			if err != nil || len(offers) != 1 || offers[0].ModelID != c.wantModel || offers[0].LinkedBy != c.wantBy {
				t.Fatalf("offer %+v %v, want linked to %s by %s", offers, err, c.wantModel, c.wantBy)
			}
			if len(diff.Conflicts) != 1 {
				t.Fatalf("conflicts %+v, want one", diff.Conflicts)
			}
			var d map[string]string
			if err := json.Unmarshal(diff.Conflicts[0].Details, &d); err != nil {
				t.Fatal(err)
			}
			if k := diff.Conflicts[0]; k.Kind != "conflict" || k.Subject != "offer:demo-a/x" || d["kept"] != c.wantKept || d["refused"] != c.wantRefuse {
				t.Errorf("conflict %+v %v", k, d)
			}
		})
	}

	// A source that ranks below the stored link fills only empty fields: a catalog file's price stays.
	for _, model := range []string{"acme/a", "acme/b"} {
		t.Run("a lower link keeps the stored price, to "+model, func(t *testing.T) {
			st := catalogTestStore(t)
			apply(t, st, "one", linkBatch("acme/a", "file"))
			lower := linkBatch(model, "modelsdev")
			lower.Offers[0].Price = core.Price{Input: 5, Output: 9}
			lower.Offers[0].Capabilities = core.Capabilities{Tools: true}
			lower.Offers[0].RetiresAt = "2027-01-01"
			_, diff := apply(t, st, "two", lower)
			offers, err := st.OffersFor(ctx, "demo-a", "")
			if err != nil || len(offers) != 1 {
				t.Fatalf("offers %+v %v", offers, err)
			}
			if o := offers[0]; o.ModelID != "acme/a" || o.LinkedBy != "file" || o.Price.Input != 1 || o.Price.Output != 0 ||
				o.Capabilities.Tools || o.RetiresAt != "2027-01-01" {
				t.Errorf("offer %+v, want the file's link, price and capabilities kept and the empty retires_at set", o)
			}
			for _, c := range diff.Changes {
				if c.Field != "retires_at" {
					t.Errorf("change %+v, want only retires_at", c)
				}
			}
			wantConflicts := 0
			if model == "acme/b" {
				wantConflicts = 1
			}
			if len(diff.Conflicts) != wantConflicts {
				t.Errorf("conflicts %+v, want %d", diff.Conflicts, wantConflicts)
			}
		})
	}

	t.Run("same linked_by moves without a conflict", func(t *testing.T) {
		st := catalogTestStore(t)
		apply(t, st, "one", linkBatch("acme/a", "file"))
		_, diff := apply(t, st, "one", linkBatch("acme/b", "file"))
		offers, _ := st.OffersFor(ctx, "demo-a", "")
		if len(diff.Conflicts) != 0 || offers[0].ModelID != "acme/b" {
			t.Fatalf("conflicts %+v, offer %+v", diff.Conflicts, offers)
		}
	})
}

func TestApplyBatchAttachOnly(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	b := demoBatch()
	b.Offers[1].RetiresAt = "2026-12-01" // demo-b/swift-1 has a retirement already
	run1, _ := apply(t, st, "demo", b)

	attach := core.SourceBatch{AttachOnly: true,
		Models: []core.CatalogModel{{ID: "acme/new", Lab: "acme", Name: "new", Status: "ga"}},
		Offers: []core.Offer{
			{Provider: "demo-a", ProviderModel: "swift-1", ModelID: "acme/swift-2", LinkedBy: "vendor", Price: core.Price{Input: 9},
				RetiresAt: "2027-01-01", Capabilities: core.Capabilities{Streaming: true}},
			{Provider: "demo-b", ProviderModel: "swift-1", RetiresAt: "2027-01-01"},
			{Provider: "demo-c", ProviderModel: "new", ModelID: "acme/new", Price: core.Price{Input: 1}},
		}}
	_, diff := apply(t, st, "litellm", attach)
	if diff.Unattached != 2 {
		t.Errorf("unattached %d, want 2: acme/new and demo-c/new do not exist", diff.Unattached)
	}
	want := []core.CatalogChange{{RunID: diff.Changes[0].RunID, Subject: "offer:demo-a/swift-1", Field: "retires_at",
		Before: json.RawMessage("null"), After: json.RawMessage(`"2027-01-01"`)}}
	if !reflect.DeepEqual(diff.Changes, want) {
		t.Fatalf("changes %+v, want %+v", diff.Changes, want)
	}
	if n, m := count(t, st, "catalog_models"), count(t, st, "catalog_offers"); n != 2 || m != 4 {
		t.Fatalf("%d models and %d offers, want 2 and 4: an attach-only batch creates nothing", n, m)
	}
	offers, _ := st.OffersFor(ctx, "", "acme/swift-1")
	if offers[0].Price.Input != 1 || offers[0].ModelID != "acme/swift-1" || offers[0].LinkedBy != "file" ||
		offers[0].RetiresAt != "2027-01-01" || offers[0].Capabilities.Streaming {
		t.Errorf("demo-a/swift-1 = %+v, want its price, link and capabilities kept and retires_at set", offers[0])
	}
	if offers[1].RetiresAt != "2026-12-01" || offers[1].LastSeenRun == run1.ID {
		t.Errorf("demo-b/swift-1 = %+v, want its retires_at kept and last_seen_run moved", offers[1])
	}
}

// A public source keeps the facts it leaves empty, so models.dev never clears a retire date LiteLLM filled; a
// catalog file's offer is what the file says. Either writes its own price.
func TestApplyBatchPublicKeepsFilledFacts(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		linkedBy, wantRetires string
	}{{"modelsdev", "2027-01-01"}, {"file", ""}} {
		t.Run(c.linkedBy, func(t *testing.T) {
			st := catalogTestStore(t)
			apply(t, st, "one", linkBatch("acme/a", c.linkedBy))
			apply(t, st, "litellm", core.SourceBatch{AttachOnly: true,
				Offers: []core.Offer{{Provider: "demo-a", ProviderModel: "x", RetiresAt: "2027-01-01", Successor: "acme/b"}}})
			again := linkBatch("acme/a", c.linkedBy)
			again.Offers[0].Price = core.Price{Input: 2}
			_, diff := apply(t, st, "one", again)
			offers, err := st.OffersFor(ctx, "demo-a", "")
			if err != nil || len(offers) != 1 {
				t.Fatalf("offers %+v %v", offers, err)
			}
			wantSuccessor := ""
			if c.wantRetires != "" {
				wantSuccessor = "acme/b"
			}
			if o := offers[0]; o.RetiresAt != c.wantRetires || o.Successor != wantSuccessor || o.Price.Input != 2 {
				t.Errorf("offer %+v, want retires_at %q, successor %q and the new price", o, c.wantRetires, wantSuccessor)
			}
			for _, ch := range diff.Changes {
				if c.wantRetires != "" && ch.Field != "price.input" {
					t.Errorf("change %+v, want only price.input", ch)
				}
			}
		})
	}
}

func TestPutListingsGoneAfterTwoMisses(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	list := func(at time.Time, ids ...string) []core.Listing {
		t.Helper()
		var ls []core.Listing
		for _, id := range ids {
			ls = append(ls, core.Listing{VendorModel: id, ModelID: "acme/" + id, MatchedBy: "offer"})
		}
		gone, err := st.PutListings(ctx, "demo", "fake-a", ls, at)
		if err != nil {
			t.Fatal(err)
		}
		return gone
	}
	get := func(id string) core.Listing {
		t.Helper()
		all, err := st.ListListings(ctx, "demo", "fake-a")
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range all {
			if l.VendorModel == id {
				return l
			}
		}
		t.Fatalf("no listing %s in %+v", id, all)
		return core.Listing{}
	}
	if gone := list(catalogAt, "a", "b"); len(gone) != 0 {
		t.Fatalf("gone %+v", gone)
	}
	if b := get("b"); !b.FirstSeen.Equal(catalogAt) || b.ModelID != "acme/b" || b.MatchedBy != "offer" {
		t.Fatalf("b = %+v", b)
	}
	if gone := list(catalogAt.Add(time.Hour), "a"); len(gone) != 0 {
		t.Fatalf("after one miss: gone %+v", gone)
	}
	if b := get("b"); b.Missed != 1 || !b.GoneSince.IsZero() {
		t.Fatalf("after one miss: b = %+v", b)
	}
	at := catalogAt.Add(2 * time.Hour)
	gone := list(at, "a")
	if len(gone) != 1 || gone[0].VendorModel != "b" || gone[0].GoneReason != "listing" || !gone[0].GoneSince.Equal(at) {
		t.Fatalf("after two misses: gone %+v", gone)
	}
	if gone := list(catalogAt.Add(3*time.Hour), "a"); len(gone) != 0 {
		t.Fatalf("a gone id is returned once: %+v", gone)
	}
	list(catalogAt.Add(4*time.Hour), "a", "b")
	if b := get("b"); b.Missed != 0 || !b.GoneSince.IsZero() || b.GoneReason != "" || !b.FirstSeen.Equal(catalogAt) {
		t.Fatalf("listed again: b = %+v", b)
	}
	other, err := st.ListListings(ctx, "demo", "fake-b")
	if err != nil || len(other) != 0 {
		t.Errorf("fake-b: %+v %v", other, err)
	}
}

func TestAddReviewOneOpenPerSubject(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	first, ok, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/Swift-2",
		Details: json.RawMessage(`{"reason":"no rule matched"}`), OpenedAt: catalogAt})
	if err != nil || !ok || first.ID == 0 || first.Status != "open" || !first.OpenedAt.Equal(catalogAt) {
		t.Fatalf("AddReview = %+v %v %v", first, ok, err)
	}
	again, ok, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/Swift-2"})
	if err != nil || ok || again.ID != first.ID || !sameJSONBytes(again.Details, first.Details) {
		t.Fatalf("a second AddReview = %+v %v %v, want the first and false", again, ok, err)
	}
}

func sameJSONBytes(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// rejectReview sets an item rejected, as the review task's reject will.
func rejectReview(t *testing.T, st *PG, id int64) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `UPDATE review_items SET status = 'rejected', resolved_at = now(), resolved_by = 'admin' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func TestAddReviewRejectedGuardOpensAgain(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	guard, _, err := st.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: "demo:source:demo"})
	if err != nil {
		t.Fatal(err)
	}
	unmatched, _, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/swift-latest"})
	if err != nil {
		t.Fatal(err)
	}
	rejectReview(t, st, guard.ID)
	rejectReview(t, st, unmatched.ID)

	again, ok, err := st.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: "demo:source:demo"})
	if err != nil || !ok || again.ID == guard.ID || again.Status != "open" {
		t.Fatalf("a rejected guard seen again: %+v %v %v, want a new open item", again, ok, err)
	}
	before := count(t, st, "review_items")
	got, ok, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/swift-latest"})
	if err != nil || ok || got.ID != unmatched.ID || got.Status != "rejected" {
		t.Fatalf("a rejected unmatched item seen again: %+v %v %v, want the rejected item and false", got, ok, err)
	}
	if after := count(t, st, "review_items"); after != before {
		t.Errorf("review_items went from %d to %d rows", before, after)
	}
}

func TestAddReviewRejectedUnmatchedOtherSubject(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	admin := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}
	if _, err := st.CreateProject(ctx, "other", admin, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	it, _, err := st.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-a/Swift-2"})
	if err != nil {
		t.Fatal(err)
	}
	rejectReview(t, st, it.ID)
	for _, c := range []core.ReviewItem{
		{Project: "demo", Kind: "unmatched", Subject: "fake-a/Swift-3"},
		{Project: "demo", Kind: "unmatched", Subject: "fake-b/Swift-2"},
		{Project: "other", Kind: "unmatched", Subject: "fake-a/Swift-2"},
	} {
		got, ok, err := st.AddReview(ctx, c)
		if err != nil || !ok || got.Status != "open" || got.ID == it.ID {
			t.Errorf("AddReview(%s %s) = %+v %v %v, want a new open item", c.Project, c.Subject, got, ok, err)
		}
	}
}

func TestListCatalogModelsFilters(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	b := demoBatch()
	b.Offers = append(b.Offers, core.Offer{Provider: "demo-c", ProviderModel: "s2", ModelID: "acme/swift-2", LinkedBy: "file"})
	b.Models = append(b.Models, core.CatalogModel{ID: "other/a_b%c", Lab: "other", Name: "a_b%c", Status: "preview", Source: "file"})
	apply(t, st, "demo", b)

	ids := func(q core.CatalogQuery) ([]string, string) {
		t.Helper()
		models, next, err := st.ListCatalogModels(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range models {
			out = append(out, m.ID)
		}
		return out, next
	}
	for _, c := range []struct {
		q    core.CatalogQuery
		want []string
	}{
		{core.CatalogQuery{Q: "SWIFT-2"}, []string{"acme/swift-2"}},
		{core.CatalogQuery{Q: "swift"}, []string{"acme/swift-1", "acme/swift-2"}},
		{core.CatalogQuery{Q: "_"}, []string{"other/a_b%c"}},
		{core.CatalogQuery{Q: "%"}, []string{"other/a_b%c"}},
		{core.CatalogQuery{Provider: "demo-c"}, []string{"acme/swift-2"}},
		{core.CatalogQuery{Lab: "other"}, []string{"other/a_b%c"}},
		{core.CatalogQuery{Status: "preview"}, []string{"other/a_b%c"}},
		{core.CatalogQuery{Family: "acme/swift"}, []string{"acme/swift-1", "acme/swift-2"}},
	} {
		if got, _ := ids(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %v, want %v", c.q, got, c.want)
		}
	}

	page1, next := ids(core.CatalogQuery{Family: "acme/swift", Limit: 1})
	page2, next2 := ids(core.CatalogQuery{Family: "acme/swift", Limit: 1, Cursor: next})
	page3, next3 := ids(core.CatalogQuery{Family: "acme/swift", Limit: 1, Cursor: next2})
	if !slices.Equal(page1, []string{"acme/swift-1"}) || next != "acme/swift-1" || !slices.Equal(page2, []string{"acme/swift-2"}) ||
		len(page3) != 0 || next3 != "" {
		t.Errorf("pages %v %q, %v %q, %v %q", page1, next, page2, next2, page3, next3)
	}
}

func TestFamilyMembersOrder(t *testing.T) {
	st := catalogTestStore(t)
	b := demoBatch()
	b.Models = append(b.Models,
		core.CatalogModel{ID: "acme/swift-0", Lab: "acme", Name: "swift-0", Family: "acme/swift", Status: "ga", Source: "file"},
		core.CatalogModel{ID: "acme/swift-1b", Lab: "acme", Name: "swift-1b", Family: "acme/swift", ReleaseDate: "2026-01-15", Status: "ga", Source: "file"})
	apply(t, st, "demo", b)
	members, err := st.FamilyMembers(context.Background(), "acme/swift")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range members {
		got = append(got, m.ID)
	}
	if want := []string{"acme/swift-0", "acme/swift-1", "acme/swift-1b", "acme/swift-2"}; !slices.Equal(got, want) {
		t.Fatalf("members %v, want %v", got, want)
	}
	if none, err := st.FamilyMembers(context.Background(), "acme/none"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("no members: %v %v, want an empty list", none, err)
	}
	if _, err := st.OffersFor(context.Background(), "", ""); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("OffersFor with neither: %v, want ErrInvalid", err)
	}
}

func TestSourceStateRoundTrip(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	got, err := st.GetSourceState(ctx, "demo")
	if err != nil || !reflect.DeepEqual(got, core.SourceState{Name: "demo"}) {
		t.Fatalf("a source never run: %+v %v", got, err)
	}
	want := core.SourceState{Name: "demo", ETag: `"abc"`, LastModified: "Fri, 20 Nov 2026 09:00:00 GMT", LastRun: 3, LastOKRun: 2,
		LastOKAt: catalogAt, Failures: 1, LastError: "GET https://example.com/x: HTTP 500"}
	for range 2 {
		if err := st.PutSourceState(ctx, want); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := st.GetSourceState(ctx, "demo"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("GetSourceState = %+v %v, want %+v", got, err, want)
	}
}

func TestRunsListAndGet(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	a := startRun(t, st, "demo")
	b, err := st.StartRun(ctx, "vendors", "demo", catalogAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.StartRun(ctx, "vendors", "other", catalogAt); err != nil {
		t.Fatal(err)
	}
	c := startRun(t, st, "modelsdev")
	if a.Status != "running" || a.ID == 0 || !a.StartedAt.Equal(catalogAt) {
		t.Fatalf("StartRun = %+v", a)
	}
	a.FinishedAt, a.Status, a.PayloadSHA256, a.Counts, a.Error = catalogAt.Add(time.Second), "ok", "abc", map[string]int{"models": 2}, ""
	if err := st.FinishRun(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetRun(ctx, a.ID); err != nil || !reflect.DeepEqual(got, a) {
		t.Fatalf("GetRun = %+v %v, want %+v", got, err, a)
	}
	if _, err := st.GetRun(ctx, 999); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("GetRun(999): %v, want ErrNotFound", err)
	}
	runIDs := func(source, project string, before int64, limit int) []int64 {
		t.Helper()
		runs, err := st.ListRuns(ctx, source, project, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, r := range runs {
			out = append(out, r.ID)
		}
		return out
	}
	if got := runIDs("", "demo", 0, 0); !slices.Equal(got, []int64{c.ID, b.ID, a.ID}) {
		t.Errorf("every run of demo: %v", got)
	}
	if got := runIDs("demo", "", 0, 0); !slices.Equal(got, []int64{a.ID}) {
		t.Errorf("source demo: %v", got)
	}
	if got := runIDs("", "demo", c.ID, 1); !slices.Equal(got, []int64{b.ID}) {
		t.Errorf("before %d, limit 1: %v", c.ID, got)
	}
}

func TestOldestProject(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	admin := core.APIKey{ID: core.NewID(), Project: "aaa", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_aaa"}
	if _, err := st.CreateProject(ctx, "aaa", admin, "hash-aaa", false); err != nil {
		t.Fatal(err)
	}
	if got, err := st.OldestProject(ctx); err != nil || got != "demo" {
		t.Fatalf("OldestProject = %q %v, want demo", got, err)
	}

	empty := migratedStore(t)
	if _, err := empty.OldestProject(ctx); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("no project: %v, want ErrNotFound", err)
	}
}

// migratedStore opens a store on a fresh migrated database with no project, and closes it when the test ends.
func migratedStore(t *testing.T) *PG {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn := freshDatabase(ctx, t)
	raw := os.Getenv("BOBR_TEST_DATABASE_URL")
	if raw == "" {
		raw = defaultTestDatabaseURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + conn.Config().Database
	st, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return st
}
