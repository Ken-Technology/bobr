// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var audit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key", OnBehalfOf: "OPS-1"}

func TestKeysAndSecretsWithAuditRows(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")

	// CreateKey and FindKey.
	k1 := core.APIKey{ID: core.NewID(), Project: "demo", Name: "k1", Role: core.RoleRead, Prefix: "bobr_k1prefx"}
	const k1Hash = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"
	ch, err := st.CreateKey(ctx, k1, k1Hash, audit)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Kind != core.KindKey || ch.Name != "k1" || ch.Version != 1 || ch.Before != nil || ch.ID == 0 ||
		ch.Reason != "test" || ch.Actor != "admin" || ch.ActorKind != "key" || ch.OnBehalfOf != "OPS-1" {
		t.Fatalf("create key change: %+v", ch)
	}
	if !sameJSON(t, ch.After, `{"name":"k1","role":"read"}`) {
		t.Fatalf("create key after: %s", ch.After)
	}
	got, err := st.FindKey(ctx, k1Hash)
	if err != nil || got.ID != k1.ID || got.Project != "demo" || got.Name != "k1" || got.Role != core.RoleRead ||
		got.Prefix != k1.Prefix || got.CreatedAt.IsZero() || got.RevokedAt != nil {
		t.Fatalf("find key: %+v %v", got, err)
	}
	dup := k1
	dup.ID = core.NewID()
	if _, err := st.CreateKey(ctx, dup, "another-hash", audit); !errors.Is(err, core.ErrExists) {
		t.Fatalf("taken key name: want ErrExists, got %v", err)
	}
	last, _ := st.LastChangeID(ctx, "demo")
	k2 := core.APIKey{ID: core.NewID(), Project: "demo", Name: "k2", Role: core.RoleRead, Prefix: "bobr_k2prefx"}
	for name, a := range map[string]core.Audit{
		"no reason":  {Actor: "admin", ActorKind: "key"},
		"no actor":   {Reason: "test", ActorKind: "key"},
		"actor kind": {Reason: "test", Actor: "admin", ActorKind: "bootstrap"},
	} {
		if _, err := st.CreateKey(ctx, k2, "k2-hash", a); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	for name, k := range map[string]core.APIKey{
		"no name":  {ID: core.NewID(), Project: "demo", Role: core.RoleRead, Prefix: "p"},
		"bad role": {ID: core.NewID(), Project: "demo", Name: "k3", Role: "owner", Prefix: "p"},
	} {
		if _, err := st.CreateKey(ctx, k, "k3-hash", audit); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if _, err := st.FindKey(ctx, "k2-hash"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused key was stored: %v", err)
	}
	if now, _ := st.LastChangeID(ctx, "demo"); now != last {
		t.Fatalf("refused key writes moved the last change from %d to %d", last, now)
	}
	if _, err := st.FindKey(ctx, "unknown"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown hash: want ErrNotFound, got %v", err)
	}
	other := core.APIKey{ID: core.NewID(), Project: "nope", Name: "k1", Role: core.RoleRead, Prefix: "p"}
	if _, err := st.CreateKey(ctx, other, "nope-hash", audit); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("key of an unknown project: want ErrNotFound, got %v", err)
	}

	// RevokeKey.
	revoked, ch, err := st.RevokeKey(ctx, "demo", k1.ID, audit)
	if err != nil || revoked.RevokedAt == nil || revoked.Name != "k1" {
		t.Fatalf("revoke: %+v %v", revoked, err)
	}
	if ch == nil || ch.Kind != core.KindKey || ch.Name != "k1" || ch.Version != 2 || ch.After != nil {
		t.Fatalf("revoke change: %+v", ch)
	}
	if !sameJSON(t, ch.Before, `{"name":"k1","role":"read"}`) {
		t.Fatalf("revoke before: %s", ch.Before)
	}
	last, _ = st.LastChangeID(ctx, "demo")
	again, ch, err := st.RevokeKey(ctx, "demo", k1.ID, audit)
	if err != nil || ch != nil || again.RevokedAt == nil || !again.RevokedAt.Equal(*revoked.RevokedAt) {
		t.Fatalf("second revoke: %+v %+v %v", again, ch, err)
	}
	if now, _ := st.LastChangeID(ctx, "demo"); now != last {
		t.Fatalf("second revoke wrote a change")
	}
	if _, _, err := st.RevokeKey(ctx, "demo", "no-such-id", audit); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown id: want ErrNotFound, got %v", err)
	}
	if _, _, err := st.RevokeKey(ctx, "other", k1.ID, audit); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("key of another project: want ErrNotFound, got %v", err)
	}
	if _, _, err := st.RevokeKey(ctx, "demo", k1.ID, core.Audit{Actor: "admin", ActorKind: "key"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("revoke with no reason: want ErrInvalid, got %v", err)
	}
	if found, _ := st.FindKey(ctx, k1Hash); found == nil || found.RevokedAt == nil {
		t.Fatalf("FindKey of a revoked key: %+v", found)
	}
	keys, err := st.ListKeys(ctx, "demo")
	if err != nil || len(keys) != 2 || keys[0].Name != "admin" || keys[1].Name != "k1" || keys[1].RevokedAt == nil {
		t.Fatalf("list keys: %+v %v", keys, err)
	}

	// PutSecret and GetSecret.
	c1, c2 := []byte("sealed-one"), []byte("sealed-two")
	ch, err = st.PutSecret(ctx, "demo", "fake-a", c1, audit)
	if err != nil || ch.Kind != core.KindSecret || ch.Name != "fake-a" || ch.Version != 1 || ch.Before != nil ||
		ch.OnBehalfOf != "OPS-1" {
		t.Fatalf("first secret: %+v %v", ch, err)
	}
	if !sameJSON(t, ch.After, `{"name":"fake-a"}`) {
		t.Fatalf("first secret after: %s", ch.After)
	}
	ch, err = st.PutSecret(ctx, "demo", "fake-a", c2, audit)
	if err != nil || ch.Version != 2 || !sameJSON(t, ch.Before, `{"name":"fake-a"}`) || !sameJSON(t, ch.After, `{"name":"fake-a"}`) {
		t.Fatalf("second secret: %+v %v", ch, err)
	}
	stored, err := st.GetSecret(ctx, "demo", "fake-a")
	if err != nil || !bytes.Equal(stored, c2) {
		t.Fatalf("get secret: %q %v", stored, err)
	}
	if _, err := st.GetSecret(ctx, "demo", "fake-b"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown secret: want ErrNotFound, got %v", err)
	}
	if _, err := st.PutSecret(ctx, "demo", "Bad Name", c1, audit); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("bad secret name: want ErrInvalid, got %v", err)
	}
	if _, err := st.PutSecret(ctx, "demo", "fake-b", c1, core.Audit{Actor: "admin", ActorKind: "key"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("secret with no reason: want ErrInvalid, got %v", err)
	}
	if _, err := st.PutSecret(ctx, "nope", "fake-a", c1, audit); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("secret of an unknown project: want ErrNotFound, got %v", err)
	}

	// No change row holds a key, its hash, its prefix or a ciphertext.
	changes, err := st.ListChanges(ctx, "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		for _, field := range [][]byte{c.Before, c.After} {
			for _, secret := range [][]byte{[]byte(k1Hash), []byte(k1.Prefix), c1, c2, []byte("hash-demo"), []byte("bobr_demo")} {
				if bytes.Contains(field, secret) {
					t.Errorf("change %d (%s %s) holds %q: %s", c.ID, c.Kind, c.Name, secret, field)
				}
			}
		}
	}
	secrets, err := st.ListChanges(ctx, "demo", core.KindSecret, "fake-a", 0, 0)
	if err != nil || len(secrets) != 2 {
		t.Fatalf("secret changes: %+v %v", secrets, err)
	}

	if _, err := st.LoadSnapshot(ctx, "nope"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("snapshot of an unknown project: want ErrNotFound, got %v", err)
	}
}

