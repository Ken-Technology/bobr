// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

type actAnswer struct {
	Item     core.InboxItem     `json:"item"`
	Changes  []core.Change      `json:"changes"`
	Warnings []core.CheckResult `json:"warnings"`
}

// inboxAct posts one action; header pairs go to srv.Do.
func inboxAct(t *testing.T, srv *servertest.Server, query, id, action string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/admin/v1/inbox/act"+query, `{"id":"`+id+`","action":"`+action+`"}`, header...)
}

// actOK posts one action and decodes its 200 answer.
func actOK(t *testing.T, srv *servertest.Server, query, id, action string, header ...string) actAnswer {
	t.Helper()
	resp, body := inboxAct(t, srv, query, id, action, header...)
	var a actAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &a) != nil || a.Changes == nil || a.Warnings == nil {
		t.Fatalf("act %s %s: %d %s", action, id, resp.StatusCode, body)
	}
	return a
}

func storeItem(t *testing.T, srv *servertest.Server, it core.InboxItem) {
	t.Helper()
	if _, added, err := srv.Store.AddInboxItem(context.Background(), srv.Project, it); err != nil || !added {
		t.Fatalf("add %s: %v %v", it.ID, added, err)
	}
}

func modelObject(t *testing.T, srv *servertest.Server, name string) (core.Object, core.ModelSpec) {
	t.Helper()
	var obj core.Object
	var spec core.ModelSpec
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/"+name, "")
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &obj) != nil || json.Unmarshal(obj.Spec, &spec) != nil {
		t.Fatalf("model %s: %d %s", name, resp.StatusCode, body)
	}
	return obj, spec
}

// entryPrice is the own price of spec's first route entry at vendor; nil when it bills at the model's.
func entryPrice(t *testing.T, spec core.ModelSpec, vendor string) *core.Price {
	t.Helper()
	for _, tier := range spec.Route {
		for _, v := range tier.Vendors {
			if v.Vendor == vendor {
				return v.Price
			}
		}
	}
	t.Fatalf("no route entry at %s", vendor)
	return nil
}

func priceItem(id string, after core.Price, actions ...string) core.InboxItem {
	return core.InboxItem{ID: id, Kind: core.InboxPriceChange, Title: "fake-a lowered the price of small-1.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: actions, Vendor: "fake-a", Model: "small-1",
		PriceBefore: &core.Price{Input: 1, Output: 2}, PriceAfter: &after}
}

