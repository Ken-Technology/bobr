// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TouchKeys keeps the later of the stored time and the given one, skips an id no key has, and writes nothing for
// an empty map. ListKeys answers the time in UTC, and nil for a key never touched.
func TestTouchKeysKeepsTheLaterTime(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	a := core.APIKey{ID: core.NewID(), Project: "demo", Name: "support-bot", Role: core.RoleCall, Prefix: "bobr_suppbot"}
	b := core.APIKey{ID: core.NewID(), Project: "demo", Name: "search-bot", Role: core.RoleCall, Prefix: "bobr_srchbot"}
	for _, k := range []core.APIKey{a, b} {
		if _, err := st.CreateKey(ctx, k, "hash-"+k.Name, audit); err != nil {
			t.Fatal(err)
		}
	}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	if err := st.TouchKeys(ctx, map[string]time.Time{a.ID: t2.In(time.FixedZone("east", 3*3600)), "no-such-key": t2}); err != nil {
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, map[string]time.Time{a.ID: t1}); err != nil { // older: kept out
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, map[string]time.Time{}); err != nil { // nothing to write
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, nil); err != nil {
		t.Fatal(err)
	}
	used := lastUsed(t, st, "demo")
	if got := used["support-bot"]; got == nil || !got.Equal(t2) || got.Location() != time.UTC {
		t.Errorf("support-bot last used %v, want %v in UTC", got, t2)
	}
	if got := used["search-bot"]; got != nil {
		t.Errorf("search-bot last used %v, want none", got)
	}

	// A later time replaces the stored one.
	t3 := t2.Add(time.Minute)
	if err := st.TouchKeys(ctx, map[string]time.Time{a.ID: t3, b.ID: t1}); err != nil {
		t.Fatal(err)
	}
	used = lastUsed(t, st, "demo")
	if got := used["support-bot"]; got == nil || !got.Equal(t3) {
		t.Errorf("support-bot last used %v, want %v", got, t3)
	}
	if got := used["search-bot"]; got == nil || !got.Equal(t1) {
		t.Errorf("search-bot last used %v, want %v", got, t1)
	}

	// The key check's reads stay as they were: they never read the column.
	found, err := st.FindKey(ctx, "hash-support-bot")
	if err != nil || found.LastUsedAt != nil {
		t.Errorf("FindKey: %+v %v, want no last use", found, err)
	}
}

// A key's last use is not config: TouchKeys writes no change row, the key check's batch lookup (FindKeys) does not
// read it, and the change row of a used key's revoke holds its name and role only, as it always has. A revoked key
// keeps the last use it had.
func TestTouchKeysLeavesTheAuditAndTheKeyCheckAlone(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "support-bot", Role: core.RoleCall, Prefix: "bobr_suppbot"}
	if _, err := st.CreateKey(ctx, k, "hash-support-bot", audit); err != nil {
		t.Fatal(err)
	}
	last, err := st.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := st.TouchKeys(ctx, map[string]time.Time{k.ID: at}); err != nil {
		t.Fatal(err)
	}
	if now, _ := st.LastChangeID(ctx, "demo"); now != last {
		t.Fatalf("TouchKeys wrote a change row: the last change id went from %d to %d", last, now)
	}
	found, err := st.FindKeys(ctx, []string{"hash-support-bot"})
	if got, ok := found["hash-support-bot"]; err != nil || !ok || got.LastUsedAt != nil {
		t.Fatalf("FindKeys: %+v %v, want the key with no last use", found, err)
	}

	_, ch, err := st.RevokeKey(ctx, "demo", k.ID, audit)
	if err != nil || ch == nil || !sameJSON(t, ch.Before, `{"name":"support-bot","role":"call"}`) {
		t.Fatalf("revoke: %+v %v", ch, err)
	}
	if got := lastUsed(t, st, "demo")["support-bot"]; got == nil || !got.Equal(at) {
		t.Errorf("the revoked key's last use %v, want %v", got, at)
	}
}

// A use noted just before a revoke can reach the database after it: TouchKeys then records the use and nothing
// else, so the key stays revoked, the key check still refuses it, and no change row is written.
func TestTouchKeysAfterARevokeLeavesTheKeyRevoked(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "support-bot", Role: core.RoleCall, Prefix: "bobr_suppbot"}
	if _, err := st.CreateKey(ctx, k, "hash-support-bot", audit); err != nil {
		t.Fatal(err)
	}
	revoked, _, err := st.RevokeKey(ctx, "demo", k.ID, audit)
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("revoke: %+v %v", revoked, err)
	}
	last, err := st.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	at := revoked.RevokedAt.Add(time.Second)
	if err := st.TouchKeys(ctx, map[string]time.Time{k.ID: at}); err != nil {
		t.Fatal(err)
	}
	if now, _ := st.LastChangeID(ctx, "demo"); now != last {
		t.Errorf("TouchKeys wrote a change row: the last change id went from %d to %d", last, now)
	}
	found, err := st.FindKey(ctx, "hash-support-bot")
	if err != nil || found.RevokedAt == nil || !found.RevokedAt.Equal(*revoked.RevokedAt) || found.Role != core.RoleCall {
		t.Fatalf("FindKey after the touch: %+v %v, want it revoked at %v with role call", found, err, revoked.RevokedAt)
	}
	if got := lastUsed(t, st, "demo")["support-bot"]; got == nil || !got.Equal(at) {
		t.Errorf("the revoked key's last use %v, want %v", got, at)
	}
}

// lastUsed is each key of the project's LastUsedAt from ListKeys, by name.
func lastUsed(t *testing.T, st *store.PG, project string) map[string]*time.Time {
	t.Helper()
	keys, err := st.ListKeys(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*time.Time{}
	for _, k := range keys {
		out[k.Name] = k.LastUsedAt
	}
	return out
}
