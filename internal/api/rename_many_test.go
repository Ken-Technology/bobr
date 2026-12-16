// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// renameMany posts {"kind": kind, "renames": pairs} to POST /admin/v1/renames with a reason, and decodes a 200 answer.
func renameMany(t *testing.T, srv *servertest.Server, kind, pairs, query string) (int, renameAnswer, string) {
	t.Helper()
	path := "/admin/v1/renames"
	if query != "" {
		path += "?" + query
	}
	resp, got := srv.Do(t, "POST", path, `{"kind":"`+kind+`","renames":`+pairs+`}`, core.HeaderReason, "clearer names")
	var ans renameAnswer
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(got, &ans); err != nil {
			t.Fatalf("answer %s: %v", got, err)
		}
	}
	return resp.StatusCode, ans, string(got)
}

// TestRenameManyIsOneSetWithOneUndo: two operations renamed at once are one change set, the renames first, every object
// that names either rewritten once; its undo renames both back, puts the rest back, and leaves each budget counting the
// calls made under every new name.
func TestRenameManyIsOneSetWithOneUndo(t *testing.T) {
	ctx := context.Background()
	srv := renameSlice(t)
	if resp, got := srv.Do(t, "PUT", "/admin/v1/objects/budget/support-both",
		`{"spec":{"match":{"operation":["support.reply","support.classify"]},"limit":100}}`, core.HeaderReason, "rename test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("put support-both: %d %s", resp.StatusCode, got)
	}
	pairs := `[{"from":"support.reply","to":"help.reply"},{"from":"support.classify","to":"help.classify"}]`

	code, dry, body := renameMany(t, srv, "operation", pairs, "dry_run=true")
	if code != http.StatusOK || dry.ChangeSet == nil || dry.ChangeSet.ID != 0 || len(dry.Changes) != 5 {
		t.Fatalf("dry run %d %s", code, body)
	}
	if _, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "help.reply"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a dry run wrote: %v", err)
	}

	code, ans, body := renameMany(t, srv, "operation", pairs, "")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Title != "Rename 2 operations" || ans.ChangeSet.Note != "clearer names" {
		t.Fatalf("%d %s", code, body)
	}
	// The renames, in order, then the budgets and the override by kind and name: support-both once, with both renames.
	var got []string
	for _, c := range ans.Changes {
		got = append(got, fmt.Sprintf("%s %s<-%s", c.Kind, c.Name, c.RenamedFrom))
		if c.ChangeSet == nil || *c.ChangeSet != ans.ChangeSet.ID {
			t.Fatalf("a change outside the set: %+v", c)
		}
	}
	if want := []string{"operation help.reply<-support.reply", "operation help.classify<-support.classify",
		"budget support-both<-", "budget support-month<-", "override acme-reply<-"}; strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("changes %v, want %v", got, want)
	}
	var b core.BudgetSpec
	specOf(t, srv, core.KindBudget, "support-both", &b)
	if strings.Join(b.Match.Operation, ",") != "help.reply,help.classify" ||
		b.FormerNames["operation"]["support.reply"] != "help.reply" || b.FormerNames["operation"]["support.classify"] != "help.classify" {
		t.Fatalf("support-both after the renames: %+v", b)
	}
	var ov core.OverrideSpec
	specOf(t, srv, core.KindOverride, "acme-reply", &ov)
	if ov.Operation != "help.reply" {
		t.Fatalf("override names %s", ov.Operation)
	}

	code, undone, body := undo(t, srv, ans.ChangeSet.ID, "")
	if code != http.StatusOK || undone.ChangeSet == nil || len(undone.Changes) != 5 {
		t.Fatalf("undo %d %s", code, body)
	}
	for _, name := range []string{"support.reply", "support.classify"} {
		if _, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, name); err != nil {
			t.Fatalf("%s is not back: %v", name, err)
		}
	}
	specOf(t, srv, core.KindOverride, "acme-reply", &ov)
	if ov.Operation != "support.reply" {
		t.Fatalf("override names %s after the undo", ov.Operation)
	}
	// Each budget keeps the calls made under every new name of an operation it counts, not only the last rename's.
	b = core.BudgetSpec{}
	specOf(t, srv, core.KindBudget, "support-month", &b)
	if b.FormerNames["operation"]["help.reply"] != "support.reply" || len(b.FormerNames["operation"]) != 1 {
		t.Fatalf("support-month's former names after the undo: %v", b.FormerNames)
	}
	b = core.BudgetSpec{}
	specOf(t, srv, core.KindBudget, "support-both", &b)
	if b.FormerNames["operation"]["help.reply"] != "support.reply" || b.FormerNames["operation"]["help.classify"] != "support.classify" ||
		len(b.FormerNames["operation"]) != 2 {
		t.Fatalf("support-both's former names after the undo: %v", b.FormerNames)
	}
}