// The project's last live admin key is never revoked, so a project cannot lock its admins out. The check
// runs under the project's write lock: two admins revoked at once leave one.
func TestLastAdminKeyIsNotRevoked(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "solo")
	keys, err := st.ListKeys(ctx, "solo")
	if err != nil || len(keys) != 1 || keys[0].Role != core.RoleAdmin {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	first := keys[0]
	last, _ := st.LastChangeID(ctx, "solo")
	if _, _, err := st.RevokeKey(ctx, "solo", first.ID, audit); !errors.Is(err, core.ErrConflict) || err.Error() != "this is the project's last admin key" {
		t.Fatalf("the only admin key: %v", err)
	}
	if found, _ := st.FindKey(ctx, "hash-solo"); found == nil || found.RevokedAt != nil {
		t.Fatalf("the refused revoke revoked the key: %+v", found)
	}
	if now, _ := st.LastChangeID(ctx, "solo"); now != last {
		t.Fatal("the refused revoke wrote a change")
	}

	// A second admin key lets the first go, and is then the last.
	second := core.APIKey{ID: core.NewID(), Project: "solo", Name: "admin-2", Role: core.RoleAdmin, Prefix: "bobr_admin2p"}
	if _, err := st.CreateKey(ctx, second, "solo-admin-2", audit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RevokeKey(ctx, "solo", first.ID, audit); err != nil {
		t.Fatalf("one of two admin keys: %v", err)
	}
	if _, _, err := st.RevokeKey(ctx, "solo", second.ID, audit); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("the remaining admin key: %v", err)
	}

	// Two admin keys revoked at once: exactly one revoke passes.
	third := core.APIKey{ID: core.NewID(), Project: "solo", Name: "admin-3", Role: core.RoleAdmin, Prefix: "bobr_admin3p"}
	if _, err := st.CreateKey(ctx, third, "solo-admin-3", audit); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for _, id := range []string{second.ID, third.ID} {
		go func() {
			_, _, err := st.RevokeKey(ctx, "solo", id, audit)
			errs <- err
		}()
	}
	e1, e2 := <-errs, <-errs
	if (e1 == nil) == (e2 == nil) || !errors.Is(errors.Join(e1, e2), core.ErrConflict) {
		t.Fatalf("two revokes at once: %v, %v", e1, e2)
	}
}

