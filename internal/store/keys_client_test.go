// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// A key keeps the client it was made for: in its row, in every read, and in each change row it writes.
func TestKeyClient(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")

	key := core.APIKey{ID: core.NewID(), Project: "demo", Name: "coder", Role: core.RoleCall, Prefix: "bobr_coder00", Client: "claude-code"}
	ch, err := st.CreateKey(ctx, key, "hash-coder", audit)
	if err != nil {
		t.Fatal(err)
	}
	if !sameJSON(t, ch.After, `{"name":"coder","role":"call","client":"claude-code"}`) {
		t.Fatalf("create change after: %s", ch.After)
	}
	found, err := st.FindKey(ctx, "hash-coder")
	if err != nil || found.Client != "claude-code" {
		t.Fatalf("find key: %+v %v", found, err)
	}
	byHash, err := st.FindKeys(ctx, []string{"hash-coder"})
	if err != nil || byHash["hash-coder"].Client != "claude-code" {
		t.Fatalf("find keys: %+v %v", byHash, err)
	}
	clients := func() map[string]string {
		t.Helper()
		keys, err := st.ListKeys(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, k := range keys {
			out[k.Name] = k.Client
		}
		return out
	}
	if got := clients(); got["coder"] != "claude-code" || got["admin"] != "" {
		t.Fatalf("list: %v", got)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil || snap.Keys["hash-coder"].Client != "claude-code" {
		t.Fatalf("snapshot key: %+v %v", snap, err)
	}

	// A role change and a rename keep it, on the key and on both sides of the change row.
	_, changed, chs, err := st.UpdateKeyRoles(ctx, "demo", []string{key.ID}, core.RoleChange, audit, false)
	if err != nil || len(changed) != 1 || changed[0].Client != "claude-code" || len(chs) != 1 ||
		!sameJSON(t, chs[0].Before, `{"name":"coder","role":"call","client":"claude-code"}`) ||
		!sameJSON(t, chs[0].After, `{"name":"coder","role":"change","client":"claude-code"}`) {
		t.Fatalf("role change: %+v %+v %v", changed, chs, err)
	}
	_, renamed, chs, err := st.RenameKey(ctx, "demo", key.ID, "coder-2", audit, false)
	if err != nil || renamed.Client != "claude-code" || len(chs) == 0 ||
		!sameJSON(t, chs[0].Before, `{"name":"coder","role":"change","client":"claude-code"}`) ||
		!sameJSON(t, chs[0].After, `{"name":"coder-2","role":"change","client":"claude-code"}`) {
		t.Fatalf("rename: %+v %+v %v", renamed, chs, err)
	}
	revoked, rch, err := st.RevokeKey(ctx, "demo", key.ID, audit)
	if err != nil || revoked.Client != "claude-code" ||
		!sameJSON(t, rch.Before, `{"name":"coder-2","role":"change","client":"claude-code"}`) {
		t.Fatalf("revoke: %+v %+v %v", revoked, rch, err)
	}

	// A client out of the rule is refused, and nothing is stored.
	bad := core.APIKey{ID: core.NewID(), Project: "demo", Name: "odd", Role: core.RoleCall, Prefix: "bobr_odd0000", Client: "Claude Code"}
	if _, err := st.CreateKey(ctx, bad, "hash-odd", audit); !errors.Is(err, core.ErrInvalid) || err.Error() != core.KeyClientRule {
		t.Fatalf("a bad client: %v, want ErrInvalid %q", err, core.KeyClientRule)
	}
	if _, has := clients()["odd"]; has {
		t.Fatal("a refused key was stored")
	}
}
