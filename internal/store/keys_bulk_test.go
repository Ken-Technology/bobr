// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var keyAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

// bulkKeys makes project demo with keys bot-1 and bot-2 (change) and ops (admin), besides demo's own admin key.
func bulkKeys(t *testing.T) (*store.PG, map[string]string) {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for i, k := range []struct {
		name string
		role core.Role4Key
	}{{"bot-1", core.RoleChange}, {"bot-2", core.RoleChange}, {"ops", core.RoleAdmin}} {
		key := core.APIKey{ID: core.NewID(), Project: "demo", Name: k.name, Role: k.role, Prefix: "bobr_" + k.name}
		if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 100+i), keyAudit); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]string{}
	keys, err := st.ListKeys(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		ids[k.Name] = k.ID
	}
	return st, ids
}

func TestRevokeKeys(t *testing.T) {
	ctx := context.Background()
	st, ids := bulkKeys(t)
	set, keys, changes, err := st.RevokeKeys(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, keyAudit, true)
	if err != nil || set == nil || set.ID != 0 || len(changes) != 2 || changes[0].ID != 0 || len(keys) != 2 {
		t.Fatalf("dry run: %+v %d %+v %v", set, len(keys), changes, err)
	}
	if live, _ := st.ListKeys(ctx, "demo"); live[1].RevokedAt != nil {
		t.Fatal("the dry run revoked a key")
	}
	set, keys, changes, err = st.RevokeKeys(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, keyAudit, false)
	if err != nil || set == nil || set.Title != "Revoke 2 keys" || set.Note != "test" || set.Size != 2 || len(changes) != 2 ||
		changes[0].ChangeSet == nil || *changes[0].ChangeSet != set.ID {
		t.Fatalf("revoke: %+v %+v %v", set, changes, err)
	}
	if keys[0].RevokedAt == nil || keys[1].RevokedAt == nil || changes[0].After != nil ||
		string(changes[0].Before) != `{"name":"bot-1","role":"change"}` {
		t.Fatalf("keys after the revoke: %+v %+v", keys, changes)
	}
	// The set and its stamped changes are stored as answered.
	stored, members, err := st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || stored.Title != "Revoke 2 keys" || len(members) != 2 || members[0].Name != "bot-1" || members[1].Name != "bot-2" {
		t.Fatalf("stored set: %+v %+v %v", stored, members, err)
	}
	// Again: nothing changes, and no set is written.
	set, keys, changes, err = st.RevokeKeys(ctx, "demo", []string{ids["bot-1"]}, keyAudit, false)
	if err != nil || set != nil || len(changes) != 0 || keys[0].RevokedAt == nil {
		t.Fatalf("revoke again: %+v %+v %v", set, changes, err)
	}
	// Both admin keys at once would leave none.
	if _, _, _, err := st.RevokeKeys(ctx, "demo", []string{ids["admin"], ids["ops"]}, keyAudit, false); !errors.Is(err, core.ErrConflict) ||
		!strings.Contains(err.Error(), "this would leave the project with no admin key") {
		t.Fatalf("last admin: %v", err)
	}
	for _, tc := range []struct {
		ids  []string
		is   error
		want string
	}{
		{nil, core.ErrInvalid, "ids must name 1 to 1000 keys"},
		{make([]string, core.MaxChangeSetWrites+1), core.ErrInvalid, "ids must name 1 to 1000 keys"},
		{[]string{ids["ops"], ids["ops"]}, core.ErrInvalid, "key " + ids["ops"] + " is named twice"},
		{[]string{ids["ops"], "nope"}, core.ErrNotFound, "key nope does not exist"},
	} {
		if _, _, _, err := st.RevokeKeys(ctx, "demo", tc.ids, keyAudit, false); !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%d ids: %v, want %q", len(tc.ids), err, tc.want)
		}
	}
	if keys, _ := st.ListKeys(ctx, "demo"); keys[len(keys)-1].RevokedAt != nil {
		t.Fatal("a refused batch revoked ops")
	}
	// A key of another project is not found.
	newProject(t, st, "other")
	if _, _, _, err := st.RevokeKeys(ctx, "other", []string{ids["ops"]}, keyAudit, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a key of another project: %v", err)
	}
	if _, _, _, err := st.RevokeKeys(ctx, "demo", []string{ids["ops"]}, core.Audit{Actor: "admin", ActorKind: "key"}, false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("no reason: %v", err)
	}
}

