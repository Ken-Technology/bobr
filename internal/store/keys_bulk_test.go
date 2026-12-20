// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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
	if _, _, _, err := st.RevokeKeys(ctx, "demo", []string{ids["ops"]}, core.Audit{Reason: "test", ActorKind: "key"}, false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("no actor: %v", err)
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

// TestKeyBatchesRaceForTheLastAdmin: two batches at once that each take away one of the project's two admin keys
// cannot both pass, whether they revoke or demote; the one that loses writes nothing.
func TestKeyBatchesRaceForTheLastAdmin(t *testing.T) {
	ctx := context.Background()
	revoke := func(st *store.PG, id string) error {
		_, _, _, err := st.RevokeKeys(ctx, "demo", []string{id}, keyAudit, false)
		return err
	}
	demote := func(st *store.PG, id string) error {
		_, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{id}, core.RoleRead, keyAudit, false)
		return err
	}
	for _, tc := range []struct {
		name          string
		first, second func(*store.PG, string) error
	}{
		{"revoke and revoke", revoke, revoke},
		{"demote and demote", demote, demote},
		{"revoke and demote", revoke, demote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, ids := bulkKeys(t)
			start := make(chan struct{})
			errs := make(chan error, 2)
			for i, id := range []string{ids["admin"], ids["ops"]} {
				write := tc.first
				if i == 1 {
					write = tc.second
				}
				go func() {
					<-start
					errs <- write(st, id)
				}()
			}
			close(start)
			var passed, refused int
			for range 2 {
				switch err := <-errs; {
				case err == nil:
					passed++
				case errors.Is(err, core.ErrConflict):
					refused++
				default:
					t.Fatalf("unexpected error: %v", err)
				}
			}
			if passed != 1 || refused != 1 {
				t.Fatalf("%d passed and %d refused, want one each", passed, refused)
			}
			keys, err := st.ListKeys(ctx, "demo")
			if err != nil {
				t.Fatal(err)
			}
			live := 0
			for _, k := range keys {
				if k.Role == core.RoleAdmin && k.RevokedAt == nil {
					live++
				}
			}
			if live != 1 {
				t.Fatalf("%d live admin keys, want 1: %+v", live, keys)
			}
		})
	}
}

// TestKeyBatchRefusals: a key holding grants takes only call or change, a dry run refuses what the write would, and
// a refused batch writes no change row, set or role.
func TestKeyBatchRefusals(t *testing.T) {
	ctx := context.Background()
	st, ids := bulkKeys(t)
	granted := core.APIKey{ID: core.NewID(), Project: "demo", Name: "tenant-admin", Role: core.RoleChange, Prefix: "bobr_ta",
		Grants: []string{core.GrantTenantKeys}}
	if _, err := st.CreateKey(ctx, granted, fmt.Sprintf("%064x", 300), keyAudit); err != nil {
		t.Fatal(err)
	}
	before, err := st.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, dryRun := range []bool{true, false} {
		_, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"], granted.ID}, core.RoleRead, keyAudit, dryRun)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != "key tenant-admin: tenant and grants are allowed only on call and change keys" {
			t.Errorf("dry run %v, grants to read: %v", dryRun, err)
		}
		if _, _, _, err := st.RevokeKeys(ctx, "demo", []string{ids["admin"], ids["ops"]}, keyAudit, dryRun); !errors.Is(err, core.ErrConflict) {
			t.Errorf("dry run %v, both admin keys: %v", dryRun, err)
		}
		if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["ops"], ids["admin"]}, core.RoleCall, keyAudit, dryRun); !errors.Is(err, core.ErrConflict) {
			t.Errorf("dry run %v, demote both admin keys: %v", dryRun, err)
		}
	}
	// The granted key still moves between call and change, and its change rows hold its grants.
	_, keys, changes, err := st.UpdateKeyRoles(ctx, "demo", []string{granted.ID}, core.RoleCall, keyAudit, false)
	if err != nil || keys[0].Role != core.RoleCall || len(changes) != 1 ||
		string(changes[0].After) != `{"name":"tenant-admin","role":"call","grants":["tenant_keys"]}` {
		t.Fatalf("granted key to call: %+v %+v %v", keys, changes, err)
	}
	after, err := st.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before)+1 {
		t.Fatalf("the refused batches wrote %d change rows", len(after)-len(before)-1)
	}
	live, _ := st.ListKeys(ctx, "demo")
	for _, k := range live {
		if k.RevokedAt != nil || (k.Name != "tenant-admin" && k.Role != map[string]core.Role4Key{
			"admin": core.RoleAdmin, "bot-1": core.RoleChange, "bot-2": core.RoleChange, "ops": core.RoleAdmin}[k.Name]) {
			t.Fatalf("a refused batch changed key %+v", k)
		}
	}
}