// FindKeys answers many keys in one query, by hash and revoked or not, and leaves out a hash no key has. It reads
// on the key check's own connections: with every connection of the pool taken, as slow queries or ledger writes can
// take a small pool's, it still answers, so a request's key check does not time out and fall back to the keys in
// memory.
func TestFindKeys(t *testing.T) {
	ctx := context.Background()
	u, err := url.Parse(testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", "1")
	u.RawQuery = q.Encode()
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	newProject(t, st, "demo")
	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "agent", Role: core.RoleCall, Prefix: "bobr_agentpf",
		Tenant: "acme", Grants: []string{"tenant_keys"}}
	if _, err := st.CreateKey(ctx, k, "agent-hash", audit); err != nil {
		t.Fatal(err)
	}
	gone := core.APIKey{ID: core.NewID(), Project: "demo", Name: "gone", Role: core.RoleRead, Prefix: "bobr_gonepfx"}
	if _, err := st.CreateKey(ctx, gone, "gone-hash", audit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RevokeKey(ctx, "demo", gone.ID, audit); err != nil {
		t.Fatal(err)
	}
	if found, err := st.FindKeys(ctx, nil); err != nil || len(found) != 0 {
		t.Fatalf("no hashes: %+v %v", found, err)
	}

	conn, err := st.Pool().Acquire(ctx) // the pool's only connection
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	fctx, cancel := context.WithTimeout(ctx, 5*time.Second) // only a bound: the read does not wait for the pool
	defer cancel()
	found, err := st.FindKeys(fctx, []string{"agent-hash", "gone-hash", "unknown-hash"})
	if err != nil || len(found) != 2 {
		t.Fatalf("find keys with the pool taken: %+v %v", found, err)
	}
	if got := found["agent-hash"]; got.ID != k.ID || got.Name != "agent" || got.Role != core.RoleCall || got.Prefix != k.Prefix ||
		got.Tenant != "acme" || !slices.Equal(got.Grants, k.Grants) || got.CreatedAt.IsZero() || got.RevokedAt != nil {
		t.Fatalf("the live key: %+v", got)
	}
	if got := found["gone-hash"]; got.ID != gone.ID || got.RevokedAt == nil {
		t.Fatalf("the revoked key: %+v", got)
	}
}

// TestSecretUseRules: a rule appended to secretUseRules is asked with the project's live objects, and the delete of a
// secret it names is refused with its user, after the users of the foundation's rules. Not parallel: it changes a
// package list.
func TestSecretUseRules(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	store.AddSecretUseRule(t, func(objs map[store.ObjKey]json.RawMessage, secret string) []string {
		if _, ok := objs[store.ObjKey{Kind: core.KindGroup, Name: "support"}]; ok && secret == "fake-a" {
			return []string{"group support (test_ref)"}
		}
		return nil
	})
	for _, name := range []string{"fake-a", "unused-1"} {
		if _, err := st.PutSecret(ctx, "demo", name, []byte("sealed"), audit); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-a", Reason: "test", Actor: "admin", ActorKind: "key",
		Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","key_ref":"fake-a"}`)}); err != nil {
		t.Fatal(err)
	}

	const want = "secret fake-a is still used by vendor fake-a (key_ref), group support (test_ref)"
	if _, err := st.DeleteSecret(ctx, "demo", "fake-a", audit); !errors.Is(err, core.ErrConflict) || err.Error() != want {
		t.Fatalf("delete fake-a: got %v, want conflict %q", err, want)
	}
	if users, err := st.SecretUsers(ctx, "demo", "fake-a"); err != nil || !slices.Equal(users, []string{"vendor fake-a (key_ref)", "group support (test_ref)"}) {
		t.Fatalf("SecretUsers(fake-a): %q %v", users, err)
	}
	if _, err := st.GetSecret(ctx, "demo", "fake-a"); err != nil {
		t.Fatalf("fake-a after the refused delete: %v", err)
	}
	if _, err := st.DeleteSecret(ctx, "demo", "unused-1", audit); err != nil {
		t.Fatalf("delete unused-1, which no rule names: %v", err)
	}
}
