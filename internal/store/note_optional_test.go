// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestWriteWithoutNote: a registry write and a key write with no note are written, each with its change row,
// whose note is empty. Only the note is optional: a write still needs an actor.
func TestWriteWithoutNote(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")

	_, ch, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support",
		Spec: json.RawMessage(`{}`), Actor: "admin", ActorKind: "key"})
	if err != nil || ch == nil || ch.ID == 0 || ch.Reason != "" {
		t.Fatalf("a registry write with no note: %+v, %v", ch, err)
	}
	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "k1", Role: core.RoleRead, Prefix: "bobr_k1prefx"}
	kc, err := st.CreateKey(ctx, k, "1f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0",
		core.Audit{Actor: "admin", ActorKind: "key"})
	if err != nil || kc == nil || kc.ID == 0 || kc.Reason != "" {
		t.Fatalf("a key write with no note: %+v, %v", kc, err)
	}
	changes, err := st.ListChanges(ctx, "demo", "", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, c := range changes {
		if c.ID == ch.ID || c.ID == kc.ID {
			seen[c.ID] = c.Reason == ""
		}
	}
	if !seen[ch.ID] || !seen[kc.ID] {
		t.Fatalf("the history holds %+v, want both changes with no note", changes)
	}
}
