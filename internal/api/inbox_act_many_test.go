// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

type actManyAnswer struct {
	Items     []core.InboxItem   `json:"items"`
	Changes   []core.Change      `json:"changes"`
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Warnings  []core.CheckResult `json:"warnings"`
}

// actMany posts picks as "id=action" pairs; header pairs go to srv.Do.
func actMany(t *testing.T, srv *servertest.Server, query string, picks []string, header ...string) (*http.Response, []byte) {
	t.Helper()
	acts := make([]map[string]string, 0, len(picks))
	for _, p := range picks {
		id, action, _ := strings.Cut(p, "=")
		acts = append(acts, map[string]string{"id": id, "action": action})
	}
	body, _ := json.Marshal(map[string]any{"acts": acts})
	return srv.Do(t, "POST", "/admin/v1/inbox/act-many"+query, string(body), header...)
}

func actManyOK(t *testing.T, srv *servertest.Server, query string, picks []string, header ...string) actManyAnswer {
	t.Helper()
	resp, body := actMany(t, srv, query, picks, header...)
	var a actManyAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &a) != nil || a.Changes == nil || a.Warnings == nil {
		t.Fatalf("act-many %v: %d %s", picks, resp.StatusCode, body)
	}
	return a
}

// actManyEnv is a project with three open items: a price change of small-1 at fake-a, a newer version small-1-1214
// that add_model copies from small-1, and a limits change of small-1.
func actManyEnv(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if _, err := srv.Store.PutListings(context.Background(), srv.Project, "fake-a", []core.Listing{
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1"},
		{Project: srv.Project, Vendor: "fake-a", VendorModel: "small-1-1214"},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	storeItem(t, srv, priceItem(manyPrice, core.Price{Input: 0.5, Output: 1.5}, core.InboxActApplyPrice, core.InboxActDismiss))
	storeItem(t, srv, core.InboxItem{ID: manyVersion, Kind: core.InboxNewVersion, Title: "fake-a lists small-1-1214, a newer version of small-1.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss},
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"})
	storeItem(t, srv, core.InboxItem{ID: manyLimits, Kind: core.InboxLimitsChange, Title: "The catalog raised small-1's max output.",
		Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Actions: []string{core.InboxActApplyLimits, core.InboxActDismiss}, Model: "small-1",
		Changes: []core.InboxChange{{Field: "max_output_tokens", Before: "", After: "64000"}}})
	return srv
}

const (
	manyPrice   = "price_change:small-1:fake-a:00000000000a"
	manyVersion = "new_version:fake-a/small-1-1214:small-1"
	manyLimits  = "limits_change:small-1:00000000000b"
)

func TestInboxActMany(t *testing.T) {
	srv := actManyEnv(t)
	picks := []string{manyPrice + "=apply_price", manyVersion + "=add_model"}

	// A dry run answers the set it would write and the items as they would be, and writes nothing.
	a := actManyOK(t, srv, "?dry_run=true", picks)
	if a.ChangeSet == nil || a.ChangeSet.ID != 0 || a.ChangeSet.Size != 2 || len(a.Changes) != 2 || a.Changes[0].ID != 0 ||
		len(a.Items) != 2 || a.Items[0].ID != manyPrice || a.Items[0].State != core.InboxApplied || a.Items[1].State != core.InboxApplied {
		t.Fatalf("dry run: %+v", a)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the dry run added small-1-1214: %d", resp.StatusCode)
	}
	if p := inboxList(t, srv, "?kind=price_change&kind=new_version"); len(p.Items) != 2 {
		t.Fatalf("the dry run moved items: %v", inboxIDs(p.Items))
	}

	// The write: one set with the note, each item applied with its own change.
	a = actManyOK(t, srv, "", picks, core.HeaderReason, "tidy small-1")
	if a.ChangeSet == nil || a.ChangeSet.ID == 0 || a.ChangeSet.Size != 2 || a.ChangeSet.Title != "Apply 2 inbox items" ||
		a.ChangeSet.Note != "tidy small-1" || len(a.Changes) != 2 {
		t.Fatalf("write: %+v", a)
	}
	for i, it := range a.Items {
		if it.State != core.InboxApplied || len(it.ChangeIDs) != 1 || it.ChangeIDs[0] != a.Changes[i].ID || a.Changes[i].Reason != "tidy small-1" {
			t.Errorf("item %d: %+v (change %+v)", i, it, a.Changes[i])
		}
	}
	if a.Items[1].NewModel != "small-1-1214" {
		t.Errorf("add_model's new model: %+v", a.Items[1])
	}
	if _, spec := modelObject(t, srv, "small-1"); entryPrice(t, spec, "fake-a") == nil {
		t.Fatalf("fake-a's price was not written: %+v", spec.Route)
	}
	if p := inboxList(t, srv, "?state=applied"); len(p.Items) != 2 {
		t.Fatalf("applied: %v", inboxIDs(p.Items))
	}

	// Applying an applied item again refuses.
	resp, body := actMany(t, srv, "", []string{manyPrice + "=apply_price"})
	wantError(t, resp, body, http.StatusConflict, "conflict", `inbox item "`+manyPrice+`" is applied: apply_price takes an item that is open`)

	// One undo reverts the set: both objects go back, and the items stay applied.
	if resp, body := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/change-sets/%d/revert", a.ChangeSet.ID), "", core.HeaderReason, "not yet"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revert: %d %s", resp.StatusCode, body)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("small-1-1214 is still there: %d", resp.StatusCode)
	}
	if _, spec := modelObject(t, srv, "small-1"); entryPrice(t, spec, "fake-a") != nil {
		t.Fatalf("fake-a's price is still written: %+v", spec.Route)
	}
	if p := inboxList(t, srv, "?state=applied"); len(p.Items) != 2 {
		t.Fatalf("after the revert: %v", inboxIDs(p.Items))
	}
}

// One pick, or picks of which one changes something, make no set: the item's own undo reverts it.
func TestInboxActManyOneChange(t *testing.T) {
	srv := actManyEnv(t)
	a := actManyOK(t, srv, "", []string{manyLimits + "=apply_limits"})
	if a.ChangeSet != nil || len(a.Changes) != 1 || len(a.Items) != 1 || a.Items[0].ChangeIDs[0] != a.Changes[0].ID ||
		a.Changes[0].Reason != "apply the new limits of small-1 (from the inbox)" {
		t.Fatalf("one change: %+v", a)
	}
	u := actOK(t, srv, "", manyLimits, "undo")
	if u.Item.State != core.InboxUndone || len(u.Changes) != 1 {
		t.Fatalf("undo: %+v", u)
	}
}

func TestInboxActManyRefusals(t *testing.T) {
	srv := actManyEnv(t)
	for _, tc := range []struct {
		name   string
		body   string
		status int
		code   string
		msg    string
	}{
		{"no picks", `{"acts":[]}`, http.StatusBadRequest, "invalid", "acts must list 1 to 200 items"},
		{"an id twice", `{"acts":[{"id":"` + manyPrice + `","action":"apply_price"},{"id":"` + manyPrice + `","action":"apply_price"}]}`,
			http.StatusBadRequest, "invalid", `acts lists "` + manyPrice + `" twice`},
		{"an action that is not a bulk one", `{"acts":[{"id":"` + manyPrice + `","action":"dismiss"}]}`,
			http.StatusBadRequest, "invalid", "action must be one of apply_price, follow_price, add_model, apply_limits"},
		{"an unknown item", `{"acts":[{"id":"price_change:nope","action":"apply_price"}]}`,
			http.StatusNotFound, "not_found", `no inbox item "price_change:nope"`},
		{"an action the item does not offer", `{"acts":[{"id":"` + manyPrice + `","action":"follow_price"}]}`,
			http.StatusConflict, "conflict", `inbox item "` + manyPrice + `" does not offer follow_price; it offers apply_price, dismiss`},
		{"two picks of one object", `{"acts":[{"id":"` + manyPrice + `","action":"apply_price"},{"id":"` + manyLimits + `","action":"apply_limits"}]}`,
			http.StatusBadRequest, "invalid", `inbox items "` + manyPrice + `" and "` + manyLimits + `" both change model small-1; tick one of them`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := srv.Do(t, "POST", "/admin/v1/inbox/act-many", tc.body)
			wantError(t, resp, body, tc.status, tc.code, tc.msg)
		})
	}
	many := make([]string, 201)
	for i := range many {
		many[i] = fmt.Sprintf("price_change:small-1:fake-a:%012d=apply_price", i)
	}
	resp, body := actMany(t, srv, "", many)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "acts must list 1 to 200 items")
	reader, _ := rolesNewKey(t, srv, "inbox-reader", core.RoleRead)
	resp, body = actMany(t, srv, "", []string{manyPrice + "=apply_price"}, "Authorization", "Bearer "+reader)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	// Nothing moved and nothing was written.
	if p := inboxList(t, srv, ""); len(p.Items) != 3 {
		t.Fatalf("a refusal moved items: %v", inboxIDs(p.Items))
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a refusal added small-1-1214: %d", resp.StatusCode)
	}
}

