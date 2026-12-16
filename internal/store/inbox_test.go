// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"slices"
	"strings"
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

// Storing a key again changes nothing whatever state its row is in, and answers the stored row, not the one given.
func TestInboxItemsKeepAStoredKey(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

	for i, state := range []string{core.InboxAutoApplied, core.InboxApplied, core.InboxDismissed, core.InboxUndone} {
		it := core.InboxItem{ID: "limits_change:small-1:" + state, Kind: core.InboxLimitsChange, State: state,
			Title: "small-1 takes a longer context.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
			Changes:   []core.InboxChange{{Field: "context_window", Before: "128000", After: "200000"}},
			ChangeIDs: []int64{int64(i + 1)}, ResolvedBy: "ana@example.com", CreatedAt: at}
		stored, added, err := st.AddInboxItem(ctx, "demo", it)
		if err != nil || !added || stored.State != state {
			t.Fatalf("%s: add: %+v %v %v", state, stored, added, err)
		}
		again := it
		again.State, again.Title, again.ChangeIDs, again.ResolvedBy = core.InboxOpen, "small-1 changed again.", []int64{99}, ""
		again.CreatedAt = at.Add(time.Hour)
		got, added, err := st.AddInboxItem(ctx, "demo", again)
		if err != nil || added || got.State != state || got.Title != it.Title || !slices.Equal(got.ChangeIDs, it.ChangeIDs) ||
			got.ResolvedBy != "ana@example.com" || !got.UpdatedAt.Equal(at) || len(got.Changes) != 1 {
			t.Fatalf("%s: add again changed the row: %+v %v %v", state, got, added, err)
		}
	}

	// An empty id or title, or an unknown state, is refused; so is a move to an unknown state.
	for _, it := range []core.InboxItem{
		{Kind: core.InboxGone, Title: "x"},
		{ID: "gone:x", Kind: core.InboxGone},
		{ID: "gone:x", Kind: core.InboxGone, Title: "x", State: "nope"},
	} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("add %+v: %v", it, err)
		}
	}
	if _, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{"limits_change:small-1:applied"}, To: "nope"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("move to an unknown state: %v", err)
	}
}

// A move touches only its project's rows; nil change ids and an empty new model keep the row's; a refused move
// leaves every row as it was, its time and who resolved it included.
func TestInboxMoveKeepsWhatItDoesNotSet(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

	auto := core.InboxItem{ID: "new_version:fake-a/small-2:small-1", Kind: core.InboxNewVersion, State: core.InboxAutoApplied,
		Title: "fake-a lists small-2, a newer version of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		NewModel: "small-2", ChangeIDs: []int64{7, 8}, CreatedAt: at}
	open := core.InboxItem{ID: "price_change:large-1:fake-b:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-b raised the price of large-1.", Subject: core.InboxRef{Kind: "model", Name: "large-1"}, CreatedAt: at}
	for _, p := range []string{"demo", "other"} {
		for _, it := range []core.InboxItem{auto, open} {
			if _, added, err := st.AddInboxItem(ctx, p, it); err != nil || !added {
				t.Fatalf("add %s %s: %v %v", p, it.ID, added, err)
			}
		}
	}

	undone, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{auto.ID}, From: []string{core.InboxAutoApplied},
		To: core.InboxUndone, By: "ana@example.com", At: at.Add(time.Hour)})
	if err != nil || len(undone) != 1 || undone[0].State != core.InboxUndone || undone[0].NewModel != "small-2" ||
		!slices.Equal(undone[0].ChangeIDs, []int64{7, 8}) || !undone[0].UpdatedAt.Equal(at.Add(time.Hour)) || !undone[0].CreatedAt.Equal(at) {
		t.Fatalf("undo: %+v %v", undone, err)
	}

	// The same key in another project did not move.
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "other", Keys: []string{auto.ID}}); len(list) != 1 ||
		list[0].State != core.InboxAutoApplied || list[0].ResolvedBy != "" || !list[0].UpdatedAt.Equal(at) {
		t.Fatalf("other project moved: %+v", list)
	}

	// A refused move (the undone key is no longer auto_applied) leaves the open key as it was.
	_, err = st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{open.ID, auto.ID}, From: []string{core.InboxOpen, core.InboxAutoApplied},
		To: core.InboxDismissed, By: "bo@example.com", At: at.Add(2 * time.Hour)})
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("refused move: %v", err)
	}
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Keys: []string{open.ID}}); len(list) != 1 ||
		list[0].State != core.InboxOpen || list[0].ResolvedBy != "" || !list[0].UpdatedAt.Equal(at) {
		t.Fatalf("a refused move changed a row: %+v", list)
	}

	// Deleting a key in one project leaves the other project's row.
	if err := st.DeleteInboxItems(ctx, "demo", []string{open.ID}); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListInboxItems(ctx, core.InboxQuery{Project: "other", Keys: []string{open.ID}}); len(list) != 1 {
		t.Fatalf("delete reached another project: %+v", list)
	}
}

