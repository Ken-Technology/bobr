// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// undoSlice is the usual slice plus model large-1 and operations support.classify, support.route, support.tag and
// support.summarize, all on small-1.
func undoSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "model", "add", "large-1", "--tier", "fake-a", "--price-input", "3", "--price-output", "6",
		"--thinking-levels", "low,medium,high")
	for _, op := range []string{"support.classify", "support.route", "support.tag", "support.summarize"} {
		srv.MustCLI(t, "op", "add", op, "--group", "support", "--model", "small-1")
	}
	return srv
}

var fiveOps = []string{"support.reply", "support.classify", "support.route", "support.tag", "support.summarize"}

// moveToLarge writes one set that moves every operation of ops to large-1, as the bulk bar does.
func moveToLarge(t *testing.T, srv *servertest.Server, ops []string) *core.ChangeSet {
	t.Helper()
	ctx := context.Background()
	var puts []core.PutObject
	for _, name := range ops {
		obj, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, name)
		if err != nil {
			t.Fatal(err)
		}
		var spec map[string]any
		_ = json.Unmarshal(obj.Spec, &spec)
		settings, _ := spec["settings"].(map[string]any)
		settings["model"] = "large-1"
		raw, _ := json.Marshal(spec)
		puts = append(puts, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: name, Spec: raw,
			Reason: "try large-1", Actor: "admin", ActorKind: "key"})
	}
	set, _, _, err := core.PutSet(ctx, srv.Store, core.ChangeSetInput{Title: "Move to large-1", Actor: "admin", ActorKind: "key"}, puts)
	if err != nil || set == nil {
		t.Fatalf("write set: %v %v", set, err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	return set
}

func modelOf(t *testing.T, srv *servertest.Server, op string) string {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, op)
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Settings struct {
			Model string `json:"model"`
		} `json:"settings"`
	}
	_ = json.Unmarshal(obj.Spec, &spec)
	return spec.Settings.Model
}

func undo(t *testing.T, srv *servertest.Server, id int64, query string) (int, changeSetUndoAnswer, string) {
	t.Helper()
	path := fmt.Sprintf("/admin/v1/change-sets/%d/revert", id)
	if query != "" {
		path += "?" + query
	}
	resp, got := srv.Do(t, "POST", path, "", core.HeaderReason, "back to small-1")
	var ans changeSetUndoAnswer
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(got, &ans); err != nil {
			t.Fatalf("answer %s: %v", got, err)
		}
	}
	return resp.StatusCode, ans, string(got)
}

type changeSetUndoAnswer struct {
	ChangeSet *core.ChangeSet `json:"change_set"`
	Changes   []core.Change   `json:"changes"`
	Unchanged []string        `json:"unchanged"`
}

func TestUndoChangeSet(t *testing.T) {
	srv := undoSlice(t)
	set := moveToLarge(t, srv, fiveOps)

	code, dry, raw := undo(t, srv, set.ID, "dry_run=true")
	if code != http.StatusOK || dry.ChangeSet == nil || dry.ChangeSet.ID != 0 || len(dry.Changes) != 5 || modelOf(t, srv, "support.reply") != "large-1" {
		t.Fatalf("dry run: %d %s", code, raw)
	}
	code, ans, raw := undo(t, srv, set.ID, "")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.RevertOf == nil || *ans.ChangeSet.RevertOf != set.ID ||
		ans.ChangeSet.Title != "Undo: Move to large-1" || len(ans.Changes) != 5 {
		t.Fatalf("undo: %d %s", code, raw)
	}
	for _, op := range fiveOps {
		if m := modelOf(t, srv, op); m != "small-1" {
			t.Fatalf("%s is on %s after the undo, want small-1", op, m)
		}
	}
	for _, c := range ans.Changes {
		if c.RevertOf == nil || c.ChangeSet == nil || *c.ChangeSet != ans.ChangeSet.ID {
			t.Fatalf("undo change %+v", c)
		}
	}
	// One history entry: the undo is one set, and the list shows it once.
	_, got := srv.Do(t, "GET", "/admin/v1/changes?collapse=sets&limit=1", "")
	if !strings.Contains(string(got), `"title":"Undo: Move to large-1"`) || !strings.Contains(string(got), `"size":5`) {
		t.Fatalf("the newest history entry: %s", got)
	}
	// Undoing the undo moves them back again.
	if code, again, raw := undo(t, srv, ans.ChangeSet.ID, ""); code != http.StatusOK || len(again.Changes) != 5 || modelOf(t, srv, "support.tag") != "large-1" {
		t.Fatalf("undo of the undo: %d %s", code, raw)
	}
	if code, _, raw := undo(t, srv, 999999, ""); code != http.StatusNotFound || !strings.Contains(raw, "change set 999999 does not exist") {
		t.Fatalf("missing set: %d %s", code, raw)
	}
	if resp, got := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/change-sets/%d/revert?force=maybe", set.ID), "",
		core.HeaderReason, "t"); resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), "force must be true or false") {
		t.Fatalf("bad force: %d %s", resp.StatusCode, got)
	}
	// The note is optional, but one given is checked: a note over the limit refuses the undo.
	if resp, got := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/change-sets/%d/revert", set.ID), "", core.HeaderReason, longNote); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(got), tooLongNote) {
		t.Fatalf("a note over the limit: %d %s", resp.StatusCode, got)
	}
}

