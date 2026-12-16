// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// A vendor lists a newer id, and the inbox shows a new version within one check, Review switch first.
func TestUpstreamNewVersionWithinOneCheck(t *testing.T) {
	srv, v := vendorSlice(t)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-1017"}]},
		{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`, "--reason", "send the dated id")
	setList(v, "small-1-1017")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("first check %+v", res.Runs)
	}
	items := func() []core.InboxItem {
		t.Helper()
		got, err := srv.Store.ListInboxItems(context.Background(), core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxNewVersion}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := items(); len(got) != 0 {
		t.Fatalf("before the newer id: %+v", got)
	}

	srv.clock.Add(time.Minute)
	setList(v, "small-1-1017", "small-1-1214")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("second check %+v", res.Runs)
	}
	got := items()
	if len(got) != 1 {
		t.Fatalf("after one check: %+v", got)
	}
	it := got[0]
	if it.ID != "new_version:fake-a/small-1-1214:small-1" || it.State != core.InboxOpen || !it.Guess || len(it.Actions) == 0 ||
		it.Actions[0] != core.InboxActReviewSwitch || it.VendorModel != "small-1-1214" || it.Model != "small-1" ||
		it.Title != "fake-a lists small-1-1214, which looks like a newer version of small-1 (a guess from its name)." {
		t.Errorf("item %+v", it)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != 404 {
		t.Errorf("ask added the model: %d", resp.StatusCode)
	}

	// The inbox a person reads shows it open, with what it touches and Review switch first.
	resp, body := srv.Do(t, "GET", "/admin/v1/inbox?kind=new_version", "")
	var page struct {
		Items []core.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /admin/v1/inbox: %d %s %v", resp.StatusCode, body, err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != it.ID || page.Items[0].State != core.InboxOpen ||
		!slices.Equal(page.Items[0].Actions, []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss}) ||
		!slices.Equal(page.Items[0].Touches, []core.InboxRef{{Kind: "operation", Name: "support.reply"}}) {
		t.Errorf("the inbox shows %s", body)
	}
}

// newVersionOpen runs the vendors source twice, as TestUpstreamNewVersionWithinOneCheck does, so that fake-a lists
// small-1-1214 as a newer version of small-1, and answers how the item stands.
func newVersionOpen(t *testing.T) (*catalogServer, func() core.InboxItem) {
	t.Helper()
	srv, v := vendorSlice(t)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1-1017"}]},
		{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`, "--reason", "send the dated id")
	setList(v, "small-1-1017")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("first check %+v", res.Runs)
	}
	srv.clock.Add(time.Minute)
	setList(v, "small-1-1017", "small-1-1214")
	item := func() core.InboxItem {
		t.Helper()
		got, err := srv.Store.ListInboxItems(context.Background(), core.InboxQuery{Project: srv.Project,
			Keys: []string{"new_version:fake-a/small-1-1214:small-1"}})
		if err != nil || len(got) != 1 {
			t.Fatalf("new_version item: %+v %v", got, err)
		}
		return got[0]
	}
	return srv, item
}

// upstreamModelState is one model's row of GET /admin/v1/upstream/models.
func upstreamModelState(t *testing.T, srv *catalogServer, model string) api.ModelUpstreamState {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/upstream/models", "")
	var ans api.ModelUpstreamStateList
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream models: %d %s", resp.StatusCode, body)
	}
	for _, s := range ans.Models {
		if s.Model == model {
			return s
		}
	}
	t.Fatalf("no %s in %s", model, body)
	return api.ModelUpstreamState{}
}