// Model and Vendor select the items about that model and vendor, from the item's own fields; "" selects any.
func TestInboxItemsByModelAndVendor(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	item := func(key, model, vendor string, n int) core.InboxItem {
		return core.InboxItem{ID: key, Kind: core.InboxPriceChange, Title: vendor + " changed the price of " + model + ".",
			Subject: core.InboxRef{Kind: "model", Name: model}, Vendor: vendor, Model: model, CreatedAt: at.Add(time.Duration(n) * time.Minute)}
	}
	for i, it := range []core.InboxItem{
		item("price_change:small-1:fake-a:000000000001", "small-1", "fake-a", 1),
		item("price_change:small-1:fake-b:000000000002", "small-1", "fake-b", 2),
		item("price_change:large-1:fake-a:000000000003", "large-1", "fake-a", 3),
		item("price_change:small-1:fake-a:000000000004", "small-1", "fake-a", 4),
	} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if _, _, err := st.AddInboxItem(ctx, "other", item("price_change:small-1:fake-a:000000000005", "small-1", "fake-a", 5)); err != nil {
		t.Fatal(err)
	}
	keys := func(q core.InboxQuery) []string {
		t.Helper()
		q.Project = "demo"
		list, err := st.ListInboxItems(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range list {
			out = append(out, it.ID[len(it.ID)-1:])
		}
		return out
	}
	for _, c := range []struct {
		model, vendor string
		want          []string
	}{
		{"small-1", "fake-a", []string{"4", "1"}},
		{"small-1", "", []string{"4", "2", "1"}},
		{"", "fake-a", []string{"4", "3", "1"}},
		{"", "", []string{"4", "3", "2", "1"}},
		{"embed-1", "fake-a", nil},
	} {
		if got := keys(core.InboxQuery{Model: c.model, Vendor: c.vendor}); !slices.Equal(got, c.want) {
			t.Errorf("model %q vendor %q: items %v, want %v", c.model, c.vendor, got, c.want)
		}
	}
	if got := keys(core.InboxQuery{Model: "small-1", Vendor: "fake-a", States: []string{core.InboxDismissed}}); len(got) != 0 {
		t.Errorf("with a state no item is in: %v, want none", got)
	}
}

// A dismissal writes its moves, frozen copies and deletes in one transaction: all or none.
func TestApplyInboxDismissal(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	price := core.InboxItem{ID: "price_change:small-1:fake-a:0123456789ab", Kind: core.InboxPriceChange,
		Title: "fake-a lowered the price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"}, CreatedAt: at}
	alert := core.InboxItem{ID: "alert:slow-replies:1", Kind: core.InboxAlert, Title: "The alert slow-replies is firing.",
		Subject: core.InboxRef{Kind: "alert", Name: "slow-replies"}, CreatedAt: at.Add(-time.Hour)}
	budget := core.InboxItem{ID: "budget:fake-a-monthly:5c2e:1764547200", Kind: core.InboxBudget, Title: "The budget fake-a-monthly is at 90%.",
		Subject: core.InboxRef{Kind: "budget", Name: "fake-a-monthly"}, CreatedAt: at.Add(-2 * time.Hour)}
	if _, _, err := st.AddInboxItem(ctx, "demo", price); err != nil {
		t.Fatal(err)
	}
	states := func() map[string]string {
		rows, err := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, r := range rows {
			out[r.ID] = r.State
		}
		return out
	}

	// A key with no row refuses the whole dismissal: the copy is not stored and the price stays open.
	_, err := st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Move: []string{price.ID, "price_change:nope"}, Add: []core.InboxItem{alert},
		From: core.InboxOpen, To: core.InboxDismissed, By: "ana@example.com", At: at.Add(time.Hour)})
	if !errors.Is(err, core.ErrNotFound) || !strings.Contains(err.Error(), `"price_change:nope"`) {
		t.Fatalf("missing key: %v", err)
	}
	if got := states(); len(got) != 1 || got[price.ID] != core.InboxOpen {
		t.Fatalf("after a refused dismissal: %v", got)
	}

	// A database error part way (the second insert of one key breaks the table's unique key, after the first
	// landed) rolls the whole dismissal back too.
	if _, err := st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Move: []string{price.ID}, Add: []core.InboxItem{alert, alert},
		From: core.InboxOpen, To: core.InboxDismissed, By: "ana@example.com", At: at.Add(time.Hour)}); err == nil {
		t.Fatal("a dismissal that broke the unique key answered no error")
	}
	if got := states(); len(got) != 1 || got[price.ID] != core.InboxOpen {
		t.Fatalf("after a failed dismissal: %v", got)
	}

	// Dismissing moves the stored row and stores the frozen copies, each stamped with the dismissal.
	rows, err := st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Move: []string{price.ID}, Add: []core.InboxItem{alert, budget},
		From: core.InboxOpen, To: core.InboxDismissed, By: "ana@example.com", At: at.Add(time.Hour)})
	if err != nil || len(rows) != 3 {
		t.Fatalf("dismiss: %+v %v", rows, err)
	}
	for _, r := range rows {
		if r.State != core.InboxDismissed || r.ResolvedBy != "ana@example.com" || !r.UpdatedAt.Equal(at.Add(time.Hour)) {
			t.Errorf("dismissed row %+v", r)
		}
		if r.ID == alert.ID && !r.CreatedAt.Equal(alert.CreatedAt) {
			t.Errorf("the copy lost its own created_at: %+v", r)
		}
	}

	// An Add whose row is already in To is stamped as a moved row is.
	rows, err = st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Add: []core.InboxItem{alert},
		From: core.InboxOpen, To: core.InboxDismissed, By: "bo@example.com", At: at.Add(90 * time.Minute)})
	if err != nil || len(rows) != 1 || rows[0].ResolvedBy != "bo@example.com" || !rows[0].UpdatedAt.Equal(at.Add(90*time.Minute)) ||
		!rows[0].CreatedAt.Equal(alert.CreatedAt) {
		t.Fatalf("add over a dismissed row: %+v %v", rows, err)
	}

	// An Add whose row is in another state is a conflict, and the move beside it does not happen.
	open := core.InboxItem{ID: "new_model:fake-b/large-1", Kind: core.InboxNewModel, Title: "fake-b lists large-1.",
		Subject: core.InboxRef{Kind: "vendor", Name: "fake-b"}, CreatedAt: at}
	if _, _, err := st.AddInboxItem(ctx, "demo", open); err != nil {
		t.Fatal(err)
	}
	_, err = st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Delete: []string{alert.ID}, Add: []core.InboxItem{open},
		From: core.InboxDismissed, To: core.InboxDismissed, At: at.Add(2 * time.Hour)})
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("add over an open row: %v", err)
	}
	if got := states(); got[alert.ID] != core.InboxDismissed || got[open.ID] != core.InboxOpen {
		t.Fatalf("after a refused add: %v", got)
	}

	// An Add with no title, or of an unknown kind, is invalid.
	for _, bad := range []core.InboxItem{{ID: "alert:x:1", Kind: core.InboxAlert}, {ID: "alert:x:1", Kind: "nope", Title: "x"}} {
		if _, err := st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Add: []core.InboxItem{bad}, From: core.InboxOpen,
			To: core.InboxDismissed}); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("add %+v: %v", bad, err)
		}
	}

	// Restoring moves the stored row back and deletes the copies, answering each copy as it was.
	rows, err = st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Move: []string{price.ID}, Delete: []string{alert.ID, budget.ID},
		From: core.InboxDismissed, To: core.InboxOpen, At: at.Add(3 * time.Hour)})
	if err != nil || len(rows) != 3 {
		t.Fatalf("restore: %+v %v", rows, err)
	}
	for _, r := range rows {
		if r.ID == budget.ID && (r.State != core.InboxDismissed || r.ResolvedBy != "ana@example.com") {
			t.Errorf("a deleted copy is answered as it was: %+v", r)
		}
		if r.ID == price.ID && (r.State != core.InboxOpen || r.ResolvedBy != "" || !r.UpdatedAt.Equal(at.Add(3*time.Hour))) {
			t.Errorf("restored row %+v", r)
		}
	}
	if got := states(); len(got) != 2 || got[price.ID] != core.InboxOpen || got[open.ID] != core.InboxOpen {
		t.Fatalf("after the restore: %v", got)
	}
	// A Delete key whose row is in another state is a conflict.
	_, err = st.ApplyInboxDismissal(ctx, "demo", core.InboxDismissal{Delete: []string{price.ID}, From: core.InboxDismissed, To: core.InboxOpen})
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("delete an open row: %v", err)
	}
}