// TestRenameManyRefusesTheListWhole: each refusal of the list, and one pair's own refusal, answer before anything is
// written.
func TestRenameManyRefusesTheListWhole(t *testing.T) {
	ctx := context.Background()
	srv := renameSlice(t)
	for _, tc := range []struct {
		kind, pairs string
		code        int
		want        string
	}{
		{"", `[{"from":"a","to":"b"}]`, http.StatusBadRequest, "kind is required: the kind of every object renamed"},
		{"thing", `[{"from":"a","to":"b"}]`, http.StatusBadRequest, `unknown kind "thing"; an object kind is one of `},
		{"override", `[{"from":"acme-reply","to":"b"}]`, http.StatusBadRequest, "an override cannot be renamed yet"},
		{"prompt_labels", `[{"from":"a","to":"b"}]`, http.StatusBadRequest, "prompt labels are renamed with their prompt; rename the prompt"},
		{"operation", `[]`, http.StatusBadRequest, "renames is required: one or more {from, to} pairs"},
		{"operation", `[{"from":"support.reply","to":"a.1"},{"from":"support.reply","to":"a.2"}]`, http.StatusBadRequest,
			"operation support.reply is renamed twice"},
		{"operation", `[{"from":"support.reply","to":"a.1"},{"from":"support.classify","to":"a.1"}]`, http.StatusBadRequest,
			"operation support.reply and operation support.classify would both be named a.1"},
		{"operation", `[{"from":"support.reply","to":"support.classify"},{"from":"support.classify","to":"a.2"}]`, http.StatusBadRequest,
			"operation support.reply would be named support.classify, which another rename moves away: rename in two steps"},
		{"operation", `[{"from":"support.reply","to":"a.1"},{"from":"support.classify","to":"Bad Name"}]`, http.StatusBadRequest,
			`renaming operation support.classify to "Bad Name": operation name "Bad Name" must be 1-128 characters`},
		{"operation", `[{"from":"support.reply","to":"a.1"},{"from":"support.classify","to":""}]`, http.StatusBadRequest,
			`renaming operation support.classify to "": to is required: the object's new name`},
		{"operation", `[{"from":"support.reply","to":"support.reply"}]`, http.StatusBadRequest,
			`renaming operation support.reply to "support.reply": operation support.reply is already named support.reply`},
		{"budget", `[{"from":"support-month","to":"quota.x"}]`, http.StatusBadRequest,
			`renaming budget support-month to "quota.x": budget names that start with "quota." are kept for quotas; pick another name`},
		{"operation", `[{"from":"support.reply","to":"a.1"},{"from":"nope","to":"a.2"}]`, http.StatusNotFound, "operation nope does not exist"},
	} {
		code, _, body := renameMany(t, srv, tc.kind, tc.pairs, "")
		if msg := errMessage(t, []byte(body)); code != tc.code || !strings.HasPrefix(msg, tc.want) {
			t.Errorf("%s %s: %d %s, want %d %q", tc.kind, tc.pairs, code, body, tc.code, tc.want)
		}
	}
	// More than 200 pairs.
	var many []string
	for i := range 201 {
		many = append(many, fmt.Sprintf(`{"from":"op-%d","to":"new-%d"}`, i, i))
	}
	if code, _, body := renameMany(t, srv, "operation", "["+strings.Join(many, ",")+"]", ""); code != http.StatusBadRequest ||
		errMessage(t, []byte(body)) != "renames holds 201 pairs; rename at most 200 at once" {
		t.Errorf("201 pairs: %d %s", code, body)
	}
	// A taken name: the store refuses it as the one-object route does, and nothing of the list is written.
	srv.MustCLI(t, "op", "add", "help.reply", "--group", "support", "--model", "small-1")
	code, _, body := renameMany(t, srv, "operation", `[{"from":"support.classify","to":"a.1"},{"from":"support.reply","to":"help.reply"}]`, "")
	if code != http.StatusConflict || errMessage(t, []byte(body)) != "operation help.reply already exists" {
		t.Errorf("a taken name: %d %s", code, body)
	}
	if _, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "a.1"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a refused list wrote its first rename: %v", err)
	}
	var ov core.OverrideSpec
	if specOf(t, srv, core.KindOverride, "acme-reply", &ov); ov.Operation != "support.reply" {
		t.Errorf("a refused list rewrote the override: %+v", ov)
	}
	// One pair keeps the one-object route's title.
	code, ans, body := renameMany(t, srv, "operation", `[{"from":"support.reply","to":"support.answer"}]`, "dry_run=true")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Title != "Rename operation support.reply to support.answer" {
		t.Errorf("one pair: %d %s", code, body)
	}
}

// TestRenameManyBelowAdmin: below admin, each write of a bulk rename meets the rule a single write meets, as on the
// one-object route; one write that needs admin refuses the list.
func TestRenameManyBelowAdmin(t *testing.T) {
	srv := renameSlice(t)
	keys := rolesKeys(t, srv)
	post := func(pairs string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/renames", `{"kind":"operation","renames":`+pairs+`}`,
			rolesAs(keys[core.RoleChange], core.HeaderReason, "clearer names")...)
	}
	resp, got := post(`[{"from":"support.classify","to":"help.classify"},{"from":"support.reply","to":"help.reply"}]`)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(got), "this change to budget support-month needs the admin role") {
		t.Fatalf("a change key renamed an operation a budget names: %d %s", resp.StatusCode, got)
	}
	if _, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "help.classify"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the refused list wrote: %v", err)
	}
	resp, got = post(`[{"from":"support.classify","to":"help.classify"}]`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), `"on_behalf_of":"OPS-1"`) {
		t.Fatalf("a change key renames an operation: %d %s", resp.StatusCode, got)
	}
}
