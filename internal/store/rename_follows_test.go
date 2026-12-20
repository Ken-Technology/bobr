// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRenameOperationMovesJobsAndDatasets: an operation's batch jobs and eval datasets take its new name; a job's
// spec keeps the name it was created with.
func TestRenameOperationMovesJobsAndDatasets(t *testing.T) {
	ctx := context.Background()
	st := renameStore(t)
	const op = `{"group":"support","type":"chat"}`
	if _, _, err := st.Put(ctx, objPut(core.KindOperation, "support.reply", op)); err != nil {
		t.Fatal(err)
	}
	newProject(t, st, "other")
	for _, q := range []string{
		`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind)
			VALUES ('00000000-0000-0000-0000-000000000011', 'demo', 'support.reply', 'running', '{"operation":"support.reply"}', 'admin', 'key')`,
		`INSERT INTO eval_datasets (project, name, kind, operation) VALUES ('demo', 'replies', 'cases', 'support.reply')`,
		// Another project's rows under the same name stay.
		`INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind)
			VALUES ('00000000-0000-0000-0000-000000000012', 'other', 'support.reply', 'running', '{"operation":"support.reply"}', 'admin', 'key')`,
		`INSERT INTO eval_datasets (project, name, kind, operation) VALUES ('other', 'replies', 'cases', 'support.reply')`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindOperation, "support.reply", "support.answer", op)}); err != nil {
		t.Fatal(err)
	}
	var job, spec, dataset string
	if err := st.Pool().QueryRow(ctx, `SELECT operation, spec->>'operation' FROM batch_jobs WHERE project = 'demo'`).Scan(&job, &spec); err != nil ||
		job != "support.answer" || spec != "support.reply" {
		t.Fatalf("the job after the rename: operation %q, spec %q, %v; want support.answer, support.reply", job, spec, err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT operation FROM eval_datasets WHERE project = 'demo' AND name = 'replies'`).Scan(&dataset); err != nil ||
		dataset != "support.answer" {
		t.Fatalf("the dataset after the rename: %q %v", dataset, err)
	}
	var others int
	if err := st.Pool().QueryRow(ctx, `SELECT (SELECT count(*) FROM batch_jobs WHERE project = 'other' AND operation = 'support.reply')
		+ (SELECT count(*) FROM eval_datasets WHERE project = 'other' AND operation = 'support.reply')`).Scan(&others); err != nil || others != 2 {
		t.Fatalf("another project's job and dataset under the old name: %d %v, want 2", others, err)
	}
}

// TestRenameDropsOpenInboxItems: a model rename moves the open price and limits items about the model to its new name
// and deletes its other open items; a vendor rename deletes those about the vendor; an item in any other state stays as
// history, and items about other models and vendors are untouched.
func TestRenameDropsOpenInboxItems(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	const model = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`
	const vendor = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	// fake-q is named by no model, so the store renames it alone (a rename that leaves a reference on the old name
	// is refused here; the API rewrites references, the store does not).
	for _, p := range []core.PutObject{objPut(core.KindModel, "solo-1", model), objPut(core.KindVendor, "fake-q", vendor)} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	item := func(id, vendor, model string) core.InboxItem {
		return core.InboxItem{ID: id, Kind: core.InboxPriceChange, Title: vendor + " lowered the price of " + model + ": output $8 -> $4 per 1M tokens.",
			Subject: core.InboxRef{Kind: "model", Name: model}, Vendor: vendor, Model: model, CreatedAt: time.Now().UTC()}
	}
	solo := core.InboxRef{Kind: "model", Name: "solo-1"}
	for _, it := range []core.InboxItem{
		item("price_change:solo-1:fake-a:0000000000a1", "fake-a", "solo-1"),
		item("price_change:solo-1:fake-a:0000000000a2", "fake-a", "solo-1"),
		item("price_change:solo-1:fake-a:0000000000a3", "fake-a", "solo-1"),
		item("price_change:solo-2:fake-a:0000000000a3", "fake-a", "solo-2"),
		{ID: "limits_change:solo-1:0000000000d1", Kind: core.InboxLimitsChange, Title: "fake-a no longer lists tool use for solo-1.",
			Subject: solo, Vendor: "fake-a", Model: "solo-1", CreatedAt: time.Now().UTC()},
		{ID: "new_version:fake-a/solo-1-1214:solo-1", Kind: core.InboxNewVersion, Title: "fake-a lists solo-1-1214.",
			Subject: solo, Vendor: "fake-a", Model: "solo-1", VendorModel: "solo-1-1214", CreatedAt: time.Now().UTC()},
		item("price_change:other-1:fake-b:0000000000b1", "fake-b", "other-1"),
		item("price_change:other-1:fake-q:0000000000c1", "fake-q", "other-1"),
		item("price_change:other-1:fake-q:0000000000c2", "fake-q", "other-1"),
	} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo",
		Keys: []string{"price_change:solo-1:fake-a:0000000000a2", "price_change:solo-2:fake-a:0000000000a3", "price_change:other-1:fake-q:0000000000c2"},
		From: []string{core.InboxOpen}, To: core.InboxDismissed, By: "admin", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	keys := func() map[string]string {
		t.Helper()
		rows, err := st.Pool().Query(ctx, `SELECT key, state FROM inbox_items WHERE project = 'demo'`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, s string
			if err := rows.Scan(&k, &s); err != nil {
				t.Fatal(err)
			}
			out[k] = s
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindModel, "solo-1", "solo-2", model)}); err != nil {
		t.Fatal(err)
	}
	got := keys()
	// The open price and limits items move to the new name; the newer-version item is dropped, and the price item
	// whose new key is stored already (dismissed under solo-2) is dropped too, the stored row keeping its decision.
	for _, gone := range []string{"price_change:solo-1:fake-a:0000000000a1", "limits_change:solo-1:0000000000d1",
		"new_version:fake-a/solo-1-1214:solo-1", "price_change:solo-1:fake-a:0000000000a3"} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s is still stored after the model rename: %v", gone, got)
		}
	}
	if got["price_change:solo-2:fake-a:0000000000a1"] != core.InboxOpen || got["limits_change:solo-2:0000000000d1"] != core.InboxOpen ||
		got["price_change:solo-2:fake-a:0000000000a3"] != core.InboxDismissed {
		t.Errorf("after the model rename: %v, want the price and limits items open under solo-2, and its dismissed item kept", got)
	}
	if got["price_change:solo-1:fake-a:0000000000a2"] != core.InboxDismissed || got["price_change:other-1:fake-b:0000000000b1"] != core.InboxOpen ||
		got["price_change:other-1:fake-q:0000000000c1"] != core.InboxOpen {
		t.Fatalf("after the model rename: %v, want the dismissed item and the other model's items kept", got)
	}
	moved := func(key string) (title, model, subject string) {
		t.Helper()
		if err := st.Pool().QueryRow(ctx, `SELECT item->>'title', item->>'model', item->'subject'->>'name' FROM inbox_items
			WHERE project = 'demo' AND key = $1`, key).Scan(&title, &model, &subject); err != nil {
			t.Fatalf("read %s: %v", key, err)
		}
		return title, model, subject
	}
	if title, model, subject := moved("price_change:solo-2:fake-a:0000000000a1"); title != "fake-a lowered the price of solo-2: output $8 -> $4 per 1M tokens." ||
		model != "solo-2" || subject != "solo-2" {
		t.Errorf("the moved price item: %q %q %q", title, model, subject)
	}
	if title, _, _ := moved("limits_change:solo-2:0000000000d1"); title != "fake-a no longer lists tool use for solo-2." {
		t.Errorf("the moved limits item: %q", title)
	}
	// A vendor rename drops the open items about the vendor: other-1 on fake-q goes, its dismissed item and other-1
	// on fake-b stay.
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindVendor, "fake-q", "fake-z", vendor)}); err != nil {
		t.Fatal(err)
	}
	got = keys()
	if _, ok := got["price_change:other-1:fake-q:0000000000c1"]; ok || got["price_change:other-1:fake-b:0000000000b1"] != core.InboxOpen ||
		got["price_change:other-1:fake-q:0000000000c2"] != core.InboxDismissed {
		t.Fatalf("after the vendor rename: %v", got)
	}
	// The moved item holds its key under the new name, so the next catalog run finds it held and opens no second one.
	if _, added, err := st.AddInboxItem(ctx, "demo", item("price_change:solo-2:fake-a:0000000000a1", "fake-a", "solo-2")); err != nil || added {
		t.Fatalf("the item under the new name again: added %v, %v; want it held by the moved item", added, err)
	}
}