func TestInboxActPrice(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	const id1, id2, id3 = "price_change:small-1:fake-a:000000000001", "price_change:small-1:fake-a:000000000002", "price_change:small-1:fake-a:000000000003"
	storeItem(t, srv, priceItem(id1, core.Price{Input: 0.5, Output: 1.5}, core.InboxActApplyPrice, core.InboxActFollowPrice, core.InboxActDismiss))

	// A dry run answers the item as it would be, and writes nothing.
	a := actOK(t, srv, "?dry_run=true", id1, "apply_price")
	if a.Item.State != core.InboxApplied {
		t.Fatalf("dry run item: %+v", a.Item)
	}
	if _, spec := modelObject(t, srv, "small-1"); entryPrice(t, spec, "fake-a") != nil {
		t.Fatalf("the dry run wrote: %+v", spec.Route)
	}
	if p := inboxList(t, srv, "?kind=price_change"); !slices.Equal(inboxIDs(p.Items), []string{id1}) {
		t.Fatalf("the dry run moved the item: %v", inboxIDs(p.Items))
	}

	// apply_price with no note: only fake-a's bill changes, the price stays set by a person, and the change says why.
	a = actOK(t, srv, "", id1, "apply_price")
	if a.Item.State != core.InboxApplied || len(a.Changes) != 1 || !slices.Equal(a.Item.ChangeIDs, []int64{a.Changes[0].ID}) ||
		a.Changes[0].Reason != "apply the new fake-a price to small-1 (from the inbox)" || !slices.Equal(a.Item.Actions, []string{core.InboxActUndo}) {
		t.Fatalf("apply_price: %+v", a)
	}
	_, spec := modelObject(t, srv, "small-1")
	if p := entryPrice(t, spec, "fake-a"); p == nil || p.Input != 0.5 || p.Output != 1.5 || p.Source != "" {
		t.Fatalf("fake-a's price: %+v", p)
	}
	if p := entryPrice(t, spec, "fake-b"); p != nil || spec.Price.Input != 1 || spec.Price.Output != 2 {
		t.Fatalf("fake-b's bill changed: %+v %+v", p, spec.Price)
	}
	// A second apply is a conflict.
	resp, body := inboxAct(t, srv, "", id1, "apply_price")
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "`+id1+`" is applied: apply_price takes an item that is open`)

	// follow_price by a change key, with a note: the price is marked catalog and the note is kept.
	storeItem(t, srv, priceItem(id2, core.Price{Input: 0.4, Output: 1.2}, core.InboxActApplyPrice, core.InboxActFollowPrice, core.InboxActDismiss))
	changer, _ := rolesNewKey(t, srv, "inbox-changer", core.RoleChange)
	resp, body = inboxAct(t, srv, "", id2, "follow_price", "Authorization", "Bearer "+changer)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "X-Bobr-On-Behalf-Of is required for a change key: name the person or issue the change is for")
	a = actOK(t, srv, "", id2, "follow_price", rolesAs(changer, core.HeaderReason, "keep small-1 current")...)
	if a.Changes[0].Reason != "keep small-1 current" || a.Changes[0].OnBehalfOf != "OPS-1" || a.Item.ResolvedBy != "inbox-changer" {
		t.Fatalf("follow_price: %+v", a)
	}
	obj, spec := modelObject(t, srv, "small-1")
	if p := entryPrice(t, spec, "fake-a"); p == nil || p.Input != 0.4 || p.Source != "catalog" {
		t.Fatalf("followed price: %+v", p)
	}

	// An automatic apply, undone: the old spec comes back, the item reads undone and never opens again.
	before := obj.Spec
	next, _ := modelcat.WithPrice(spec, "fake-a", core.Price{Input: 0.3, Output: 0.9, Source: "catalog"})
	raw, _ := json.Marshal(next)
	v := obj.Version
	_, ch, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: "small-1", Spec: raw,
		Reason: "follow the fake-a price of small-1", Actor: "catalog", ActorKind: "system", ExpectedVersion: &v})
	if err != nil {
		t.Fatal(err)
	}
	auto := priceItem(id3, core.Price{Input: 0.3, Output: 0.9}, core.InboxActUndo)
	auto.State, auto.ChangeIDs = core.InboxAutoApplied, []int64{ch.ID}
	storeItem(t, srv, auto)
	if p := inboxList(t, srv, "?state=auto_applied&kind=price_change"); !slices.Equal(inboxIDs(p.Items), []string{id3}) || p.Counts.AutoApplied < 1 {
		t.Fatalf("auto_applied list: %v %+v", inboxIDs(p.Items), p.Counts)
	}
	a = actOK(t, srv, "", id3, "undo")
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 || a.Changes[0].RevertOf == nil || *a.Changes[0].RevertOf != ch.ID ||
		a.Changes[0].Reason != "undo fake-a lowered the price of small-1 (from the inbox)" || len(a.Item.Actions) != 0 {
		t.Fatalf("undo: %+v", a)
	}
	if obj, _ := modelObject(t, srv, "small-1"); !sameJSON(t, decodeAny(t, obj.Spec), string(before)) {
		t.Fatalf("undo did not restore the spec: %s", obj.Spec)
	}
	if got, added, _ := srv.Store.AddInboxItem(ctx, srv.Project, priceItem(id3, core.Price{Input: 0.3, Output: 0.9})); added || got.State != core.InboxUndone {
		t.Fatalf("the undone item opened again: %+v", got)
	}
}

// Two automatic price items of one model, one per vendor, hold the one change that applied both. Undoing one reverts
// that change and marks both undone. An item whose change was reverted outside the inbox answers conflict.
func TestInboxActUndoShared(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	obj, spec := modelObject(t, srv, "small-1")
	both, _ := modelcat.WithPrice(spec, "fake-a", core.Price{Input: 0.5, Output: 1.5, Source: "catalog"})
	both, _ = modelcat.WithPrice(both, "fake-b", core.Price{Input: 0.6, Output: 1.6, Source: "catalog"})
	raw, _ := json.Marshal(both)
	v := obj.Version
	_, ch, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: "small-1", Spec: raw,
		Reason: "follow the catalog prices of small-1", Actor: "catalog", ActorKind: "system", ExpectedVersion: &v})
	if err != nil {
		t.Fatal(err)
	}
	const idA, idB, idC = "price_change:small-1:fake-a:00000000000a", "price_change:small-1:fake-b:00000000000b", "price_change:small-1:fake-a:00000000000c"
	itA := priceItem(idA, core.Price{Input: 0.5, Output: 1.5}, core.InboxActUndo)
	itB := priceItem(idB, core.Price{Input: 0.6, Output: 1.6}, core.InboxActUndo)
	itB.Vendor, itB.Title = "fake-b", "fake-b lowered the price of small-1."
	for _, it := range []core.InboxItem{itA, itB} {
		it.State, it.ChangeIDs = core.InboxAutoApplied, []int64{ch.ID}
		storeItem(t, srv, it)
	}

	// Undoing one reverts the shared change once, and both items read undone.
	a := actOK(t, srv, "", idA, "undo")
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 || a.Changes[0].RevertOf == nil || *a.Changes[0].RevertOf != ch.ID {
		t.Fatalf("undo: %+v", a)
	}
	if got, _ := modelObject(t, srv, "small-1"); !sameJSON(t, decodeAny(t, got.Spec), string(obj.Spec)) {
		t.Fatalf("undo did not restore the spec: %s", got.Spec)
	}
	undone := inboxIDs(inboxList(t, srv, "?state=undone&kind=price_change").Items)
	slices.Sort(undone)
	if !slices.Equal(undone, []string{idA, idB}) {
		t.Fatalf("undone: %v", undone)
	}
	if p := inboxList(t, srv, "?state=auto_applied&kind=price_change"); len(p.Items) != 0 {
		t.Fatalf("still applied automatically: %v", inboxIDs(p.Items))
	}
	resp, body := inboxAct(t, srv, "", idB, "undo")
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "`+idB+`" is undone: undo takes an item that is auto_applied or applied`)

	// A change reverted outside the inbox: undo answers conflict, writes nothing and leaves the item as it was.
	obj, spec = modelObject(t, srv, "small-1")
	next, _ := modelcat.WithPrice(spec, "fake-a", core.Price{Input: 0.3, Output: 0.9, Source: "catalog"})
	raw, _ = json.Marshal(next)
	v = obj.Version
	_, ch2, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: "small-1", Spec: raw,
		Reason: "follow the fake-a price of small-1", Actor: "catalog", ActorKind: "system", ExpectedVersion: &v})
	if err != nil {
		t.Fatal(err)
	}
	itC := priceItem(idC, core.Price{Input: 0.3, Output: 0.9}, core.InboxActUndo)
	itC.State, itC.ChangeIDs = core.InboxAutoApplied, []int64{ch2.ID}
	storeItem(t, srv, itC)
	if resp, body := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", ch2.ID), "", core.HeaderReason, "put the price back"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revert: %d %s", resp.StatusCode, body)
	}
	before, _ := modelObject(t, srv, "small-1")
	resp, body = inboxAct(t, srv, "", idC, "undo")
	wantError(t, resp, body, http.StatusConflict, "conflict",
		fmt.Sprintf(`change %d of inbox item "%s" was already reverted; there is nothing to undo`, ch2.ID, idC))
	if after, _ := modelObject(t, srv, "small-1"); after.Version != before.Version {
		t.Fatalf("the refused undo wrote: version %d, then %d", before.Version, after.Version)
	}
	if p := inboxList(t, srv, "?state=auto_applied&kind=price_change"); !slices.Equal(inboxIDs(p.Items), []string{idC}) {
		t.Fatalf("auto_applied: %v", inboxIDs(p.Items))
	}
}

