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

	"github.com/Ken-Technology/bobr/internal/core"
)

// setMarks is what a read of a change set says about its undo, with the raw answer for a failure.
type setMarks struct {
	ID       int64  `json:"id"`
	NoUndo   bool   `json:"no_undo"`
	UndoneBy *int64 `json:"undone_by"`
}

func undoneByOf(s setMarks) int64 {
	if s.UndoneBy == nil {
		return 0
	}
	return *s.UndoneBy
}

// TestChangeSetRoutesSayUndoneBy: each route that answers a set (one set, the list of sets and the sets of a
// change list) says which set undid it, the newest when it was undone again, and leaves both marks out of a set
// nothing undid.
func TestChangeSetRoutesSayUndoneBy(t *testing.T) {
	srv := undoSlice(t)
	set := moveToLarge(t, srv, fiveOps[:2])
	one := func(id int64) (setMarks, string) {
		t.Helper()
		resp, got := srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", id), "")
		var ans struct {
			ChangeSet setMarks `json:"change_set"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(got, &ans) != nil {
			t.Fatalf("GET set %d: %d %s", id, resp.StatusCode, got)
		}
		return ans.ChangeSet, string(got)
	}

	// A set nothing undid carries neither key.
	if _, raw := one(set.ID); strings.Contains(raw, "undone_by") || strings.Contains(raw, "no_undo") {
		t.Fatalf("a set nothing undid: %s", raw)
	}
	code, first, raw := undo(t, srv, set.ID, "")
	if code != http.StatusOK || first.ChangeSet == nil {
		t.Fatalf("undo: %d %s", code, raw)
	}
	if got, raw := one(set.ID); undoneByOf(got) != first.ChangeSet.ID || got.NoUndo {
		t.Fatalf("the undone set: %s", raw)
	}
	// Undoing the undo marks the undo; the set keeps its mark.
	code, again, raw := undo(t, srv, first.ChangeSet.ID, "")
	if code != http.StatusOK || again.ChangeSet == nil {
		t.Fatalf("undo of the undo: %d %s", code, raw)
	}
	if got, raw := one(first.ChangeSet.ID); undoneByOf(got) != again.ChangeSet.ID {
		t.Fatalf("the undone undo: %s", raw)
	}
	// Undone a second time (the objects changed since, so with force): the mark names the newest undo.
	code, newest, raw := undo(t, srv, set.ID, "force=true")
	if code != http.StatusOK || newest.ChangeSet == nil {
		t.Fatalf("second undo: %d %s", code, raw)
	}
	if got, raw := one(set.ID); undoneByOf(got) != newest.ChangeSet.ID {
		t.Fatalf("the set undone twice names the newest undo %d: %s", newest.ChangeSet.ID, raw)
	}
	if got, raw := one(newest.ChangeSet.ID); got.UndoneBy != nil {
		t.Fatalf("the newest undo, undone by nothing: %s", raw)
	}

	resp, got := srv.Do(t, "GET", "/admin/v1/change-sets", "")
	var list struct {
		ChangeSets []setMarks `json:"change_sets"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(got, &list) != nil {
		t.Fatalf("GET change-sets: %d %s", resp.StatusCode, got)
	}
	marked := map[int64]int64{}
	for _, s := range list.ChangeSets {
		marked[s.ID] = undoneByOf(s)
	}
	if marked[set.ID] != newest.ChangeSet.ID || marked[first.ChangeSet.ID] != again.ChangeSet.ID || marked[newest.ChangeSet.ID] != 0 {
		t.Fatalf("GET change-sets: %v %s", marked, got)
	}

	resp, got = srv.Do(t, "GET", fmt.Sprintf("/admin/v1/changes?change_set=%d&limit=1", set.ID), "")
	var changes struct {
		ChangeSets []setMarks `json:"change_sets"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(got, &changes) != nil || len(changes.ChangeSets) != 1 ||
		undoneByOf(changes.ChangeSets[0]) != newest.ChangeSet.ID {
		t.Fatalf("GET changes of the set: %d %s", resp.StatusCode, got)
	}
}

// TestChangeSetRoutesSayNoUndo: a set that holds a key change says no_undo on a read, and its undo is refused as it
// was before the mark, with the same status and words.
func TestChangeSetRoutesSayNoUndo(t *testing.T) {
	srv := undoSlice(t)
	ctx := context.Background()
	var keySet int64
	if err := srv.Store.Pool().QueryRow(ctx, `INSERT INTO registry_change_sets (project, title, actor, actor_kind, size)
		VALUES ('demo', 'Revoke 2 keys', 'admin', 'key', 2) RETURNING id`).Scan(&keySet); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.Pool().Exec(ctx, `INSERT INTO registry_changes (project, kind, name, version, before, after, reason, actor, actor_kind, change_set)
		VALUES ('demo', 'key', 'ci-bot', 2, '{"name":"ci-bot","role":"call"}', NULL, 't', 'admin', 'key', $1)`, keySet); err != nil {
		t.Fatal(err)
	}
	resp, got := srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", keySet), "")
	var ans struct {
		ChangeSet setMarks `json:"change_set"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(got, &ans) != nil || !ans.ChangeSet.NoUndo || ans.ChangeSet.UndoneBy != nil {
		t.Fatalf("GET the key set: %d %s", resp.StatusCode, got)
	}
	if code, _, raw := undo(t, srv, keySet, ""); code != http.StatusBadRequest ||
		!strings.Contains(raw, fmt.Sprintf("change set %d cannot be undone: it holds a key change, which cannot be reverted", keySet)) {
		t.Fatalf("undo of the key set: %d %s", code, raw)
	}
	// The refused undo wrote no set, so nothing marks the key set as undone.
	resp, got = srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", keySet), "")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(got), "undone_by") {
		t.Fatalf("the key set after a refused undo: %d %s", resp.StatusCode, got)
	}
}

// TestKeyRenameSetSaysNoUndo: a key rename is a set of the key's change and the budgets it rewrote. The list shows
// one of its budget changes, so only the set's own mark tells History its undo is refused: the write's answer and
// every read carry no_undo.
func TestKeyRenameSetSaysNoUndo(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	_, row := rolesNewKey(t, srv, "ci-bot", core.RoleCall)
	putBudget(t, srv, "bot-month", `{"match":{"caller":["ci-bot"]},"limit":50}`)
	resp, raw := srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename?dry_run=true", `{"to":"ci-runner"}`, core.HeaderReason, "clearer name")
	if v := decode(t, raw); resp.StatusCode != http.StatusOK || at(v, "change_set", "no_undo") != true {
		t.Fatalf("dry run: %d %s", resp.StatusCode, raw)
	}
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/"+row.ID+"/rename", `{"to":"ci-runner"}`, core.HeaderReason, "clearer name")
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil || resp.StatusCode != http.StatusOK || ans.ChangeSet == nil || !ans.ChangeSet.NoUndo {
		t.Fatalf("rename: %d %s", resp.StatusCode, raw)
	}
	resp, raw = srv.Do(t, "GET", "/admin/v1/changes?kind=budget&collapse=sets&limit=5", "")
	var list struct {
		ChangeSets []setMarks `json:"change_sets"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &list) != nil ||
		!slices.ContainsFunc(list.ChangeSets, func(s setMarks) bool { return s.ID == ans.ChangeSet.ID && s.NoUndo }) {
		t.Fatalf("the budget changes' sets: %d %s", resp.StatusCode, raw)
	}
	if code, _, body := undo(t, srv, ans.ChangeSet.ID, ""); code != http.StatusBadRequest || !strings.Contains(body, "it holds a key change, which cannot be reverted") {
		t.Fatalf("undo of the key rename: %d %s", code, body)
	}
}