// TestRenameLeavesOtherProjectsInbox: a rename drops only its own project's open inbox items.
func TestRenameLeavesOtherProjectsInbox(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	newProject(t, st, "other")
	const model = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`
	if _, _, err := st.Put(ctx, objPut(core.KindModel, "solo-1", model)); err != nil {
		t.Fatal(err)
	}
	it := core.InboxItem{ID: "price_change:solo-1:fake-a:0000000000d1", Kind: core.InboxPriceChange, Title: "Price of solo-1 changed",
		Subject: core.InboxRef{Kind: "model", Name: "solo-1"}, Vendor: "fake-a", Model: "solo-1", CreatedAt: time.Now().UTC()}
	if _, _, err := st.AddInboxItem(ctx, "other", it); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindModel, "solo-1", "solo-2", model)}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := st.Pool().QueryRow(ctx, `SELECT state FROM inbox_items WHERE project = 'other' AND key = $1`, it.ID).Scan(&state); err != nil ||
		state != core.InboxOpen {
		t.Fatalf("the other project's item after the rename: %q %v", state, err)
	}
}

// TestRenameMovesNewModelItems: a vendor rename moves the vendor's open new_model items to its new name, since the
// vendors check would not open them again; a dismissed one stays under the old name, and an open one whose new key
// is stored already is dropped.
func TestRenameMovesNewModelItems(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	const vendor = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	if _, _, err := st.Put(ctx, objPut(core.KindVendor, "fake-q", vendor)); err != nil {
		t.Fatal(err)
	}
	item := func(v, id string) core.InboxItem {
		return core.InboxItem{ID: "new_model:" + v + "/" + id, Kind: core.InboxNewModel, Title: v + " lists " + id + ", a model this project does not use yet.",
			Subject: core.InboxRef{Kind: "vendor", Name: v}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
			Vendor: v, VendorModel: id, CreatedAt: time.Now().UTC()}
	}
	for _, it := range []core.InboxItem{item("fake-q", "x-1"), item("fake-q", "x-2"), item("fake-q", "x-3"), item("fake-z", "x-3"), item("fake-a", "x-1")} {
		if _, _, err := st.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.MoveInboxItems(ctx, core.InboxMove{Project: "demo", Keys: []string{"new_model:fake-q/x-2", "new_model:fake-z/x-3"},
		From: []string{core.InboxOpen}, To: core.InboxDismissed, By: "admin", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{renamePut(core.KindVendor, "fake-q", "fake-z", vendor)}); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Kinds: []string{core.InboxNewModel}})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]core.InboxItem{}
	for _, it := range got {
		byKey[it.ID] = it
	}
	if len(byKey) != 4 {
		t.Fatalf("after the rename: %+v, want 4 items", got)
	}
	moved, ok := byKey["new_model:fake-z/x-1"]
	if !ok || moved.State != core.InboxOpen || moved.Vendor != "fake-z" || moved.VendorModel != "x-1" || moved.Subject.Name != "fake-z" ||
		moved.Title != "fake-z lists x-1, a model this project does not use yet." {
		t.Errorf("the moved item: %+v", moved)
	}
	if it := byKey["new_model:fake-q/x-2"]; it.State != core.InboxDismissed || it.Vendor != "fake-q" {
		t.Errorf("the dismissed item: %+v", it)
	}
	if it := byKey["new_model:fake-z/x-3"]; it.State != core.InboxDismissed {
		t.Errorf("the stored item under the new key: %+v", it)
	}
	if _, ok := byKey["new_model:fake-q/x-3"]; ok {
		t.Errorf("the open item whose new key was stored is still stored: %+v", got)
	}
	if it := byKey["new_model:fake-a/x-1"]; it.State != core.InboxOpen || it.Vendor != "fake-a" {
		t.Errorf("another vendor's item: %+v", it)
	}
}
