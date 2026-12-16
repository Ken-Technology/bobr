// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestChangeSetReadsSayUndoneAndNoUndo: every read of a set says which set undid it and whether it can be undone at
// all, so History and an object's page offer Undo only where the server takes it.
func TestChangeSetReadsSayUndoneAndNoUndo(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	in := core.ChangeSetInput{Actor: "admin", ActorKind: "key"}
	set, _, changes, err := core.PutSet(ctx, st, in, []core.PutObject{groupPut("support", `{}`), groupPut("billing", `{}`)})
	if err != nil || set == nil || set.NoUndo || set.UndoneBy != nil {
		t.Fatalf("a set of two groups: %+v %v", set, err)
	}
	back := core.ChangeSetInput{Title: "Undo: " + set.Title, Actor: "admin", ActorKind: "key", RevertOf: &set.ID}
	undo, _, _, err := core.PutSet(ctx, st, back, []core.PutObject{
		groupPut("support", `{"owners":["a@example.com"]}`), groupPut("billing", `{"owners":["a@example.com"]}`)})
	if err != nil || undo == nil {
		t.Fatalf("the undo set: %+v %v", undo, err)
	}
	undoneBy := func(cs core.ChangeSet) int64 {
		if cs.UndoneBy == nil {
			return 0
		}
		return *cs.UndoneBy
	}
	got, _, err := st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || undoneBy(*got) != undo.ID || got.NoUndo {
		t.Fatalf("GetChangeSet: %+v %v", got, err)
	}
	some, err := st.GetChangeSets(ctx, "demo", []int64{set.ID, undo.ID})
	if err != nil || len(some) != 2 || undoneBy(some[0]) != undo.ID || undoneBy(some[1]) != 0 {
		t.Fatalf("GetChangeSets: %+v %v", some, err)
	}
	all, err := st.ListChangeSets(ctx, "demo", core.ChangeSetFilter{})
	if err != nil || len(all) != 2 || all[1].ID != set.ID || undoneBy(all[1]) != undo.ID || undoneBy(all[0]) != 0 {
		t.Fatalf("ListChangeSets: %+v %v", all, err)
	}

	// A set that holds a change only the change log has, such as a key's, cannot be undone: every read says so.
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_changes SET kind = 'key' WHERE id = $1`, changes[0].ID); err != nil {
		t.Fatal(err)
	}
	got, _, err = st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || !got.NoUndo {
		t.Fatalf("GetChangeSet of a set with a key change: %+v %v", got, err)
	}
	some, err = st.GetChangeSets(ctx, "demo", []int64{set.ID, undo.ID})
	if err != nil || !some[0].NoUndo || some[1].NoUndo {
		t.Fatalf("GetChangeSets of a set with a key change: %+v %v", some, err)
	}
	all, err = st.ListChangeSets(ctx, "demo", core.ChangeSetFilter{})
	if err != nil || !all[1].NoUndo || all[0].NoUndo {
		t.Fatalf("ListChangeSets of a set with a key change: %+v %v", all, err)
	}
}
