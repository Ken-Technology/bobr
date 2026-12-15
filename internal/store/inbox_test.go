// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestInboxItems(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

	price := core.InboxItem{ID: "price_change:small-1:fake-a:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Actions: []string{core.InboxActApplyPrice, core.InboxActDismiss}, Vendor: "fake-a", Model: "small-1",
		PriceBefore: &core.Price{Input: 2, Output: 8}, PriceAfter: &core.Price{Input: 1, Output: 4}, CreatedAt: at}

	// A new key stores, open, with its group filled in.
	got, added, err := st.AddInboxItem(ctx, "demo", price)
	if err != nil || !added || got.State != core.InboxOpen || got.Group != core.InboxGroupModels || !got.CreatedAt.Equal(at) {
		t.Fatalf("add: %+v %v %v", got, added, err)
	}
	if got.PriceAfter == nil || got.PriceAfter.Input != 1 || got.Touches == nil || got.Actions[0] != core.InboxActApplyPrice {
		t.Fatalf("add kept the item's fields: %+v", got)
	}

	// Dismissing it, then storing the same key again, changes nothing: a dismissed key never opens again.
	moved, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{price.ID},
		From: []string{core.InboxOpen}, To: core.InboxDismissed, By: "ana@example.com", At: at.Add(time.Hour)})
	if err != nil || len(moved) != 1 || moved[0].State != core.InboxDismissed || moved[0].ResolvedBy != "ana@example.com" {
		t.Fatalf("dismiss: %+v %v", moved, err)
	}
	again, added, err := st.AddInboxItem(ctx, "demo", price)
	if err != nil || added || again.State != core.InboxDismissed {
		t.Fatalf("add again: %+v %v %v", again, added, err)
	}

	// Another project's key is its own.
	if _, added, err := st.AddInboxItem(ctx, "other", price); err != nil || !added {
		t.Fatalf("other project: %v %v", added, err)
	}

	// An automatic apply stores its change ids; applying an add-model item records the new model.
	auto := core.InboxItem{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion, State: core.InboxAutoApplied,
		Title: "fake-a lists small-1-1214, a newer version of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214", ChangeIDs: []int64{41}, CreatedAt: at.Add(2 * time.Hour)}
	if got, _, err := st.AddInboxItem(ctx, "demo", auto); err != nil || !slices.Equal(got.ChangeIDs, []int64{41}) || got.State != core.InboxAutoApplied {
		t.Fatalf("auto: %+v %v", got, err)
	}
	newer := core.InboxItem{ID: "new_model:fake-b/large-1", Kind: core.InboxNewModel, Title: "fake-b lists large-1.",
		Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"}, Vendor: "fake-b", VendorModel: "large-1", CreatedAt: at.Add(3 * time.Hour)}
	if _, _, err := st.AddInboxItem(ctx, "demo", newer); err != nil {
		t.Fatal(err)
	}
	applied, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{newer.ID}, From: []string{core.InboxOpen},
		To: core.InboxApplied, By: "ana@example.com", ChangeIDs: []int64{42}, NewModel: "large-1", At: at.Add(4 * time.Hour)})
	if err != nil || applied[0].NewModel != "large-1" || !slices.Equal(applied[0].ChangeIDs, []int64{42}) || applied[0].Group != core.InboxGroupVendors {
		t.Fatalf("apply: %+v %v", applied, err)
	}

	// A move is all or none: one key in the wrong state, or one unknown key, moves nothing.
	_, err = st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{auto.ID, price.ID},
		From: []string{core.InboxAutoApplied}, To: core.InboxUndone, At: at.Add(5 * time.Hour)})
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("wrong state: %v", err)
	}
	_, err = st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{auto.ID, "new_model:fake-c/nope"},
		To: core.InboxUndone, At: at.Add(5 * time.Hour)})
	if !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Keys: []string{auto.ID}}); len(list) != 1 || list[0].State != core.InboxAutoApplied {
		t.Fatalf("all or none: %+v", list)
	}

	// The list filters by state, kind and key, newest update first.
	list, err := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
	if err != nil || len(list) != 3 || list[0].ID != newer.ID || list[1].ID != auto.ID || list[2].ID != price.ID {
		t.Fatalf("list: %+v %v", list, err)
	}
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", States: []string{core.InboxDismissed}}); len(list) != 1 || list[0].ID != price.ID {
		t.Fatalf("list dismissed: %+v", list)
	}
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Kinds: []string{core.InboxNewVersion}}); len(list) != 1 || list[0].ID != auto.ID {
		t.Fatalf("list kind: %+v", list)
	}
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Since: at.Add(150 * time.Minute)}); len(list) != 1 || list[0].ID != newer.ID {
		t.Fatalf("list since: %+v", list)
	}

	// Counts by kind and state, since a time.
	counts, err := st.CountInboxItems(ctx, "demo", at)
	if err != nil || counts[core.InboxPriceChange][core.InboxDismissed] != 1 || counts[core.InboxNewVersion][core.InboxAutoApplied] != 1 ||
		counts[core.InboxNewModel][core.InboxApplied] != 1 {
		t.Fatalf("counts: %v %v", counts, err)
	}

	// Deleting a key removes its row, so a dismissed derived item can be restored; an unknown key is skipped.
	if err := st.DeleteInboxItems(ctx, "demo", []string{price.ID, "nope"}); err != nil {
		t.Fatal(err)
	}
	if _, added, _ := st.AddInboxItem(ctx, "demo", price); !added {
		t.Fatal("a deleted key stores again")
	}

	// A kind bobr does not know is refused.
	if _, _, err := st.AddInboxItem(ctx, "demo", core.InboxItem{ID: "x:1", Kind: "nope", Title: "x"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("unknown kind: %v", err)
	}
}
