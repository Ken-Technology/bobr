// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Apply limits writes an open limits_change item's changes onto its model's capabilities in one audited write, with
// the server's own note when none is given, and the item reads applied with that change's id. Applying it again is a
// conflict.
func TestInboxApplyLimits(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	const id = "limits_change:small-1:0123456789ab"
	if _, _, err := srv.Store.AddInboxItem(ctx, "demo", core.InboxItem{ID: id, Kind: core.InboxLimitsChange,
		Title: "fake-a set the context window of small-1 to 200,000 tokens.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Vendor: "fake-a", Model: "small-1", Actions: []string{core.InboxActApplyLimits, core.InboxActDismiss},
		Changes: []core.InboxChange{{Field: "context_window", Before: "0", After: "200000"}, {Field: "tools", Before: "false", After: "true"}}}); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"` + id + `","action":"apply_limits"}`
	resp, raw := srv.Do(t, http.MethodPost, "/admin/v1/inbox/act", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("act: %d %s", resp.StatusCode, raw)
	}
	v := decode(t, raw)
	changes, _ := at(v, "changes").([]any)
	if at(v, "item", "state") != core.InboxApplied || len(changes) != 1 {
		t.Fatalf("act answered %s, want the item applied with one change", raw)
	}
	if r := at(changes[0], "reason"); r != "apply the new limits of small-1 (from the inbox)" {
		t.Errorf("the change's reason %q", r)
	}
	if ids, _ := at(v, "item", "change_ids").([]any); len(ids) != 1 || ids[0] != at(changes[0], "id") {
		t.Errorf("the item's change ids %v, want the change's id %v", ids, at(changes[0], "id"))
	}
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	var m core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &m); err != nil {
		t.Fatal(err)
	}
	if m.Capabilities.ContextWindow != 200000 || !m.Capabilities.Tools || len(m.Capabilities.ThinkingLevels) != 3 || m.Price.Input != 1 {
		t.Errorf("small-1 is %+v, want the context window at 200000, tool use on and nothing else changed", m)
	}
	resp, raw = srv.Do(t, http.MethodPost, "/admin/v1/inbox/act", body)
	wantError(t, resp, raw, http.StatusConflict, "conflict", "")
}

// Apply limits refuses a field it cannot write, or a value that does not parse, and writes nothing: the item stays
// open.
func TestInboxApplyLimitsInvalid(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	before, err := srv.Store.GetObject(ctx, "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	for i, ch := range []core.InboxChange{
		{Field: "context_window", Before: "0", After: "wide"},
		{Field: "max_output_tokens", Before: "8192", After: "0"},
		{Field: "tools", Before: "false", After: "yes"},
		{Field: "streaming", Before: "false", After: "true"},
	} {
		id := "limits_change:small-1:00000000000" + string(rune('a'+i))
		if _, _, err := srv.Store.AddInboxItem(ctx, "demo", core.InboxItem{ID: id, Kind: core.InboxLimitsChange,
			Title: "fake-a changed small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"}, Vendor: "fake-a", Model: "small-1",
			Actions: []string{core.InboxActApplyLimits, core.InboxActDismiss}, Changes: []core.InboxChange{ch}}); err != nil {
			t.Fatal(err)
		}
		resp, raw := srv.Do(t, http.MethodPost, "/admin/v1/inbox/act", `{"id":"`+id+`","action":"apply_limits"}`)
		wantError(t, resp, raw, http.StatusBadRequest, "invalid", "")
		items, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: "demo", Keys: []string{id}})
		if err != nil || len(items) != 1 || items[0].State != core.InboxOpen {
			t.Errorf("%s: items %+v %v, want it still open", ch.Field, items, err)
		}
	}
	after, err := srv.Store.GetObject(ctx, "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version {
		t.Errorf("small-1 at version %d, want %d: nothing written", after.Version, before.Version)
	}
}