func TestUpdateKeyRoles(t *testing.T) {
	ctx := context.Background()
	st, ids := bulkKeys(t)
	set, keys, changes, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, core.RoleRead, keyAudit, false)
	if err != nil || set == nil || set.Title != "Set the role of 2 keys to read" || len(changes) != 2 || keys[0].Role != core.RoleRead ||
		*changes[1].ChangeSet != set.ID {
		t.Fatalf("set role: %+v %+v %v", set, changes, err)
	}
	if string(changes[0].Before) != `{"name":"bot-1","role":"change"}` || string(changes[0].After) != `{"name":"bot-1","role":"read"}` {
		t.Fatalf("change rows: %s -> %s", changes[0].Before, changes[0].After)
	}
	if live, _ := st.ListKeys(ctx, "demo"); live[1].Role != core.RoleRead || live[2].Role != core.RoleRead {
		t.Fatalf("stored roles: %+v", live)
	}
	// Already read: unchanged. One change makes no set.
	if set, _, changes, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"]}, core.RoleRead, keyAudit, false); err != nil || set != nil || len(changes) != 0 {
		t.Fatalf("same role: %+v %+v %v", set, changes, err)
	}
	set, _, changes, err = st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, core.RoleCall, keyAudit, true)
	if err != nil || set == nil || set.ID != 0 || len(changes) != 2 || changes[0].ID != 0 || changes[0].ChangeSet != nil {
		t.Fatalf("dry run: %+v %+v %v", set, changes, err)
	}
	if live, _ := st.ListKeys(ctx, "demo"); live[1].Role != core.RoleRead {
		t.Fatal("the dry run changed a role")
	}
	// bot-1 read -> change and ops admin -> change: demo's own admin key is left, so the batch passes.
	if set, _, changes, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"], ids["ops"]}, core.RoleChange, keyAudit, false); err != nil ||
		set == nil || set.Title != "Set the role of 2 keys to change" || len(changes) != 2 {
		t.Fatalf("two keys to change: %+v %+v %v", set, changes, err)
	}
	if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["admin"]}, core.RoleChange, keyAudit, false); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("demote every admin: %v", err)
	}
	if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["ops"]}, "owner", keyAudit, false); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), `role must be call, read, change or admin, not "owner"`) {
		t.Fatalf("bad role: %v", err)
	}
	if _, _, _, err := st.RevokeKeys(ctx, "demo", []string{ids["bot-2"]}, keyAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, core.RoleCall, keyAudit, false); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "key bot-2 is revoked; a revoked key keeps its role") {
		t.Fatalf("revoked key: %v", err)
	}
	if live, _ := st.ListKeys(ctx, "demo"); live[1].Role != core.RoleChange {
		t.Fatalf("a refused batch changed bot-1: %+v", live[1])
	}
	// A key bound to a tenant takes only the call or change role.
	bound := core.APIKey{ID: core.NewID(), Project: "demo", Name: "ci-bot", Role: core.RoleCall, Prefix: "bobr_ci", Tenant: "t1"}
	if _, err := st.CreateKey(ctx, bound, fmt.Sprintf("%064x", 200), keyAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{bound.ID}, core.RoleRead, keyAudit, false); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "key ci-bot: tenant and grants are allowed only on call and change keys" {
		t.Fatalf("bound key: %v", err)
	}
	_, keys, changes, err = st.UpdateKeyRoles(ctx, "demo", []string{bound.ID}, core.RoleChange, keyAudit, false)
	if err != nil || keys[0].Tenant != "t1" || string(changes[0].After) != `{"name":"ci-bot","role":"change","tenant":"t1"}` {
		t.Fatalf("bound key to change: %+v %+v %v", keys, changes, err)
	}
}
