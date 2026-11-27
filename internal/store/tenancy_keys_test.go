// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var tkAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

// tkBox is a real box of purpose tenant_keys on a random master key.
func tkBox(t *testing.T) *secretbox.Box {
	t.Helper()
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	box, err := secretbox.New(master, secretbox.PurposeTenantKeys)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// tkKey is a tenant key with a fresh id, plain sealed under its AAD, as the handler builds it.
func tkKey(t *testing.T, box *secretbox.Box, project, tenant, vendor, plain string) core.TenantKey {
	t.Helper()
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := "tk_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
	sealed, err := box.Seal([]byte(plain), secretbox.TenantKeyAAD(project, tenant, vendor, id))
	if err != nil {
		t.Fatal(err)
	}
	return core.TenantKey{ID: id, Project: project, Tenant: tenant, Vendor: vendor, Hint: plain[len(plain)-4:],
		Verified: "ok", Sealed: sealed, CreatedBy: "not-the-actor"}
}

// tkPut puts k and fails the test on an error.
func tkPut(t *testing.T, st *store.PG, k core.TenantKey) (*core.TenantKey, *core.Change) {
	t.Helper()
	got, ch, err := st.PutTenantKey(context.Background(), k, tkAudit)
	if err != nil {
		t.Fatalf("put %s/%s: %v", k.Tenant, k.Vendor, err)
	}
	return got, ch
}

// tkFields decodes a change row's before or after.
func tkFields(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return m
}

// tkCount answers one count(*) query.
func tkCount(t *testing.T, st *store.PG, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := st.Pool().QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func tkSealed(t *testing.T, st *store.PG, id string) []byte {
	t.Helper()
	var b []byte
	if err := st.Pool().QueryRow(context.Background(), `SELECT sealed FROM tenant_keys WHERE id = $1`, id).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func tkList(t *testing.T, st *store.PG, project, tenant, vendor string) []core.TenantKey {
	t.Helper()
	keys, _, err := st.ListTenantKeys(context.Background(), project, tenant, vendor, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// TestTenantKeyPutAndList: a put answers the key without its sealed bytes, by the actor; the list has it; the
// change row names the key and never carries it.
func TestTenantKeyPutAndList(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k := tkKey(t, tkBox(t), "demo", "acme", "fake-a", "acme-1")
	got, ch := tkPut(t, st, k)
	if got.ID != k.ID || got.Project != "demo" || got.Tenant != "acme" || got.Vendor != "fake-a" || got.Hint != "me-1" ||
		got.Verified != "ok" || got.Mode != core.KeyModeFallback || got.CreatedBy != "admin" || got.Sealed != nil ||
		got.RevokedAt != nil || got.Privacy != nil || got.CreatedAt.IsZero() || got.CreatedAt.Location() != time.UTC {
		t.Errorf("put answered %+v", got)
	}
	list := tkList(t, st, "demo", "", "")
	if len(list) != 1 || list[0].ID != k.ID || list[0].Sealed != nil || list[0].CreatedBy != "admin" {
		t.Fatalf("list = %+v", list)
	}

	stored, err := st.ListChanges(ctx, "demo", core.KindTenantKey, "acme/fake-a", 0, 10)
	if err != nil || len(stored) != 1 || stored[0].ID != ch.ID {
		t.Fatalf("changes %+v (%v), want the put's", stored, err)
	}
	for _, c := range []core.Change{*ch, stored[0]} {
		if c.Kind != core.KindTenantKey || c.Name != "acme/fake-a" || c.Version != 1 || len(c.Before) != 0 ||
			c.Actor != "admin" || c.Reason != "test" {
			t.Errorf("change = %+v", c)
		}
		after := tkFields(t, c.After)
		want := map[string]any{"id": k.ID, "tenant": "acme", "vendor": "fake-a", "hint": "me-1", "verified": "ok", "mode": "fallback"}
		if !reflect.DeepEqual(after, want) {
			t.Errorf("after = %v, want %v", after, want)
		}
		if strings.Contains(string(c.After), "sealed") || bytes.Contains(c.After, k.Sealed) ||
			strings.Contains(string(c.After), base64.StdEncoding.EncodeToString(k.Sealed)) {
			t.Errorf("the change row carries the sealed key: %s", c.After)
		}
	}
}

// TestTenantKeyReplace: a second put for the same tenant and vendor revokes and shreds the first.
func TestTenantKeyReplace(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	first, _ := tkPut(t, st, tkKey(t, box, "demo", "acme", "fake-a", "acme-1"))
	second, ch := tkPut(t, st, tkKey(t, box, "demo", "acme", "fake-a", "acme-2"))
	if second.ID == first.ID || second.Hint != "me-2" {
		t.Fatalf("replace answered %+v after %+v", second, first)
	}
	var revokedBy string
	var revokedAt *time.Time
	var sealed []byte
	if err := st.Pool().QueryRow(ctx, `SELECT revoked_at, revoked_by, sealed FROM tenant_keys WHERE id = $1`, first.ID).
		Scan(&revokedAt, &revokedBy, &sealed); err != nil {
		t.Fatal(err)
	}
	if revokedAt == nil || revokedBy != "admin" || sealed != nil {
		t.Errorf("the replaced row: revoked_at %v, revoked_by %q, sealed %x", revokedAt, revokedBy, sealed)
	}
	if n := tkCount(t, st, `SELECT count(*) FROM tenant_keys WHERE project = 'demo' AND revoked_at IS NULL`); n != 1 {
		t.Errorf("%d live rows, want 1", n)
	}
	if ch.Version != 2 || tkFields(t, ch.Before)["id"] != first.ID || tkFields(t, ch.After)["id"] != second.ID {
		t.Errorf("the replace's change: version %d, before %s, after %s", ch.Version, ch.Before, ch.After)
	}
}

// TestTenantKeyRevokeShreds: a revoked key is gone, not hidden.
func TestTenantKeyRevokeShreds(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k, _ := tkPut(t, st, tkKey(t, tkBox(t), "demo", "acme", "fake-a", "acme-1"))
	got, ch, err := st.RevokeTenantKey(ctx, "demo", "acme", "fake-a", tkAudit)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != k.ID || got.RevokedAt == nil || got.Sealed != nil {
		t.Errorf("revoke answered %+v", got)
	}
	if sealed := tkSealed(t, st, k.ID); sealed != nil {
		t.Errorf("the revoked row still holds %x", sealed)
	}
	if list := tkList(t, st, "demo", "", ""); len(list) != 0 {
		t.Errorf("list after revoke = %+v", list)
	}
	if ch.Version != 2 || len(ch.After) != 0 || tkFields(t, ch.Before)["id"] != k.ID {
		t.Errorf("the revoke's change: %+v", ch)
	}
	if _, _, err := st.RevokeTenantKey(ctx, "demo", "acme", "fake-a", tkAudit); !errors.Is(err, core.ErrNotFound) ||
		err.Error() != "this tenant has no live key for fake-a" {
		t.Errorf("a second revoke: %v, want ErrNotFound", err)
	}
}

// TestTenantKeyCap: at most 10,000 live keys per project; a replace does not count.
func TestTenantKeyCap(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		SELECT 'tk_' || lpad(g::text, 26, '0'), 'demo', 't' || g, 'fake-a', '\x01'::bytea, 'abcd', 'ok', 'ci'
		FROM generate_series(1, 9999) g`); err != nil {
		t.Fatal(err)
	}
	tkPut(t, st, tkKey(t, box, "demo", "new-1", "fake-a", "key-1")) // the 10,000th
	_, _, err := st.PutTenantKey(ctx, tkKey(t, box, "demo", "new-2", "fake-a", "key-2"), tkAudit)
	if !errors.Is(err, core.ErrConflict) || err.Error() != "the project has 10000 live tenant keys, the most it may have" {
		t.Fatalf("a key over the cap: %v, want ErrConflict", err)
	}
	tkPut(t, st, tkKey(t, box, "demo", "new-1", "fake-a", "key-3")) // a replace at the cap
	if _, _, err := st.RevokeTenantKey(ctx, "demo", "t1", "fake-a", tkAudit); err != nil {
		t.Fatal(err)
	}
	tkPut(t, st, tkKey(t, box, "demo", "new-2", "fake-a", "key-2"))
	if n := tkCount(t, st, `SELECT count(*) FROM tenant_keys WHERE project = 'demo' AND revoked_at IS NULL`); n != core.MaxTenantKeys {
		t.Errorf("%d live keys, want %d", n, core.MaxTenantKeys)
	}
}

// TestTenantKeyListPages: paging by tenant then vendor, the filters, and no revoked key.
func TestTenantKeyListPages(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	for _, tv := range [][2]string{{"b", "fake-a"}, {"a", "fake-b"}, {"a", "fake-a"}, {"c", "fake-a"}} {
		tkPut(t, st, tkKey(t, box, "demo", tv[0], tv[1], "key-"+tv[0]+tv[1]))
	}
	if _, _, err := st.RevokeTenantKey(ctx, "demo", "c", "fake-a", tkAudit); err != nil {
		t.Fatal(err)
	}
	names := func(keys []core.TenantKey) []string {
		var out []string
		for _, k := range keys {
			out = append(out, k.Tenant+"/"+k.Vendor)
		}
		return out
	}
	page, next, err := st.ListTenantKeys(ctx, "demo", "", "", 2, "")
	if err != nil || !slices.Equal(names(page), []string{"a/fake-a", "a/fake-b"}) || next == "" {
		t.Fatalf("page 1: %q, next %q, %v", names(page), next, err)
	}
	page, next, err = st.ListTenantKeys(ctx, "demo", "", "", 2, next)
	if err != nil || !slices.Equal(names(page), []string{"b/fake-a"}) || next != "" {
		t.Fatalf("page 2: %q, next %q, %v", names(page), next, err)
	}
	// One key a page: a page also breaks inside one tenant, between its vendors.
	var walk []string
	for cursor, n := "", 0; ; n++ {
		if n == 5 {
			t.Fatalf("the limit-1 walk has not ended: %q", walk)
		}
		page, cursor, err = st.ListTenantKeys(ctx, "demo", "", "", 1, cursor)
		if err != nil || len(page) > 1 {
			t.Fatalf("limit-1 page %d: %q, %v", n, names(page), err)
		}
		walk = append(walk, names(page)...)
		if cursor == "" {
			break
		}
	}
	if !slices.Equal(walk, []string{"a/fake-a", "a/fake-b", "b/fake-a"}) {
		t.Errorf("the limit-1 walk: %q", walk)
	}
	if got := names(tkList(t, st, "demo", "a", "")); !slices.Equal(got, []string{"a/fake-a", "a/fake-b"}) {
		t.Errorf("tenant a: %q", got)
	}
	if got := names(tkList(t, st, "demo", "", "fake-a")); !slices.Equal(got, []string{"a/fake-a", "b/fake-a"}) {
		t.Errorf("vendor fake-a: %q", got)
	}
	if got := names(tkList(t, st, "demo", "c", "")); got != nil {
		t.Errorf("the revoked key is listed: %q", got)
	}
	for _, c := range []struct {
		limit  int
		cursor string
	}{{0, "xyz"}, {0, "!!"}, {0, base64.RawURLEncoding.EncodeToString([]byte("\xff\x00fake-a"))}, {501, ""}, {-1, ""}} {
		if _, _, err := st.ListTenantKeys(ctx, "demo", "", "", c.limit, c.cursor); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("limit %d, cursor %q: %v, want ErrInvalid", c.limit, c.cursor, err)
		}
	}
	if keys, next, err := st.ListTenantKeys(ctx, "other", "", "", 0, ""); err != nil || keys == nil || len(keys) != 0 || next != "" {
		t.Errorf("a project with none: %v %q %v, want an empty list", keys, next, err)
	}
}

// TestTenantKeyModeDefaultAndKept: a first key is fallback; a replace without a mode keeps the old key's.
func TestTenantKeyModeDefaultAndKept(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	for i, mode := range []struct{ put, want core.TenantKeyMode }{
		{"", core.KeyModeFallback},
		{core.KeyModeExclusive, core.KeyModeExclusive},
		{"", core.KeyModeExclusive},
		{core.KeyModeFallback, core.KeyModeFallback},
	} {
		k := tkKey(t, box, "demo", "acme", "fake-a", "acme-1")
		k.Mode = mode.put
		got, ch := tkPut(t, st, k)
		if got.Mode != mode.want || tkFields(t, ch.After)["mode"] != string(mode.want) {
			t.Errorf("put %d with mode %q: stored %q, change after %s; want %q", i, mode.put, got.Mode, ch.After, mode.want)
		}
	}
	k := tkKey(t, box, "demo", "acme", "fake-a", "acme-2")
	k.Mode = "maybe"
	if _, _, err := st.PutTenantKey(ctx, k, tkAudit); !errors.Is(err, core.ErrInvalid) || err.Error() != `mode must be fallback or exclusive, not "maybe"` {
		t.Errorf("mode maybe: %v, want ErrInvalid", err)
	}
	if n := tkCount(t, st, `SELECT count(*) FROM tenant_keys WHERE id = $1`, k.ID); n != 0 {
		t.Error("mode maybe wrote a row")
	}
	if n := tkCount(t, st, `SELECT count(*) FROM registry_changes WHERE kind = 'tenant_key'`); n != 4 {
		t.Errorf("%d change rows, want 4", n)
	}
}

// TestTenantKeySetMode: a mode change keeps the id and the sealed value, and an unchanged mode writes nothing.
func TestTenantKeySetMode(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k, put := tkPut(t, st, tkKey(t, tkBox(t), "demo", "acme", "fake-a", "acme-1"))
	sealed := tkSealed(t, st, k.ID)

	got, ch, err := st.SetTenantKeyMode(ctx, "demo", "acme", "fake-a", core.KeyModeExclusive, tkAudit)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != k.ID || got.Mode != core.KeyModeExclusive || got.Sealed != nil || ch == nil || ch.Version != put.Version+1 ||
		ch.Kind != core.KindTenantKey || ch.Name != "acme/fake-a" {
		t.Fatalf("set mode answered %+v, change %+v", got, ch)
	}
	before, after := tkFields(t, ch.Before), tkFields(t, ch.After)
	if before["mode"] != "fallback" || after["mode"] != "exclusive" {
		t.Errorf("before %v, after %v", before, after)
	}
	delete(before, "mode")
	delete(after, "mode")
	if !reflect.DeepEqual(before, after) {
		t.Errorf("before and after differ in more than the mode: %v, %v", before, after)
	}
	if again := tkSealed(t, st, k.ID); !bytes.Equal(again, sealed) {
		t.Error("the mode change changed the sealed value")
	}

	n := tkCount(t, st, `SELECT count(*) FROM registry_changes WHERE kind = 'tenant_key'`)
	got, ch, err = st.SetTenantKeyMode(ctx, "demo", "acme", "fake-a", core.KeyModeExclusive, tkAudit)
	if err != nil || ch != nil || got.ID != k.ID || got.Mode != core.KeyModeExclusive {
		t.Errorf("the same mode again: %+v, change %+v, %v; want the key and no change", got, ch, err)
	}
	if again := tkCount(t, st, `SELECT count(*) FROM registry_changes WHERE kind = 'tenant_key'`); again != n {
		t.Errorf("an unchanged mode wrote %d change rows", again-n)
	}
	for _, mode := range []core.TenantKeyMode{"", "maybe"} {
		if _, _, err := st.SetTenantKeyMode(ctx, "demo", "acme", "fake-a", mode, tkAudit); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("mode %q: %v, want ErrInvalid", mode, err)
		}
	}
	if _, _, err := st.SetTenantKeyMode(ctx, "demo", "nobody", "fake-a", core.KeyModeFallback, tkAudit); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("no live key: %v, want ErrNotFound", err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if snap.TenantKeys[k.ID].Mode != core.KeyModeExclusive {
		t.Errorf("the snapshot has mode %q", snap.TenantKeys[k.ID].Mode)
	}
}

// TestTenantKeyInputChecks: each bad input is ErrInvalid, and nothing is written.
func TestTenantKeyInputChecks(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	for name, edit := range map[string]func(*core.TenantKey, *core.Audit){
		"an id without tk_":          func(k *core.TenantKey, _ *core.Audit) { k.ID = "xx" + k.ID[2:] },
		"a short id":                 func(k *core.TenantKey, _ *core.Audit) { k.ID = k.ID[:20] },
		"an empty tenant":            func(k *core.TenantKey, _ *core.Audit) { k.Tenant = "" },
		"a tenant with a line break": func(k *core.TenantKey, _ *core.Audit) { k.Tenant = "acme\n" },
		"a tenant of 257 bytes":      func(k *core.TenantKey, _ *core.Audit) { k.Tenant = strings.Repeat("a", 257) },
		"a tenant with a space":      func(k *core.TenantKey, _ *core.Audit) { k.Tenant = " acme" },
		"a tenant ending in a tab":   func(k *core.TenantKey, _ *core.Audit) { k.Tenant = "acme\t" },
		"vendor Bad Name":            func(k *core.TenantKey, _ *core.Audit) { k.Vendor = "Bad Name" },
		"no sealed value":            func(k *core.TenantKey, _ *core.Audit) { k.Sealed = nil },
		"verified maybe":             func(k *core.TenantKey, _ *core.Audit) { k.Verified = "maybe" },
		"a hint of 5 characters":     func(k *core.TenantKey, _ *core.Audit) { k.Hint = "cme-1" },
		"no reason":                  func(_ *core.TenantKey, a *core.Audit) { a.Reason = "" },
	} {
		k, a := tkKey(t, box, "demo", "acme", "fake-a", "acme-1"), tkAudit
		edit(&k, &a)
		if _, _, err := st.PutTenantKey(ctx, k, a); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if n := tkCount(t, st, `SELECT count(*) FROM tenant_keys`); n != 0 {
		t.Errorf("%d rows written", n)
	}
	if n := tkCount(t, st, `SELECT count(*) FROM registry_changes WHERE kind = 'tenant_key'`); n != 0 {
		t.Errorf("%d change rows written", n)
	}
	noReason := core.Audit{Actor: "admin", ActorKind: "key"}
	if _, _, err := st.SetTenantKeyMode(ctx, "demo", "acme", "fake-a", core.KeyModeFallback, noReason); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a mode change without a reason: %v", err)
	}
	if _, _, err := st.RevokeTenantKey(ctx, "demo", "acme", "fake-a", noReason); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a revoke without a reason: %v", err)
	}
}

// TestTenantKeyConcurrentPuts: the project lock holds the replace: one live row, and versions 1 to 8.
func TestTenantKeyConcurrentPuts(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	keys := make([]core.TenantKey, 8)
	for i := range keys {
		keys[i] = tkKey(t, box, "demo", "acme", "fake-a", "acme-key-"+string(rune('a'+i)))
	}
	var wg sync.WaitGroup
	errs := make([]error, len(keys))
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = st.PutTenantKey(ctx, keys[i], tkAudit)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("put %d: %v", i, err)
		}
	}
	if n := tkCount(t, st, `SELECT count(*) FROM tenant_keys WHERE revoked_at IS NULL`); n != 1 {
		t.Errorf("%d live rows, want 1", n)
	}
	changes, err := st.ListChanges(ctx, "demo", core.KindTenantKey, "acme/fake-a", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var versions []int64
	for _, c := range changes {
		versions = append(versions, c.Version)
	}
	slices.Sort(versions)
	if !slices.Equal(versions, []int64{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Errorf("versions %v, want 1 to 8", versions)
	}
}

// TestTenantKeySnapshot: the store and loadTenancy agree on the live key and its sealed bytes.
func TestTenantKeySnapshot(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k := tkKey(t, tkBox(t), "demo", "acme", "fake-a", "acme-1")
	tkPut(t, st, k)
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.TenantKeys[k.ID]; !bytes.Equal(got.Sealed, k.Sealed) || got.Mode != core.KeyModeFallback {
		t.Errorf("snapshot key = %+v", got)
	}
	if got := snap.TenantKeyIDs["acme\x00fake-a"]; got != k.ID {
		t.Errorf(`TenantKeyIDs["acme\x00fake-a"] = %q, want %s`, got, k.ID)
	}
	if _, _, err := st.RevokeTenantKey(ctx, "demo", "acme", "fake-a", tkAudit); err != nil {
		t.Fatal(err)
	}
	if snap, err = st.LoadSnapshot(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if len(snap.TenantKeys) != 0 || len(snap.TenantKeyIDs) != 0 {
		t.Errorf("after revoke: %+v %+v", snap.TenantKeys, snap.TenantKeyIDs)
	}
}

// TestTenantKeyProjectsApart: one project never sees or revokes another's key.
func TestTenantKeyProjectsApart(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "p1")
	newProject(t, st, "p2")
	tkPut(t, st, tkKey(t, tkBox(t), "p2", "acme", "fake-a", "acme-1"))
	if list := tkList(t, st, "p1", "", ""); len(list) != 0 {
		t.Errorf("p1 lists %+v", list)
	}
	if _, _, err := st.RevokeTenantKey(ctx, "p1", "acme", "fake-a", tkAudit); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("revoke in p1: %v, want ErrNotFound", err)
	}
	if _, _, err := st.SetTenantKeyMode(ctx, "p1", "acme", "fake-a", core.KeyModeExclusive, tkAudit); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("mode in p1: %v, want ErrNotFound", err)
	}
	if list := tkList(t, st, "p2", "", ""); len(list) != 1 || list[0].Mode != core.KeyModeFallback {
		t.Errorf("p2 lists %+v", list)
	}
}

// TestTenantKeyClaimsKept: a key's privacy claims are stored, listed and put on the change row as given.
func TestTenantKeyClaimsKept(t *testing.T) {
	st := testdb.Store(t)
	newProject(t, st, "demo")
	k := tkKey(t, tkBox(t), "demo", "acme", "fake-a", "acme-1")
	k.Privacy = &core.VendorPrivacy{ZDR: core.PrivacyAccount, Regions: []string{"eu-west-1"}, Evidence: "test DPA"}
	_, ch := tkPut(t, st, k)
	list := tkList(t, st, "demo", "acme", "fake-a")
	if len(list) != 1 || !reflect.DeepEqual(list[0].Privacy, k.Privacy) {
		t.Fatalf("list = %+v", list)
	}
	privacy, _ := tkFields(t, ch.After)["privacy"].(map[string]any)
	if privacy["zdr"] != "account" || privacy["evidence"] != "test DPA" {
		t.Errorf("change after = %s", ch.After)
	}
}