func TestUndoChangeSetChangedSince(t *testing.T) {
	srv := undoSlice(t)
	set := moveToLarge(t, srv, fiveOps[:2])
	// support.classify changes after the set.
	if resp, got := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.classify", `{"patch":{"settings":{"max_tokens":256}}}`,
		core.HeaderReason, "shorter answers"); resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d %s", resp.StatusCode, got)
	}
	code, _, raw := undo(t, srv, set.ID, "")
	if code != http.StatusConflict || !strings.Contains(raw, fmt.Sprintf("change set %d cannot be undone as it is: operation support.classify changed after it", set.ID)) ||
		!strings.Contains(raw, "force=true") {
		t.Fatalf("changed since: %d %s", code, raw)
	}
	if modelOf(t, srv, "support.reply") != "large-1" {
		t.Fatal("a refused undo wrote support.reply")
	}
	code, ans, raw := undo(t, srv, set.ID, "force=true")
	if code != http.StatusOK || len(ans.Changes) != 2 || modelOf(t, srv, "support.classify") != "small-1" {
		t.Fatalf("forced undo: %d %s", code, raw)
	}
}

// TestUndoChangeSetDeletedSince: an object deleted after the set is named as deleted, and a forced undo writes it
// back.
func TestUndoChangeSetDeletedSince(t *testing.T) {
	srv := undoSlice(t)
	ctx := context.Background()
	g := func(name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindGroup, Name: name, Spec: json.RawMessage(spec), Reason: "t",
			Actor: "admin", ActorKind: "key"}
	}
	for _, name := range []string{"billing", "sales"} {
		if _, _, err := srv.Store.Put(ctx, g(name, `{}`)); err != nil {
			t.Fatal(err)
		}
	}
	set, _, _, err := core.PutSet(ctx, srv.Store, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, []core.PutObject{
		g("billing", `{"owners":["team-a"]}`), g("sales", `{"owners":["team-a"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp, got := srv.Do(t, "DELETE", "/admin/v1/objects/group/billing", "", core.HeaderReason, "gone"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, got)
	}
	code, _, raw := undo(t, srv, set.ID, "")
	if code != http.StatusConflict || !strings.Contains(raw, "group billing was deleted after it") || strings.Contains(raw, "group sales") {
		t.Fatalf("deleted since: %d %s", code, raw)
	}
	code, ans, raw := undo(t, srv, set.ID, "force=true")
	if code != http.StatusOK || len(ans.Changes) != 2 {
		t.Fatalf("forced undo: %d %s", code, raw)
	}
	billing, err := srv.Store.GetObject(ctx, "demo", core.KindGroup, "billing")
	if err != nil || strings.Contains(string(billing.Spec), "team-a") {
		t.Fatalf("group billing after the forced undo: %+v %v", billing, err)
	}
}

func TestUndoChangeSetRefusals(t *testing.T) {
	srv := undoSlice(t)
	ctx := context.Background()
	// A set that created two groups: its undo deletes them.
	set, _, _, err := core.PutSet(ctx, srv.Store, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, []core.PutObject{
		{Project: "demo", Kind: core.KindGroup, Name: "billing", Spec: json.RawMessage(`{}`), Reason: "t", Actor: "admin", ActorKind: "key"},
		{Project: "demo", Kind: core.KindGroup, Name: "sales", Spec: json.RawMessage(`{}`), Reason: "t", Actor: "admin", ActorKind: "key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, ans, raw := undo(t, srv, set.ID, ""); code != http.StatusOK || len(ans.Changes) != 2 {
		t.Fatalf("undo of creates: %d %s", code, raw)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("group billing after the undo of its create: %d", resp.StatusCode)
	}
	// A set with a key change cannot be undone.
	var keySet int64
	if err := srv.Store.Pool().QueryRow(ctx, `INSERT INTO registry_change_sets (project, title, actor, actor_kind, size)
		VALUES ('demo', 'Revoke 2 keys', 'admin', 'key', 2) RETURNING id`).Scan(&keySet); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.Pool().Exec(ctx, `INSERT INTO registry_changes (project, kind, name, version, before, after, reason, actor, actor_kind, change_set)
		VALUES ('demo', 'key', 'ci-bot', 2, '{"name":"ci-bot","role":"call"}', NULL, 't', 'admin', 'key', $1)`, keySet); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := undo(t, srv, keySet, ""); code != http.StatusBadRequest ||
		!strings.Contains(raw, fmt.Sprintf("change set %d cannot be undone: it holds a key change, which cannot be reverted", keySet)) {
		t.Fatalf("key set: %d %s", code, raw)
	}
	// A set with a rename cannot be undone yet.
	var renameSet int64
	if err := srv.Store.Pool().QueryRow(ctx, `INSERT INTO registry_change_sets (project, title, actor, actor_kind, size)
		VALUES ('demo', 'Rename 2 groups', 'admin', 'key', 2) RETURNING id`).Scan(&renameSet); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.Pool().Exec(ctx, `INSERT INTO registry_changes (project, kind, name, version, before, after, reason, actor, actor_kind, change_set, renamed_from)
		VALUES ('demo', 'group', 'team-b', 1, NULL, '{}', 't', 'admin', 'key', $1, 'team-a')`, renameSet); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := undo(t, srv, renameSet, ""); code != http.StatusBadRequest ||
		!strings.Contains(raw, fmt.Sprintf("change set %d renames an object, and undoing a rename is not supported yet", renameSet)) {
		t.Fatalf("rename set: %d %s", code, raw)
	}
}

func TestChangesCollapseSets(t *testing.T) {
	srv := undoSlice(t)
	set := moveToLarge(t, srv, fiveOps[:3])
	if resp, got := srv.Do(t, "PUT", "/admin/v1/objects/group/billing", `{"spec":{}}`, core.HeaderReason, "new team"); resp.StatusCode != http.StatusOK {
		t.Fatalf("put: %d %s", resp.StatusCode, got)
	}
	var page struct {
		Changes    []core.Change    `json:"changes"`
		ChangeSets []core.ChangeSet `json:"change_sets"`
		NextCursor string           `json:"next_cursor"`
	}
	_, got := srv.Do(t, "GET", "/admin/v1/changes?collapse=sets&limit=2", "")
	if err := json.Unmarshal(got, &page); err != nil || len(page.Changes) != 2 || page.Changes[0].Name != "billing" ||
		page.Changes[1].ChangeSet == nil || *page.Changes[1].ChangeSet != set.ID || len(page.ChangeSets) != 1 || page.ChangeSets[0].Size != 3 {
		t.Fatalf("collapsed page: %s", got)
	}
	// The next page starts below the set's newest change and does not list the set's other changes.
	cursor := page.NextCursor
	_, got = srv.Do(t, "GET", "/admin/v1/changes?collapse=sets&limit=50&cursor="+cursor, "")
	page.Changes, page.ChangeSets = nil, nil
	if err := json.Unmarshal(got, &page); err != nil || cursor == "" || len(page.Changes) == 0 {
		t.Fatalf("next page: %s %v", got, err)
	}
	for _, c := range page.Changes {
		if c.ChangeSet != nil && *c.ChangeSet == set.ID {
			t.Fatalf("the next page repeats set %d: %s", set.ID, got)
		}
	}
	_, got = srv.Do(t, "GET", fmt.Sprintf("/admin/v1/changes?change_set=%d", set.ID), "")
	page.Changes, page.ChangeSets = nil, nil
	if err := json.Unmarshal(got, &page); err != nil || len(page.Changes) != 3 || len(page.ChangeSets) != 1 {
		t.Fatalf("one set's changes: %s", got)
	}
	_, got = srv.Do(t, "GET", "/admin/v1/changes?limit=2", "")
	if strings.Contains(string(got), `"change_sets"`) {
		t.Fatalf("a plain page carries change_sets: %s", got)
	}
	_, got = srv.Do(t, "GET", "/admin/v1/change-sets?actor=admin", "")
	if !strings.Contains(string(got), `"title":"Move to large-1"`) {
		t.Fatalf("set list: %s", got)
	}
	_, got = srv.Do(t, "GET", "/admin/v1/change-sets?actor=upstream", "")
	if string(got) != `{"change_sets":[],"next_cursor":""}`+"\n" && string(got) != `{"change_sets":[],"next_cursor":""}` {
		t.Fatalf("another actor's sets: %q", got)
	}
	for _, q := range []string{"collapse=all", "change_set=0", "change_set=x"} {
		if resp, got := srv.Do(t, "GET", "/admin/v1/changes?"+q, ""); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("changes?%s: %d %s", q, resp.StatusCode, got)
		}
	}
	for _, q := range []string{"limit=0", "limit=501", "cursor=x"} {
		if resp, got := srv.Do(t, "GET", "/admin/v1/change-sets?"+q, ""); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("change-sets?%s: %d %s", q, resp.StatusCode, got)
		}
	}
}

// TestUndoChangeSetAdminRule: below admin, each write of an undo meets the admin rule a single write meets.
func TestUndoChangeSetAdminRule(t *testing.T) {
	srv := undoSlice(t)
	ctx := context.Background()
	change := rolesKeys(t, srv)[core.RoleChange]
	undoAs := func(id int64) (*http.Response, []byte) {
		return srv.Do(t, "POST", fmt.Sprintf("/admin/v1/change-sets/%d/revert", id), "", rolesAs(change, core.HeaderReason, "undo")...)
	}

	// Turning sensitive off needs admin, so a change key cannot undo the set that turned it on.
	var puts []core.PutObject
	for _, name := range fiveOps[:2] {
		obj, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, name)
		if err != nil {
			t.Fatal(err)
		}
		var spec map[string]any
		_ = json.Unmarshal(obj.Spec, &spec)
		spec["sensitive"] = true
		raw, _ := json.Marshal(spec)
		puts = append(puts, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: name, Spec: raw,
			Reason: "private", Actor: "admin", ActorKind: "key"})
	}
	sensitive, _, _, err := core.PutSet(ctx, srv.Store, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, puts)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	resp, body := undoAs(sensitive.ID)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to operation support.reply needs the admin role")

	// Moving models back is a change key's to undo.
	if _, ans, raw := undo(t, srv, sensitive.ID, ""); len(ans.Changes) != 2 {
		t.Fatalf("an admin's undo: %s", raw)
	}
	set := moveToLarge(t, srv, fiveOps[2:4])
	if resp, body := undoAs(set.ID); resp.StatusCode != http.StatusOK || modelOf(t, srv, "support.route") != "small-1" {
		t.Fatalf("a change key's undo: %d %s", resp.StatusCode, body)
	}
}

// TestUndoChangeSetNamesEachAndForces: the 409 names every object that changed after the set, in the set's order, and
// writes nothing; a forced undo writes the rest back, lists an object the set created that is gone as unchanged, and
// answers no set when only one object changed.
func TestUndoChangeSetNamesEachAndForces(t *testing.T) {
	srv := undoSlice(t)
	ctx := context.Background()
	reply, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(string(reply.Spec), `"small-1"`, `"large-1"`, 1)
	set, _, _, err := core.PutSet(ctx, srv.Store, core.ChangeSetInput{Title: "Try billing", Actor: "admin", ActorKind: "key"}, []core.PutObject{
		{Project: "demo", Kind: core.KindOperation, Name: "support.reply", Spec: json.RawMessage(moved), Reason: "t", Actor: "admin", ActorKind: "key"},
		{Project: "demo", Kind: core.KindGroup, Name: "billing", Spec: json.RawMessage(`{}`), Reason: "t", Actor: "admin", ActorKind: "key"},
	})
	if err != nil || set == nil {
		t.Fatalf("write set: %v %v", set, err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if resp, got := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"max_tokens":256}}}`,
		core.HeaderReason, "shorter answers"); resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d %s", resp.StatusCode, got)
	}
	if resp, got := srv.Do(t, "DELETE", "/admin/v1/objects/group/billing", "", core.HeaderReason, "gone"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, got)
	}
	now, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/change-sets/%d/revert", set.ID), "", core.HeaderReason, "undo")
	wantError(t, resp, body, http.StatusConflict, "conflict", fmt.Sprintf("change set %d cannot be undone as it is: "+
		"operation support.reply changed after it (now version %d), group billing was deleted after it. "+
		"Undo with force=true to write their state from before the set anyway.", set.ID, now.Version))
	if after, _ := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply"); after.Version != now.Version {
		t.Fatalf("a refused undo wrote support.reply: version %d, want %d", after.Version, now.Version)
	}

	code, ans, raw := undo(t, srv, set.ID, "force=true")
	if code != http.StatusOK || ans.ChangeSet != nil || len(ans.Changes) != 1 || ans.Changes[0].Name != "support.reply" ||
		ans.Changes[0].RevertOf == nil || len(ans.Unchanged) != 1 || ans.Unchanged[0] != "group billing" {
		t.Fatalf("forced undo: %d %s", code, raw)
	}
	back, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply")
	if err != nil || !jsonEqual(t, back.Spec, reply.Spec) {
		t.Fatalf("support.reply after the forced undo: %s %v, want %s", back.Spec, err, reply.Spec)
	}
}

