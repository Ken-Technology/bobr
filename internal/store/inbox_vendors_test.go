// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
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
			Title: "fake-b raised the context window of large-1.", Vendor: "fake-b", CreatedAt: at.Add(time.Hour)}},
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
			LastChangeTitle: "fake-b raised the context window of large-1."},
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