// A bulk apply waits for the project's inbox lock like any inbox write, then answers busy.
func TestInboxActManyWaitsForTheLock(t *testing.T) {
	srv := actManyEnv(t)
	unlock, ok, err := srv.Store.TryLock(context.Background(), core.InboxLock(srv.Project))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	defer unlock()
	resp, body := actMany(t, srv, "", []string{manyPrice + "=apply_price"})
	wantError(t, resp, body, http.StatusConflict, "conflict", "busy: another inbox change on project "+srv.Project+" is still running; try again")
	if !slices.Equal(inboxIDs(inboxList(t, srv, "?kind=price_change").Items), []string{manyPrice}) {
		t.Fatal("the refused write moved the price item")
	}
}

// A change key applies for the person it names: the set, each change and each item say who and for whom. With no
// note, each change says what its action did and the set has no note. A single act afterwards writes at once, in no
// set, as it did before act-many.
func TestInboxActManyByChangeKey(t *testing.T) {
	srv := actManyEnv(t)
	changer, _ := rolesNewKey(t, srv, "inbox-changer", core.RoleChange)

	// A change key names whom the change is for, as on act.
	resp, body := actMany(t, srv, "", []string{manyPrice + "=apply_price"}, "Authorization", "Bearer "+changer)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", core.HeaderOnBehalf+
		" is required for a change key: name the person or issue the change is for")

	a := actManyOK(t, srv, "", []string{manyPrice + "=apply_price", manyVersion + "=add_model"}, rolesAs(changer)...)
	if a.ChangeSet == nil || a.ChangeSet.OnBehalfOf != "OPS-1" || a.ChangeSet.Actor != "inbox-changer" || a.ChangeSet.Note != "" ||
		len(a.Changes) != 2 || len(a.Items) != 2 {
		t.Fatalf("set: %+v", a)
	}
	reasons := []string{"apply the new fake-a price to small-1 (from the inbox)", "add small-1-1214 from fake-a (from the inbox)"}
	for i, c := range a.Changes {
		if c.OnBehalfOf != "OPS-1" || c.Actor != "inbox-changer" || c.Reason != reasons[i] || c.ChangeSet == nil || *c.ChangeSet != a.ChangeSet.ID {
			t.Errorf("change %d: %+v", i, c)
		}
		if a.Items[i].ResolvedBy != "inbox-changer" {
			t.Errorf("item %d resolved by %q", i, a.Items[i].ResolvedBy)
		}
	}

	u := actOK(t, srv, "", manyLimits, "apply_limits")
	if len(u.Changes) != 1 || u.Changes[0].ID == 0 || u.Changes[0].ChangeSet != nil || u.Item.State != core.InboxApplied {
		t.Fatalf("act: %+v", u)
	}
	if _, spec := modelObject(t, srv, "small-1"); spec.Capabilities.MaxOutputTokens != 64000 || entryPrice(t, spec, "fake-a") == nil {
		t.Fatalf("small-1 after both: %+v", spec)
	}
}