// An undo refuses when something changed the object after the item's change and was not put back: writing back what
// the change replaced would undo that too. Undoing the later item first, then the earlier one, works. An item that
// created a model a person deleted since undoes with nothing to write.
func TestInboxActUndoRefusesALaterChange(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	put := func(name, reason string, edit func(*core.ModelSpec)) *core.Change {
		t.Helper()
		obj, spec := modelObject(t, srv, name)
		edit(&spec)
		raw, _ := json.Marshal(spec)
		v := obj.Version
		_, ch, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: name, Spec: raw,
			Reason: reason, Actor: "catalog", ActorKind: "system", ExpectedVersion: &v})
		if err != nil || ch == nil {
			t.Fatalf("put %s: %v", reason, err)
		}
		return ch
	}
	original, _ := modelObject(t, srv, "small-1")
	first := put("small-1", "follow the fake-a price of small-1", func(s *core.ModelSpec) {
		*s, _ = modelcat.WithPrice(*s, "fake-a", core.Price{Input: 0.5, Output: 1.5, Source: "catalog"})
	})
	second := put("small-1", "apply the new limits of small-1", func(s *core.ModelSpec) { s.Capabilities.ContextWindow = 1_000_000 })
	const day1, day2 = "price_change:small-1:fake-a:0000000000d1", "limits_change:small-1:0000000000d2"
	auto := priceItem(day1, core.Price{Input: 0.5, Output: 1.5}, core.InboxActUndo)
	auto.State, auto.ChangeIDs = core.InboxAutoApplied, []int64{first.ID}
	storeItem(t, srv, auto)
	limits := core.InboxItem{ID: day2, Kind: core.InboxLimitsChange, Title: "The catalog raised small-1's context window.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActUndo}, Model: "small-1",
		State: core.InboxAutoApplied, ChangeIDs: []int64{second.ID}}
	storeItem(t, srv, limits)

	// Undoing day 1 would drop day 2's context window too: refused, nothing written, the item stays applied.
	before, _ := modelObject(t, srv, "small-1")
	resp, body := inboxAct(t, srv, "", day1, "undo")
	wantError(t, resp, body, http.StatusConflict, "conflict", fmt.Sprintf(
		`model small-1 changed after change %d (change %d is newer): undoing inbox item "%s" would undo that too; revert change %d from History to undo both`,
		first.ID, second.ID, day1, first.ID))
	if after, _ := modelObject(t, srv, "small-1"); after.Version != before.Version {
		t.Fatalf("the refused undo wrote: version %d, then %d", before.Version, after.Version)
	}
	if p := inboxList(t, srv, "?state=auto_applied&kind=price_change"); !slices.Equal(inboxIDs(p.Items), []string{day1}) {
		t.Fatalf("auto_applied: %v", inboxIDs(p.Items))
	}

	// Day 2 first, then day 1: each puts back only what it replaced, and the model is as it was.
	actOK(t, srv, "", day2, "undo")
	actOK(t, srv, "", day1, "undo")
	if got, _ := modelObject(t, srv, "small-1"); !sameJSON(t, decodeAny(t, got.Spec), string(original.Spec)) {
		t.Fatalf("after both undos: %s", got.Spec)
	}

	// An item that created a model a person deleted since: nothing to put back, and the undo goes through.
	_, spec := modelObject(t, srv, "small-1")
	raw, _ := json.Marshal(spec)
	zero := int64(0)
	_, created, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: "small-1-copy", Spec: raw,
		Reason: "add small-1-copy", Actor: "catalog", ActorKind: "system", ExpectedVersion: &zero})
	if err != nil {
		t.Fatal(err)
	}
	copyObj, _ := modelObject(t, srv, "small-1-copy")
	v := copyObj.Version
	if _, _, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: "small-1-copy", Delete: true,
		Reason: "not needed", Actor: "ana@example.com", ActorKind: "user", ExpectedVersion: &v}); err != nil {
		t.Fatal(err)
	}
	added := core.InboxItem{ID: "new_model:fake-a/small-1-copy", Kind: core.InboxNewModel, Title: "fake-a lists small-1-copy.",
		Subject: core.InboxRef{Kind: "vendor", Name: "fake-a"}, Actions: []string{core.InboxActUndo}, Vendor: "fake-a",
		VendorModel: "small-1-copy", State: core.InboxAutoApplied, ChangeIDs: []int64{created.ID}}
	storeItem(t, srv, added)
	if a := actOK(t, srv, "", added.ID, "undo"); a.Item.State != core.InboxUndone || len(a.Changes) != 0 {
		t.Fatalf("undo of a deleted create: %+v", a)
	}
}