// TestUndoChangeSetAllOrNone: when the store refuses one write of the undo, it writes none of them and no set.
func TestUndoChangeSetAllOrNone(t *testing.T) {
	srv := undoSlice(t)
	set := moveToLarge(t, srv, fiveOps)
	// Nothing uses small-1 any more, so it can go; then no operation can move back to it.
	if resp, got := srv.Do(t, "DELETE", "/admin/v1/objects/model/small-1", "", core.HeaderReason, "retire"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete small-1: %d %s", resp.StatusCode, got)
	}
	code, _, raw := undo(t, srv, set.ID, "")
	if code != http.StatusBadRequest || !strings.Contains(raw, "operation support.reply names model small-1, which does not exist") {
		t.Fatalf("undo onto a deleted model: %d %s", code, raw)
	}
	for _, op := range fiveOps {
		if m := modelOf(t, srv, op); m != "large-1" {
			t.Fatalf("%s is on %s after a refused undo, want large-1", op, m)
		}
	}
	sets, err := srv.Store.ListChangeSets(context.Background(), "demo", core.ChangeSetFilter{})
	if err != nil || len(sets) != 1 || sets[0].ID != set.ID {
		t.Fatalf("sets after a refused undo: %+v %v", sets, err)
	}
}

// TestRevertOneChangeOfASet: a single change of a set is still reverted alone, outside any set, and the set's undo then
// names that object as changed after it.
func TestRevertOneChangeOfASet(t *testing.T) {
	srv := undoSlice(t)
	set := moveToLarge(t, srv, fiveOps[:3])
	_, changes, err := srv.Store.GetChangeSet(context.Background(), "demo", set.ID)
	if err != nil || len(changes) != 3 {
		t.Fatalf("set changes: %d %v", len(changes), err)
	}
	one := changes[1]
	resp, got := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", one.ID), "", core.HeaderReason, "just this one")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revert one change: %d %s", resp.StatusCode, got)
	}
	if m := modelOf(t, srv, one.Name); m != "small-1" {
		t.Fatalf("%s is on %s after its revert", one.Name, m)
	}
	for _, c := range []core.Change{changes[0], changes[2]} {
		if m := modelOf(t, srv, c.Name); m != "large-1" {
			t.Fatalf("%s is on %s after another change's revert", c.Name, m)
		}
	}
	newest, err := srv.Store.ListChanges(context.Background(), "demo", core.KindOperation, one.Name, 0, 1)
	if err != nil || len(newest) != 1 || newest[0].ChangeSet != nil || newest[0].RevertOf == nil || *newest[0].RevertOf != one.ID {
		t.Fatalf("the single revert's change: %+v %v", newest, err)
	}
	code, _, raw := undo(t, srv, set.ID, "")
	if code != http.StatusConflict || !strings.Contains(raw, "operation "+one.Name+" changed after it") ||
		strings.Contains(raw, changes[0].Name) || strings.Contains(raw, changes[2].Name) {
		t.Fatalf("undo after one revert: %d %s", code, raw)
	}
}
