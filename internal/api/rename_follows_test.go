// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestPicksFollowARenamedOperation: a caller that manages picks with an operation's old name keeps working: the
// put stores the pick under the new name, the list and the delete find it, and each answer says the name moved.
func TestPicksFollowARenamedOperation(t *testing.T) {
	srv := newPickSlice(t)
	if code, _, raw := rename(t, srv, "operation", "support.pickable", "support.choosy", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	const note = "operation support.pickable is now support.choosy"
	resp, body := putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note ||
		!strings.Contains(string(body), `"operation":"support.choosy"`) {
		t.Fatalf("put under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "operation=support.pickable"); len(got) != 1 || got[0].Operation != "support.choosy" || got[0].Model != "alt-1" {
		t.Fatalf("list under the old name: %+v", got)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/picks?operation=support.pickable", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note {
		t.Fatalf("the list's header: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	// A dry run reads the same snapshot: it finds the pick under the new name and deletes nothing.
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2&dry_run=true", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note ||
		!strings.Contains(string(body), `"name":"operation=support.choosy tenant=t2"`) {
		t.Fatalf("dry-run delete under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note {
		t.Fatalf("delete under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "operation=support.choosy"); len(got) != 0 {
		t.Fatalf("the pick is still stored: %+v", got)
	}
	// The current name carries no note.
	resp, body = putPick(t, srv, "", `{"operation":"support.choosy","tenant":"t2","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != "" {
		t.Fatalf("put under the new name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
}

// TestPicksFollowARenamedGroup: a group pick named by the group's old name is stored, listed and deleted under its
// new name.
func TestPicksFollowARenamedGroup(t *testing.T) {
	srv := newPickSlice(t)
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"alt-1"}]}}}`, "--reason", "test")
	if code, _, raw := rename(t, srv, "group", "support", "help", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	const note = "group support is now help"
	resp, body := putPick(t, srv, "", `{"group":"support","tenant":"t7","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note || !strings.Contains(string(body), `"group":"help"`) {
		t.Fatalf("put under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "group=support"); len(got) != 1 || got[0].Group != "help" {
		t.Fatalf("list under the old name: %+v", got)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?group=support&tenant=t7", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note {
		t.Fatalf("delete under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "group=help"); len(got) != 0 {
		t.Fatalf("the pick is still stored: %+v", got)
	}
}

// TestOpenBatchJobFollowsARenamedOperation: a job created before its operation is renamed, still taking rows, takes
// rows after it, answers the new name and starts.
func TestOpenBatchJobFollowsARenamedOperation(t *testing.T) {
	srv, _ := filesServer(t)
	resp, body := srv.Do(t, "POST", "/v1/batch/jobs", `{"spec":{"operation":"support.reply"},"rows":[`+plainChatRow("a")+"]}")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var job struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &job); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := rename(t, srv, "operation", "support.reply", "support.answer", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if resp, body = srv.Do(t, "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+plainChatRow("b")+"]}"); resp.StatusCode != http.StatusOK {
		t.Fatalf("add rows after the rename: %d %s", resp.StatusCode, body)
	}
	if resp, body = srv.Do(t, "GET", "/v1/batch/jobs/"+job.ID, ""); resp.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), `"operation":"support.answer"`) {
		t.Fatalf("the job after the rename: %d %s", resp.StatusCode, body)
	}
	if resp, body = srv.Do(t, "POST", "/v1/batch/jobs/"+job.ID+"/start", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("start after the rename: %d %s", resp.StatusCode, body)
	}
}

// TestEvalSideFollowsARenamedOperation: the operation's dataset takes its new name, and the runs list filtered by
// the new name, or the old one, lists the runs made before the rename, under the new name.
func TestEvalSideFollowsARenamedOperation(t *testing.T) {
	e := rtEnv(t, 2)
	e.Put(t, core.KindOperation, "support.classify", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "intents", "support.classify", evaltest.Cases(2)...)
	e.Put(t, core.KindSuite, "intents", core.SuiteSpec{Operation: "support.classify", Dataset: "intents",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})
	before := e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})
	if code, _, raw := rename(t, e.Srv, "operation", "support.classify", "support.triage", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/datasets/intents", "")
	dsWant(t, "the dataset", resp, body, http.StatusOK, `"operation":"support.triage"`)
	for _, q := range []string{"support.triage", "support.classify"} {
		resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation="+q, "")
		dsWant(t, "runs of "+q, resp, body, http.StatusOK)
		page := dsDecode[rtListItems](t, body)
		if len(page.Runs) != 1 || page.Runs[0].ID != before.ID || page.Runs[0].Operation != "support.triage" {
			t.Fatalf("runs of %s: %s, want run %s under support.triage", q, body, before.ID)
		}
	}
	// The run itself is history: its specs keep the name it ran with.
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+before.ID, "")
	var run core.EvalRun
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &run) != nil || run.Specs.Suite.Operation != "support.classify" {
		t.Fatalf("the run before the rename: %d %s, want its specs under support.classify", resp.StatusCode, body)
	}
	// A run made after the rename lists under the same name, and the unfiltered list answers the current name too.
	after := e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.triage", "")
	dsWant(t, "runs after the rename", resp, body, http.StatusOK)
	if page := dsDecode[rtListItems](t, body); len(page.Runs) != 2 || page.Runs[0].ID != after.ID || page.Runs[1].ID != before.ID {
		t.Fatalf("runs after the rename: %s, want %s then %s", body, after.ID, before.ID)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?suite=intents", "")
	dsWant(t, "the suite's runs", resp, body, http.StatusOK)
	for _, run := range dsDecode[rtListItems](t, body).Runs {
		if run.Operation != "support.triage" {
			t.Fatalf("the suite's runs: %s, want every run under support.triage", body)
		}
	}
	// Another operation's filter does not take these runs.
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.reply", "")
	dsWant(t, "runs of support.reply", resp, body, http.StatusOK)
	if page := dsDecode[rtListItems](t, body); len(page.Runs) != 0 {
		t.Fatalf("runs of support.reply: %s, want none", body)
	}
}

// TestRenameVendorKeepsNewModelItem: an open new_model item about a renamed vendor is open under the vendor's new
// name after the next vendors check, as the docs say. The check opens new_model items only for ids first listed
// since its last run, and the vendor's listings keep their first time when they move, so it never opens one again.
func TestRenameVendorKeepsNewModelItem(t *testing.T) {
	srv, v := vendorSlice(t)
	items := func() []core.InboxItem {
		t.Helper()
		got, err := srv.Store.ListInboxItems(context.Background(), core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxNewModel}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	setList(v, "small-1")
	srv.syncCLI(t, "vendors")
	srv.clock.Add(time.Minute)
	setList(v, "small-1", "swift-1")
	srv.syncCLI(t, "vendors")
	if got := items(); len(got) != 1 || got[0].ID != "new_model:fake-a/swift-1" || got[0].State != core.InboxOpen {
		t.Fatalf("before the rename: %+v", got)
	}
	// The item stays open over one more check, so swift-1 is no longer an id the next check sees as new.
	srv.clock.Add(time.Minute)
	srv.syncCLI(t, "vendors")
	if code, _, raw := rename(t, srv.Server, "vendor", "fake-a", "fake-c", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	srv.clock.Add(time.Minute)
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("check after the rename: %+v", res.Runs)
	}
	var open []core.InboxItem
	for _, it := range items() {
		if it.State == core.InboxOpen {
			open = append(open, it)
		}
	}
	if len(open) != 1 || open[0].ID != "new_model:fake-c/swift-1" || open[0].Vendor != "fake-c" || open[0].VendorModel != "swift-1" ||
		open[0].Subject.Name != "fake-c" || !strings.HasPrefix(open[0].Title, "fake-c lists swift-1") {
		t.Fatalf("after the rename: %+v, want new_model:fake-c/swift-1 open", open)
	}
	// Add model reads the listing that moved with the vendor.
	if a := actOK(t, srv.Server, "", "new_model:fake-c/swift-1", core.InboxActAddModel); a.Item.State != core.InboxApplied || a.Item.NewModel == "" {
		t.Fatalf("add_model on the moved item: %+v", a)
	}
}

// TestRenameModelMovesItsPriceItem: an open price item about a renamed model is open under the model's new name, and
// Apply price on it writes the new price to the renamed model; an applied item keeps the old name as history.
func TestRenameModelMovesItsPriceItem(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	const open, applied, moved = "price_change:small-1:fake-a:000000000001", "price_change:small-1:fake-a:000000000002",
		"price_change:small-9:fake-a:000000000001"
	storeItem(t, srv, priceItem(open, core.Price{Input: 0.5, Output: 1.5}, core.InboxActApplyPrice, core.InboxActDismiss))
	done := priceItem(applied, core.Price{Input: 0.4, Output: 1.2}, core.InboxActUndo)
	done.State = core.InboxApplied
	storeItem(t, srv, done)
	if code, _, raw := rename(t, srv, "model", "small-1", "small-9", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	items, err := srv.Store.ListInboxItems(context.Background(), core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxPriceChange}})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]core.InboxItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if it, ok := byID[moved]; !ok || it.State != core.InboxOpen || it.Model != "small-9" || it.Subject.Name != "small-9" ||
		it.Title != "fake-a lowered the price of small-9." {
		t.Fatalf("the moved item: %+v (of %v)", it, items)
	}
	if _, ok := byID[open]; ok {
		t.Fatalf("the open item is still stored under the old name: %v", items)
	}
	if it, ok := byID[applied]; !ok || it.State != core.InboxApplied || it.Model != "small-1" || it.Subject.Name != "small-1" {
		t.Fatalf("the applied item: %+v, want it kept as history under small-1", it)
	}
	a := actOK(t, srv, "", moved, core.InboxActApplyPrice)
	if a.Item.State != core.InboxApplied || len(a.Changes) != 1 || a.Changes[0].Name != "small-9" {
		t.Fatalf("apply_price on the moved item: %+v", a)
	}
	if _, spec := modelObject(t, srv, "small-9"); entryPrice(t, spec, "fake-a") == nil || entryPrice(t, spec, "fake-a").Output != 1.5 {
		t.Fatalf("small-9's fake-a price: %+v", spec.Route)
	}
}

// TestVendorFormerNameAfterDelete: a vendor's former name says what it was renamed to only while that vendor
// exists; once it is deleted the name is free, and a new vendor under it is its own.
func TestVendorFormerNameAfterDelete(t *testing.T) {
	srv := servertest.Start(t)
	const spec = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	srv.MustCLI(t, "set", "vendor", "fake-x", "--spec", spec, "--reason", "test")
	if code, _, raw := rename(t, srv, "vendor", "fake-x", "fake-y", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-x", "")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "vendor fake-x does not exist: it was renamed to fake-y") {
		t.Fatalf("the former name while fake-y exists: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "delete", "vendor", "fake-y", "--reason", "test")
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-x", "")
	if resp.StatusCode != http.StatusNotFound || strings.Contains(string(body), "renamed") {
		t.Fatalf("the former name once fake-y is deleted: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "set", "vendor", "fake-x", "--spec", spec, "--reason", "test")
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-x", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), "former_names") {
		t.Fatalf("the new fake-x: %d %s", resp.StatusCode, body)
	}
}
