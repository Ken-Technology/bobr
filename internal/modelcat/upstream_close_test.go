// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The upstream.close step dismisses, as bobr, each open new_version or new_model item whose vendor id a model now
// sends at its vendor, and leaves the rest. It moves nothing while an inbox write holds the project's inbox lock. An
// item it closed opens again once no model sends the id while the vendor lists it.
func TestCloseRoutedItems(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	retirePut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	retirePut(t, e, core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`)
	retirePut(t, e, core.KindModel, "small-1-1214", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-1214"}]}]}`)
	for _, it := range []core.InboxItem{
		{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion, Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"},
		{ID: "new_model:fake-a/swift-1", Kind: core.InboxNewModel, Vendor: "fake-a", VendorModel: "swift-1"},
		{ID: "new_model:fake-b/small-1-1214", Kind: core.InboxNewModel, Vendor: "fake-b", VendorModel: "small-1-1214"}, // another vendor
		{ID: "new_model:fake-a/small-1", Kind: core.InboxNewModel, Vendor: "fake-a", VendorModel: "small-1",
			State: core.InboxDismissed, ResolvedBy: "admin"}, // a person's dismissal stays theirs
	} {
		it.Title = "an upstream change"
		if _, _, err := e.st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	closed, err := e.s.CloseRoutedItems(ctx, "demo")
	if err != nil || !slices.Equal(closed, []string{"new_version:fake-a/small-1-1214:small-1"}) {
		t.Fatalf("closed %v %v", closed, err)
	}
	states := func() map[string][2]string {
		t.Helper()
		items, err := e.st.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][2]string{}
		for _, it := range items {
			out[it.ID] = [2]string{it.State, it.ResolvedBy}
		}
		return out
	}
	want := map[string][2]string{
		"new_version:fake-a/small-1-1214:small-1": {core.InboxDismissed, ""},
		"new_model:fake-a/swift-1":                {core.InboxOpen, ""},
		"new_model:fake-b/small-1-1214":           {core.InboxOpen, ""},
		"new_model:fake-a/small-1":                {core.InboxDismissed, "admin"},
	}
	if got := states(); !maps.Equal(got, want) {
		t.Fatalf("states %v, want %v", got, want)
	}

	// An inbox write holds the lock: the step closes nothing and leaves it to the next run.
	retirePut(t, e, core.KindModel, "swift-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-1"}]}]}`)
	unlock, ok, err := e.st.TryLock(ctx, core.InboxLock("demo"))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	if closed, err := e.s.CloseRoutedItems(ctx, "demo"); err != nil || len(closed) != 0 {
		t.Fatalf("closed %v %v while the inbox was busy", closed, err)
	}
	unlock()
	if closed, err := e.s.CloseRoutedItems(ctx, "demo"); err != nil || !slices.Equal(closed, []string{"new_model:fake-a/swift-1"}) {
		t.Fatalf("closed %v %v after the lock", closed, err)
	}

	// Once no model sends its id, as after an undo of the add, an item bobr closed opens again while the vendor still
	// lists the id. One the vendor no longer lists, one about a model that is gone, and a person's dismissal stay.
	retireListings(t, e, "fake-a", map[string]string{"small-1-1214": "acme/small-1-1214", "small-1": "acme/small-1", "nimbus-2": "nimbus/nimbus-2"})
	for _, it := range []core.InboxItem{
		{ID: "new_version:fake-a/nimbus-2:large-1", Kind: core.InboxNewVersion, Vendor: "fake-a", Model: "large-1", VendorModel: "nimbus-2",
			State: core.InboxDismissed}, // large-1 is no model
		{ID: "new_model:fake-a/nimbus-2", Kind: core.InboxNewModel, Vendor: "fake-a", VendorModel: "nimbus-2",
			State: core.InboxDismissed, ResolvedBy: "admin"},
	} {
		it.Title = "an upstream change"
		if _, _, err := e.st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"small-1-1214", "swift-1"} {
		if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: name, Delete: true,
			Reason: "undo", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if closed, err := e.s.CloseRoutedItems(ctx, "demo"); err != nil || len(closed) != 0 {
		t.Fatalf("closed %v %v after the undo", closed, err)
	}
	want = map[string][2]string{
		"new_version:fake-a/small-1-1214:small-1": {core.InboxOpen, ""},      // listed, and small-1 is there
		"new_model:fake-a/swift-1":                {core.InboxDismissed, ""}, // fake-a no longer lists swift-1
		"new_model:fake-b/small-1-1214":           {core.InboxOpen, ""},
		"new_model:fake-a/small-1":                {core.InboxDismissed, "admin"},
		"new_version:fake-a/nimbus-2:large-1":     {core.InboxDismissed, ""},
		"new_model:fake-a/nimbus-2":               {core.InboxDismissed, "admin"},
	}
	if got := states(); !maps.Equal(got, want) {
		t.Fatalf("after the undo: states %v, want %v", got, want)
	}
}