// TestRevokeKeyBesideBatches: the single revoke is what it was: no change set on its row, and its own words for
// the last admin key. A batch's key and another project's key of the same name are left alone.
func TestRevokeKeyBesideBatches(t *testing.T) {
	ctx := context.Background()
	st, ids := bulkKeys(t)
	newProject(t, st, "other")
	twin := core.APIKey{ID: core.NewID(), Project: "other", Name: "bot-1", Role: core.RoleChange, Prefix: "bobr_twin"}
	if _, err := st.CreateKey(ctx, twin, fmt.Sprintf("%064x", 400), keyAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, core.RoleRead, keyAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.RevokeKeys(ctx, "demo", []string{ids["bot-1"], ids["bot-2"]}, keyAudit, false); err != nil {
		t.Fatal(err)
	}
	others, _ := st.ListKeys(ctx, "other")
	if len(others) != 2 || others[1].Name != "bot-1" || others[1].Role != core.RoleChange || others[1].RevokedAt != nil {
		t.Fatalf("another project's bot-1 changed: %+v", others)
	}
	if chs, _ := st.ListChanges(ctx, "other", core.KindKey, "bot-1", 0, 0); len(chs) != 1 {
		t.Fatalf("another project's bot-1 has %d change rows, want its create only", len(chs))
	}
	key, ch, err := st.RevokeKey(ctx, "demo", ids["ops"], keyAudit)
	if err != nil || key.RevokedAt == nil || ch == nil || ch.ChangeSet != nil || ch.After != nil {
		t.Fatalf("single revoke: %+v %+v %v", key, ch, err)
	}
	if _, _, err := st.RevokeKey(ctx, "demo", ids["admin"], keyAudit); !errors.Is(err, core.ErrConflict) ||
		err.Error() != "this is the project's last admin key" {
		t.Fatalf("single revoke of the last admin key: %v", err)
	}
}

// TestKeyLocksInIDOrder: a bulk key write and the minute's last-used write lock keys in id order, so a write that
// waits for one key holds no lock on a key after it, and two such writes never wait on each other.
func TestKeyLocksInIDOrder(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	const lo, hi = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b"
	for i, id := range []string{hi, lo} { // hi first, so a scan in stored order meets it first
		key := core.APIKey{ID: id, Project: "demo", Name: fmt.Sprintf("bot-%d", i+1), Role: core.RoleChange, Prefix: fmt.Sprintf("bobr_bot%d", i+1)}
		if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 300+i), keyAudit); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Pool().Exec(ctx, `ANALYZE api_keys`); err != nil { // a 1-page table: the planner scans it in stored order
		t.Fatal(err)
	}
	waiting := func() {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			var n int
			if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				return
			}
		}
		t.Fatal("the write never waited for the held key")
	}
	for _, w := range []struct {
		what string
		run  func() error
	}{
		{"a bulk role change", func() error {
			_, _, _, err := st.UpdateKeyRoles(ctx, "demo", []string{hi, lo}, core.RoleRead, keyAudit, false)
			return err
		}},
		{"the last-used write", func() error {
			return st.TouchKeys(ctx, map[string]time.Time{hi: time.Now(), lo: time.Now()})
		}},
	} {
		holder, err := st.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := holder.Exec(ctx, `SELECT 1 FROM api_keys WHERE id = $1 FOR UPDATE`, lo); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- w.run() }()
		waiting()
		probe, err := st.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = probe.Exec(ctx, `SELECT 1 FROM api_keys WHERE id = $1 FOR UPDATE NOWAIT`, hi)
		_ = probe.Rollback(ctx)
		_ = holder.Rollback(ctx)
		if werr := <-done; werr != nil {
			t.Fatalf("%s: %v", w.what, werr)
		}
		if err != nil {
			t.Errorf("%s locked %s before %s, whose lock it waited for: %v", w.what, hi, lo, err)
		}
	}
}

// TestKeyBatchAnswersInTheOrderAsked: the keys lock in id order, and the answer and its change rows still follow the
// order of the ids asked.
func TestKeyBatchAnswersInTheOrderAsked(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	const lo, hi = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b"
	for i, id := range []string{lo, hi} {
		key := core.APIKey{ID: id, Project: "demo", Name: fmt.Sprintf("bot-%d", i+1), Role: core.RoleChange, Prefix: fmt.Sprintf("bobr_bot%d", i+1)}
		if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 500+i), keyAudit); err != nil {
			t.Fatal(err)
		}
	}
	_, keys, changes, err := st.RevokeKeys(ctx, "demo", []string{hi, lo}, keyAudit, false)
	if err != nil || len(keys) != 2 || keys[0].ID != hi || keys[1].ID != lo || keys[0].RevokedAt == nil ||
		len(changes) != 2 || changes[0].Name != "bot-2" || changes[1].Name != "bot-1" {
		t.Fatalf("revoke hi, lo: %+v %+v %v", keys, changes, err)
	}
}