// A person's own edit that sends the offered id closes nothing by itself: the item stays open and its Add model
// refuses. The next catalog run closes it as bobr (upstream.close), and small-1 still reads behind while
// support.reply names it, with no item to open.
func TestUpstreamNewVersionClosesAtTheNextRun(t *testing.T) {
	srv, item := newVersionOpen(t)
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("second check %+v", res.Runs)
	}
	if it := item(); it.State != core.InboxOpen {
		t.Fatalf("after the check: %+v", it)
	}
	srv.MustCLI(t, "set", "model", "small-1-1214", "--spec",
		`{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1-1214"}]}]}`, "--reason", "added by hand")
	if it := item(); it.State != core.InboxOpen {
		t.Fatalf("a model write closed the item: %+v", it)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/inbox/act", `{"id":"new_version:fake-a/small-1-1214:small-1","action":"add_model"}`,
		core.HeaderReason, "t")
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "model small-1-1214 already sends small-1-1214 at fake-a") {
		t.Fatalf("add_model: %d %s", resp.StatusCode, body)
	}
	srv.clock.Add(time.Minute)
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("third check %+v", res.Runs)
	}
	if it := item(); it.State != core.InboxDismissed || it.ResolvedBy != "" {
		t.Fatalf("after the next run: %+v, want dismissed by bobr", it)
	}
	if s := upstreamModelState(t, srv, "small-1"); s.State != "newer_version" || s.ItemID != "" || s.Newer != "small-1-1214" ||
		s.Vendor != "fake-a" || s.NewModel != "small-1-1214" {
		t.Errorf("small-1 = %+v, want newer_version with no item and small-1-1214 to switch to", s)
	}
}

// Under "apply automatically", bobr adds the newer version as a model and files the item as applied automatically:
// small-1 reads behind, with no item to open and the added model to switch to, while support.reply still runs it.
func TestUpstreamNewVersionAddedAutomaticallyStaysBehind(t *testing.T) {
	srv, item := newVersionOpen(t)
	srv.MustCLI(t, "upstream", "set", "new_version", "auto", "--vendor", "fake-a")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("second check %+v", res.Runs)
	}
	if it := item(); it.State != core.InboxAutoApplied {
		t.Fatalf("item %+v, want auto_applied", it)
	}
	s := upstreamModelState(t, srv, "small-1")
	if s.State != "newer_version" || s.ItemID != "" || s.Newer != "small-1-1214" || s.Vendor != "fake-a" || s.NewModel == "" || s.NewModel == "small-1" {
		t.Fatalf("small-1 = %+v, want newer_version with no item and the added model", s)
	}
	if added := upstreamModelState(t, srv, s.NewModel); added.State != "up_to_date" {
		t.Errorf("%s = %+v, want up_to_date", s.NewModel, added)
	}
}

// Undoing the add that closed an item opens it again at the next catalog run: the id is offered again, and small-1
// reads behind with the item to open, as before the add.
func TestUpstreamNewVersionOpensAgainAfterAnUndo(t *testing.T) {
	srv, item := newVersionOpen(t)
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("second check %+v", res.Runs)
	}
	resp, body := srv.Do(t, "POST", upstreamPath, `{"models":[{"id":"small-1-1214","from":"small-1"},{"id":"small-1-1214","name":"small-1-b"}]}`)
	var added upstreamAdded
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &added) != nil || added.ChangeSet == nil || added.ChangeSet.ID == 0 {
		t.Fatalf("add: %d %s", resp.StatusCode, body)
	}
	if it := item(); it.State != core.InboxDismissed || it.ResolvedBy != "" {
		t.Fatalf("after the add: %+v, want dismissed by bobr", it)
	}
	srv.MustCLI(t, "audit", "undo-set", strconv.FormatInt(added.ChangeSet.ID, 10), "--reason", "not yet")
	srv.clock.Add(time.Minute)
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("third check %+v", res.Runs)
	}
	it := item()
	if it.State != core.InboxOpen || it.ResolvedBy != "" {
		t.Fatalf("after the undo and a run: %+v, want open again", it)
	}
	if s := upstreamModelState(t, srv, "small-1"); s.State != "newer_version" || s.ItemID != it.ID || s.NewModel != "" {
		t.Errorf("small-1 = %+v, want newer_version with its item", s)
	}
}
