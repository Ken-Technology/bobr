// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Each vendor's newest item of the kinds asked, by when bobr saw it and in any state, ordered by vendor. Other kinds,
// items with no vendor and other projects' items are left out.
func TestLatestVendorChanges(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	kinds := []string{core.InboxPriceChange, core.InboxNewVersion, core.InboxNewModel, core.InboxLimitsChange}

	for _, add := range []struct {
		project string
		it      core.InboxItem
	}{
		{"demo", core.InboxItem{ID: "price_change:small-1:fake-a:a1", Kind: core.InboxPriceChange, State: core.InboxApplied,
			Title: "fake-a lowered the price of small-1.", Vendor: "fake-a", CreatedAt: at}},
		{"demo", core.InboxItem{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion,
			Title: "fake-a lists small-1-1214, a newer version of small-1.", Vendor: "fake-a", CreatedAt: at.Add(2 * time.Hour)}},
		// A newer item of a kind not asked for does not count.
		{"demo", core.InboxItem{ID: "retiring:small-1:2027-01-31", Kind: core.InboxRetiring, State: core.InboxDismissed,
			Title: "small-1 retires on Jan 31.", Vendor: "fake-a", CreatedAt: at.Add(3 * time.Hour)}},
		{"demo", core.InboxItem{ID: "limits_change:large-1:fake-b", Kind: core.InboxLimitsChange, State: core.InboxDismissed,
			ResolvedBy: "ana@example.com", Title: "fake-b raised the context window of large-1.", Vendor: "fake-b", CreatedAt: at.Add(time.Hour)}},
		// An item with no vendor is left out.
		{"demo", core.InboxItem{ID: "price_change:embed-1::b1", Kind: core.InboxPriceChange,
			Title: "embed-1's price changed.", CreatedAt: at.Add(4 * time.Hour)}},
		// Another project's item is its own.
		{"other", core.InboxItem{ID: "new_model:fake-b/large-2", Kind: core.InboxNewModel,
			Title: "fake-b lists large-2.", Vendor: "fake-b", CreatedAt: at.Add(5 * time.Hour)}},
	} {
		if _, _, err := st.AddInboxItem(ctx, add.project, add.it); err != nil {
			t.Fatal(err)
		}
	}

	got, err := st.LatestVendorChanges(ctx, "demo", kinds)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.UpstreamVendorSeen{
		{Vendor: "fake-a", LastChangeAt: at.Add(2 * time.Hour), LastChangeKind: core.InboxNewVersion, LastChangeState: core.InboxOpen,
			LastChangeTitle: "fake-a lists small-1-1214, a newer version of small-1."},
		{Vendor: "fake-b", LastChangeAt: at.Add(time.Hour), LastChangeKind: core.InboxLimitsChange, LastChangeState: core.InboxDismissed,
			LastChangeTitle: "fake-b raised the context window of large-1.", LastChangeResolvedBy: "ana@example.com"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if !g.LastChangeAt.Equal(w.LastChangeAt) {
			t.Errorf("%s at %v, want %v", w.Vendor, g.LastChangeAt, w.LastChangeAt)
		}
		g.LastChangeAt, w.LastChangeAt = time.Time{}, time.Time{}
		if g != w {
			t.Errorf("got %+v, want %+v", g, w)
		}
	}

	// No kinds asked: nothing.
	if none, err := st.LatestVendorChanges(ctx, "demo", nil); err != nil || len(none) != 0 {
		t.Errorf("no kinds: %+v %v", none, err)
	}
}

// "Newest" is by when bobr saw the item, not when it last moved: an older item applied later does not win. Two items
// seen at the same moment go to the one stored last, the higher row id, whatever their keys or kinds.
func TestLatestVendorChangesNewestByCreated(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	kinds := []string{core.InboxPriceChange, core.InboxNewVersion, core.InboxNewModel, core.InboxLimitsChange}

	for _, it := range []core.InboxItem{
		{ID: "price_change:small-1:fake-a:a1", Kind: core.InboxPriceChange, Title: "fake-a lowered the price of small-1.",
			Vendor: "fake-a", CreatedAt: at},
		{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion,
			Title: "fake-a lists small-1-1214, a newer version of small-1.", Vendor: "fake-a", CreatedAt: at.Add(time.Hour)},
		// Same moment at fake-b: the second stored wins, though its key and kind sort first.
		{ID: "price_change:large-1:fake-b:b1", Kind: core.InboxPriceChange, Title: "fake-b raised the price of large-1.",
			Vendor: "fake-b", CreatedAt: at},
		{ID: "limits_change:large-1:fake-b", Kind: core.InboxLimitsChange, Title: "fake-b raised the context window of large-1.",
			Vendor: "fake-b", CreatedAt: at},
	} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	// The older fake-a item moves last, so its updated_at is the newest of all.
	if _, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{"price_change:small-1:fake-a:a1"},
		To: core.InboxApplied, By: "ana@example.com", At: at.Add(5 * time.Hour)}); err != nil {
		t.Fatal(err)
	}

	got, err := st.LatestVendorChanges(ctx, "demo", kinds)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %+v, want fake-a and fake-b", got)
	}
	if a := got[0]; a.Vendor != "fake-a" || a.LastChangeKind != core.InboxNewVersion || a.LastChangeState != core.InboxOpen ||
		!a.LastChangeAt.Equal(at.Add(time.Hour)) {
		t.Errorf("fake-a: %+v, want its new version, seen an hour later and still open", a)
	}
	if b := got[1]; b.Vendor != "fake-b" || b.LastChangeKind != core.InboxLimitsChange || !b.LastChangeAt.Equal(at) {
		t.Errorf("fake-b: %+v, want the limit change stored second", b)
	}
}

// Outcomes count as CountInboxItems does, except that a dismissal with no resolver, an item bobr closed itself, counts
// under closed_by_bobr, and a person's dismissal under dismissed.
func TestCountInboxOutcomes(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, it := range []core.InboxItem{
		{ID: "new_model:fake-a/swift-1", Kind: core.InboxNewModel, State: core.InboxDismissed, CreatedAt: at},
		{ID: "new_model:fake-a/swift-2", Kind: core.InboxNewModel, State: core.InboxDismissed, ResolvedBy: "ana@example.com", CreatedAt: at},
		{ID: "new_model:fake-a/swift-3", Kind: core.InboxNewModel, CreatedAt: at},
		{ID: "price_change:small-1:fake-a:a1", Kind: core.InboxPriceChange, State: core.InboxApplied, ResolvedBy: "ana@example.com", CreatedAt: at},
		// Updated before the window: left out.
		{ID: "new_model:fake-a/swift-0", Kind: core.InboxNewModel, State: core.InboxDismissed, CreatedAt: at.Add(-time.Hour)},
	} {
		it.Vendor, it.Title = "fake-a", "an upstream change"
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.CountInboxOutcomes(ctx, "demo", at)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]int{
		core.InboxNewModel:    {core.InboxClosedByBobr: 1, core.InboxDismissed: 1, core.InboxOpen: 1},
		core.InboxPriceChange: {core.InboxApplied: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outcomes %v, want %v", got, want)
	}
	// The inbox's own counts still put both dismissals under dismissed.
	if all, err := st.CountInboxItems(ctx, "demo", at); err != nil || all[core.InboxNewModel][core.InboxDismissed] != 2 {
		t.Errorf("counts %v %v, want 2 dismissed new models", all, err)
	}
}