func TestInboxActAddModel(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	if _, err := srv.Store.PutListings(ctx, srv.Project, "fake-a", []core.Listing{
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1"},
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1-1214"},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const id = "new_version:fake-a/small-1-1214:small-1"
	storeItem(t, srv, core.InboxItem{ID: id, Kind: core.InboxNewVersion, Title: "fake-a lists small-1-1214, a newer version of small-1.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss},
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"})

	a := actOK(t, srv, "", id, "add_model")
	if a.Item.State != core.InboxApplied || a.Item.NewModel != "small-1-1214" || a.Item.PriceConfirmed == nil || *a.Item.PriceConfirmed ||
		len(a.Changes) != 1 || a.Changes[0].Reason != "add small-1-1214 from fake-a (from the inbox)" ||
		!slices.Equal(a.Item.Actions, []string{core.InboxActReviewSwitch, core.InboxActUndo}) {
		t.Fatalf("add_model: %+v", a)
	}
	_, spec := modelObject(t, srv, "small-1-1214")
	if len(spec.Route) != 1 || len(spec.Route[0].Vendors) != 1 || spec.Route[0].Vendors[0].Vendor != "fake-a" ||
		spec.Route[0].Vendors[0].VendorModel != "small-1-1214" || spec.Price.Source != "carried" || spec.Price.Input != 1 {
		t.Fatalf("small-1-1214: %+v", spec)
	}
	if p := inboxList(t, srv, "?state=applied&kind=new_version"); len(p.Items) != 1 || p.Items[0].NewModel != "small-1-1214" {
		t.Fatalf("applied list: %+v", p.Items)
	}
	resp, body := inboxAct(t, srv, "", id, "add_model")
	wantError(t, resp, body, http.StatusConflict, "conflict", "")

	// Undo of an added model deletes it.
	a = actOK(t, srv, "", id, "undo")
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 {
		t.Fatalf("undo: %+v", a)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("small-1-1214 still exists: %d", resp.StatusCode)
	}

	// A model the vendor no longer lists: conflict, and the item stays open.
	const gone = "new_model:fake-a/large-1"
	storeItem(t, srv, core.InboxItem{ID: gone, Kind: core.InboxNewModel, Title: "fake-a lists large-1.",
		Subject: core.InboxRef{Kind: "vendor", Name: "fake-a"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
		Vendor: "fake-a", VendorModel: "large-1"})
	resp, body = inboxAct(t, srv, "", gone, "add_model")
	wantError(t, resp, body, http.StatusConflict, "conflict", "fake-a does not list large-1 now: bobr catalog listings --vendor fake-a shows what it lists")
	if p := inboxList(t, srv, "?kind=new_model"); !slices.Equal(inboxIDs(p.Items), []string{gone}) {
		t.Fatalf("open new_model items: %v", inboxIDs(p.Items))
	}
}

func TestInboxActFamilyMove(t *testing.T) {
	m := startMove(t, "latest", nil)
	m.MustCLI(t, "set", "operation", "support.family", "--spec", `{"group": "support", "type": "chat", "settings": {"model": "swift"}}`,
		"--reason", "r")
	setList(m.a, "swift-1", "swift-2")
	m.vendorsRun(t)
	setList(m.a, "swift-1", "swift-2", "swift-3")
	m.vendorsRun(t)
	moves := m.moves(t, "swift")
	if len(moves) == 0 || moves[0].Status != "moved" || moves[0].Trigger != "catalog" {
		t.Fatalf("moves: %+v", moves)
	}
	id := fmt.Sprintf("family_move:%d", moves[0].ID)

	p := inboxList(t, m.Server, "?state=auto_applied&kind=family_move")
	if len(p.Items) != 1 {
		t.Fatalf("items: %+v", p.Items)
	}
	it := p.Items[0]
	// Touches come from where-used of the model the family now runs, so they name the family as well.
	if it.ID != id || it.Title != "swift moved from swift-2 to swift-3 on its own." || it.Subject != (core.InboxRef{Kind: "family", Name: "swift"}) ||
		!slices.Equal(it.Touches, []core.InboxRef{{Kind: "family", Name: "swift"}, {Kind: "operation", Name: "support.family"}}) ||
		!slices.Equal(it.Actions, []string{core.InboxActUndo}) ||
		!slices.Equal(it.ChangeIDs, []int64{moves[0].ChangeID}) {
		t.Fatalf("item: %+v", it)
	}

	// A locked family's move needs the admin role to undo, as the family routes do; the refusal writes nothing.
	if resp, body := m.Do(t, "PATCH", "/admin/v1/objects/family/swift", `{"patch":{"locked":true}}`, core.HeaderReason, "lock swift"); resp.StatusCode != http.StatusOK {
		t.Fatalf("lock: %d %s", resp.StatusCode, body)
	}
	changer, _ := rolesNewKey(t, m.Server, "inbox-changer", core.RoleChange)
	resp, body := inboxAct(t, m.Server, "", id, "undo", rolesAs(changer)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to family swift needs the admin role")
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-3" {
		t.Fatalf("the refused undo moved family swift to %s", got)
	}

	a := actOK(t, m.Server, "", id, "undo")
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 || a.Changes[0].Reason != "undo swift moved from swift-2 to swift-3 on its own (from the inbox)" ||
		!a.Item.UpdatedAt.After(a.Item.CreatedAt) || len(a.Item.Actions) != 0 {
		t.Fatalf("undo: %+v", a)
	}
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	if mv := m.moves(t, "swift"); mv[0].Status != "reverted" {
		t.Fatalf("move: %+v", mv[0])
	}
	if p := inboxList(t, m.Server, "?state=auto_applied&kind=family_move"); len(p.Items) != 0 {
		t.Fatalf("still listed: %+v", p.Items)
	}
	if p := inboxList(t, m.Server, "?state=undone&kind=family_move"); !slices.Equal(inboxIDs(p.Items), []string{id}) {
		t.Fatalf("undone list: %v", inboxIDs(p.Items))
	}
}

// A family move whose change was reverted outside the inbox can no longer be undone: the inbox stops listing it, an
// undo finds no item, and the family stays where the revert put it.
func TestInboxActFamilyMoveRevertedElsewhere(t *testing.T) {
	m := startMove(t, "latest", nil)
	setList(m.a, "swift-1", "swift-2")
	m.vendorsRun(t)
	setList(m.a, "swift-1", "swift-2", "swift-3")
	m.vendorsRun(t)
	moves := m.moves(t, "swift")
	if len(moves) == 0 || moves[0].Status != "moved" || moves[0].Trigger != "catalog" {
		t.Fatalf("moves: %+v", moves)
	}
	id := fmt.Sprintf("family_move:%d", moves[0].ID)
	if resp, body := m.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", moves[0].ChangeID), "", core.HeaderReason, "put swift back"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revert: %d %s", resp.StatusCode, body)
	}
	// The move can no longer be undone, so the inbox no longer lists it, and an undo finds no item.
	if p := inboxList(t, m.Server, "?state=auto_applied&kind=family_move"); len(p.Items) != 0 {
		t.Fatalf("a move put back elsewhere is still listed: %+v", p.Items)
	}
	resp, body := inboxAct(t, m.Server, "", id, "undo")
	wantError(t, resp, body, http.StatusNotFound, "not_found", fmt.Sprintf(`no inbox item "%s"`, id))
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
}

func TestInboxActRefusals(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	const id = "price_change:small-1:fake-a:000000000009"
	storeItem(t, srv, priceItem(id, core.Price{Input: 0.5, Output: 1.5}, core.InboxActApplyPrice, core.InboxActDismiss))

	resp, body := inboxAct(t, srv, "", id, "nope")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/inbox/act", `{"action":"apply_price"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "id is required")
	resp, body = inboxAct(t, srv, "", "price_change:nope", "apply_price")
	wantError(t, resp, body, http.StatusNotFound, "not_found", `no inbox item "price_change:nope"`)
	resp, body = inboxAct(t, srv, "", id, "follow_price")
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "`+id+`" does not offer follow_price; it offers apply_price, dismiss`)
	resp, body = inboxAct(t, srv, "", id, "undo")
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "`+id+`" is open: undo takes an item that is auto_applied or applied`)
	reader, _ := rolesNewKey(t, srv, "inbox-reader", core.RoleRead)
	resp, body = inboxAct(t, srv, "", id, "apply_price", "Authorization", "Bearer "+reader)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = inboxAct(t, srv, "", id, "apply_price", core.HeaderReason, strings.Repeat("a", 1001))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "X-Bobr-Reason must be at most 1000 bytes of valid UTF-8, with no control characters")
	if p := inboxList(t, srv, "?kind=price_change"); !slices.Equal(inboxIDs(p.Items), []string{id}) {
		t.Fatalf("a refusal moved the item: %v", inboxIDs(p.Items))
	}
}

// A dry run of an undo writes nothing and moves no item, the items that share its change included; a dry run of
// add_model creates no model and leaves its item open.
func TestInboxActDryRunWritesNothing(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	obj, spec := modelObject(t, srv, "small-1")
	next, _ := modelcat.WithPrice(spec, "fake-a", core.Price{Input: 0.5, Output: 1.5, Source: "catalog"})
	raw, _ := json.Marshal(next)
	v := obj.Version
	_, ch, err := srv.Store.Put(ctx, core.PutObject{Project: srv.Project, Kind: core.KindModel, Name: "small-1", Spec: raw,
		Reason: "follow the catalog prices of small-1", Actor: "catalog", ActorKind: "system", ExpectedVersion: &v})
	if err != nil {
		t.Fatal(err)
	}
	const idA, idB = "price_change:small-1:fake-a:0000000000d1", "price_change:small-1:fake-b:0000000000d2"
	for _, id := range []string{idA, idB} {
		it := priceItem(id, core.Price{Input: 0.5, Output: 1.5}, core.InboxActUndo)
		it.State, it.ChangeIDs = core.InboxAutoApplied, []int64{ch.ID}
		storeItem(t, srv, it)
	}
	written, _ := modelObject(t, srv, "small-1")

	a := actOK(t, srv, "?dry_run=true", idA, "undo")
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 || a.Changes[0].ID != 0 || a.Changes[0].RevertOf == nil ||
		*a.Changes[0].RevertOf != ch.ID || !slices.Equal(a.Item.ChangeIDs, []int64{ch.ID}) {
		t.Fatalf("dry run undo: %+v", a)
	}
	if got, _ := modelObject(t, srv, "small-1"); got.Version != written.Version {
		t.Fatalf("the dry run wrote: version %d, then %d", written.Version, got.Version)
	}
	got := inboxIDs(inboxList(t, srv, "?state=auto_applied&kind=price_change").Items)
	slices.Sort(got)
	if !slices.Equal(got, []string{idA, idB}) {
		t.Fatalf("the dry run moved an item: auto_applied %v", got)
	}

	if _, err := srv.Store.PutListings(ctx, srv.Project, "fake-a", []core.Listing{
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1"},
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1-1214"},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const nv = "new_version:fake-a/small-1-1214:small-1"
	storeItem(t, srv, core.InboxItem{ID: nv, Kind: core.InboxNewVersion, Title: "fake-a lists small-1-1214, a newer version of small-1.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"})
	a = actOK(t, srv, "?dry_run=true", nv, "add_model")
	if a.Item.State != core.InboxApplied || a.Item.NewModel != "small-1-1214" || len(a.Changes) != 1 || a.Changes[0].ID != 0 {
		t.Fatalf("dry run add_model: %+v", a)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the dry run created small-1-1214: %d", resp.StatusCode)
	}
	if p := inboxList(t, srv, "?kind=new_version"); !slices.Equal(inboxIDs(p.Items), []string{nv}) {
		t.Fatalf("the dry run moved the item: open %v", inboxIDs(p.Items))
	}
}

// add_model names the model as ModelFromListing does: when a model already has the id's name, <id>-<vendor>.
func TestInboxActAddModelNameTaken(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	obj, _ := modelObject(t, srv, "small-1")
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1-1214", `{"spec":`+string(obj.Spec)+`}`,
		core.HeaderReason, "take the name"); resp.StatusCode != http.StatusOK {
		t.Fatalf("put small-1-1214: %d %s", resp.StatusCode, body)
	}
	if _, err := srv.Store.PutListings(ctx, srv.Project, "fake-a", []core.Listing{
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1"},
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1-1214"},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const id = "new_version:fake-a/small-1-1214:small-1"
	storeItem(t, srv, core.InboxItem{ID: id, Kind: core.InboxNewVersion, Title: "fake-a lists small-1-1214, a newer version of small-1.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"})
	a := actOK(t, srv, "", id, "add_model")
	if a.Item.NewModel != "small-1-1214-fake-a" || len(a.Changes) != 1 || a.Changes[0].Name != "small-1-1214-fake-a" {
		t.Fatalf("add_model: %+v", a)
	}
	modelObject(t, srv, "small-1-1214-fake-a")
}

// add_model refuses an id a model already sends at the item's vendor: the item asks nothing any more, and adding it
// again would make a second model sending the same id.
func TestInboxActAddModelAlreadySent(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	if _, err := srv.Store.PutListings(ctx, srv.Project, "fake-a", []core.Listing{
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1"},
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1-1214"},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "set", "model", "small-1-1214", "--spec",
		`{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1-1214"}]}]}`, "--reason", "added by hand")
	const id = "new_version:fake-a/small-1-1214:small-1"
	storeItem(t, srv, core.InboxItem{ID: id, Kind: core.InboxNewVersion, Title: "fake-a lists small-1-1214, a newer version of small-1.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"})
	resp, body := inboxAct(t, srv, "", id, "add_model")
	if resp.StatusCode != http.StatusConflict ||
		!strings.Contains(string(body), "model small-1-1214 already sends small-1-1214 at fake-a: dismiss this item") {
		t.Fatalf("add_model: %d %s", resp.StatusCode, body)
	}
	if _, err := srv.Store.GetObject(ctx, srv.Project, core.KindModel, "small-1-1214-fake-a"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a second model was written: %v", err)
	}
}

// A change key undoes the move of a family that is not locked; a dry run of that undo leaves the family and the
// item as they were.
func TestInboxActFamilyMoveByChangeKey(t *testing.T) {
	m := startMove(t, "latest", nil)
	setList(m.a, "swift-1", "swift-2")
	m.vendorsRun(t)
	setList(m.a, "swift-1", "swift-2", "swift-3")
	m.vendorsRun(t)
	moves := m.moves(t, "swift")
	if len(moves) == 0 || moves[0].Status != "moved" || moves[0].Trigger != "catalog" {
		t.Fatalf("moves: %+v", moves)
	}
	id := fmt.Sprintf("family_move:%d", moves[0].ID)
	changer, _ := rolesNewKey(t, m.Server, "inbox-changer", core.RoleChange)

	a := actOK(t, m.Server, "?dry_run=true", id, "undo", rolesAs(changer)...)
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 || a.Changes[0].ID != 0 {
		t.Fatalf("dry run undo: %+v", a)
	}
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-3" {
		t.Fatalf("the dry run moved family swift to %s", got)
	}
	if mv := m.moves(t, "swift"); mv[0].Status != "moved" {
		t.Fatalf("the dry run marked the move: %+v", mv[0])
	}
	if p := inboxList(t, m.Server, "?state=auto_applied&kind=family_move"); !slices.Equal(inboxIDs(p.Items), []string{id}) {
		t.Fatalf("the dry run moved the item: auto_applied %v", inboxIDs(p.Items))
	}

	a = actOK(t, m.Server, "", id, "undo", rolesAs(changer)...)
	if a.Item.State != core.InboxUndone || len(a.Changes) != 1 || a.Changes[0].OnBehalfOf != "OPS-1" || a.Item.ResolvedBy != "inbox-changer" {
		t.Fatalf("undo: %+v", a)
	}
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
}

// The act route's note is optional, as on every audited write; a note that is given is still checked there too, and
// a write refused for it writes nothing.
func TestInboxActNoteCheckedElsewhere(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	obj, _ := modelObject(t, srv, "small-1")
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-2", `{"spec":`+string(obj.Spec)+`}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindModel, "small-1", 0, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes of small-1: %v %v", changes, err)
	}
	resp, body = srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", changes[0].ID), "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-2", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("small-2 was written with a refused note: %d", resp.StatusCode)
	}
}
