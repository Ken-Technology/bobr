// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestTenancyMigration(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	rows, _ := st.Pool().Query(ctx, `SELECT table_name::text FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name IN ('tenant_keys', 'picks') ORDER BY 1`)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.Equal(tables, []string{"picks", "tenant_keys"}) {
		t.Fatalf("tables %v (%v), want picks and tenant_keys", tables, err)
	}
	rows, _ = st.Pool().Query(ctx, `SELECT column_name::text || ' ' || data_type || ' ' || is_nullable || ' ' || column_default
		FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'api_keys' AND column_name IN ('tenant', 'grants')
		ORDER BY ordinal_position`)
	columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.Equal(columns, []string{"tenant text NO ''::text", "grants text NO ''::text"}) {
		t.Fatalf("api_keys columns %q (%v)", columns, err)
	}
	var def string
	if err := st.Pool().QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND indexname = 'tenant_keys_live'`).Scan(&def); err != nil {
		t.Fatalf("index tenant_keys_live: %v", err)
	}
	if want := "CREATE UNIQUE INDEX tenant_keys_live ON public.tenant_keys USING btree (project, tenant, vendor) WHERE (revoked_at IS NULL)"; def != want {
		t.Errorf("index tenant_keys_live:\n got  %s\n want %s", def, want)
	}
}

func TestLoadTenancy(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, privacy, verified, mode, created_by)
		VALUES ('tk_a', 'demo', 'acme', 'fake-a', '\x0102'::bytea, 'wxyz', '{"zdr":"account","evidence":"the tenant contract"}', 'ok', 'exclusive', 'ci')`)
	exec(`INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		VALUES ('tk_b', 'demo', 'beta', 'fake-b', '\x03'::bytea, 'abcd', 'unverified', 'ci')`)
	exec(`INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by, revoked_at, revoked_by)
		VALUES ('tk_c', 'demo', 'acme', 'fake-b', NULL, 'gone', 'ok', 'ci', now(), 'ci')`)
	exec(`INSERT INTO tenant_keys (id, project, tenant, vendor, sealed, hint, verified, created_by)
		VALUES ('tk_d', 'other', 'acme', 'fake-a', '\x04'::bytea, 'efgh', 'ok', 'ci')`)
	exec(`INSERT INTO picks (project, operation, tenant, model, set_by) VALUES ('demo', 'support.reply', 'acme', 'large-1', 'ci')`)
	exec(`INSERT INTO picks (project, group_name, entity, model, set_by) VALUES ('demo', 'support', 'e1', 'large-2', 'ci')`)

	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.TenantKeys) != 2 {
		t.Fatalf("TenantKeys = %+v, want tk_a and tk_b", snap.TenantKeys)
	}
	a := snap.TenantKeys["tk_a"]
	if a.Project != "demo" || a.Tenant != "acme" || a.Vendor != "fake-a" || string(a.Sealed) != "\x01\x02" || a.Hint != "wxyz" ||
		a.Verified != "ok" || a.Mode != core.KeyModeExclusive || a.CreatedBy != "ci" || a.RevokedAt != nil ||
		a.Privacy == nil || a.Privacy.ZDR != core.PrivacyAccount || a.Privacy.Evidence != "the tenant contract" {
		t.Errorf("tk_a = %+v, privacy %+v", a, a.Privacy)
	}
	if a.CreatedAt.IsZero() || a.CreatedAt.Location() != time.UTC {
		t.Errorf("tk_a created_at = %v, want a UTC time", a.CreatedAt)
	}
	b := snap.TenantKeys["tk_b"]
	if b.Mode != core.KeyModeFallback || b.Privacy != nil || string(b.Sealed) != "\x03" || b.Verified != "unverified" {
		t.Errorf("tk_b = %+v", b)
	}
	if _, ok := snap.TenantKeys["tk_c"]; ok {
		t.Error("the revoked key tk_c is in the snapshot")
	}
	if got := snap.TenantKeyIDs["acme\x00fake-a"]; got != "tk_a" {
		t.Errorf(`TenantKeyIDs["acme\x00fake-a"] = %q, want tk_a`, got)
	}
	if got := snap.TenantKeyIDs["beta\x00fake-b"]; got != "tk_b" {
		t.Errorf(`TenantKeyIDs["beta\x00fake-b"] = %q, want tk_b`, got)
	}
	if _, ok := snap.TenantKeyIDs["acme\x00fake-b"]; ok || len(snap.TenantKeyIDs) != 2 {
		t.Errorf("TenantKeyIDs = %q, want only the two live keys", snap.TenantKeyIDs)
	}

	if len(snap.Picks) != 2 {
		t.Fatalf("Picks = %+v", snap.Picks)
	}
	op := snap.Picks[core.PickKey("support.reply", "", "acme", "")]
	if op.Project != "demo" || op.Operation != "support.reply" || op.Group != "" || op.Tenant != "acme" || op.Model != "large-1" ||
		op.SetBy != "ci" || op.SetAt.IsZero() || op.SetAt.Location() != time.UTC {
		t.Errorf("operation pick = %+v", op)
	}
	grp := snap.Picks[core.PickKey("", "support", "", "e1")]
	if grp.Group != "support" || grp.Operation != "" || grp.Entity != "e1" || grp.Model != "large-2" {
		t.Errorf("group pick = %+v", grp)
	}

	none, err := st.LoadSnapshot(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	if len(none.TenantKeys) != 1 || none.Picks == nil || len(none.Picks) != 0 {
		t.Errorf("project other: keys %+v, picks %+v", none.TenantKeys, none.Picks)
	}
	newProject(t, st, "empty")
	empty, err := st.LoadSnapshot(ctx, "empty")
	if err != nil {
		t.Fatal(err)
	}
	if empty.TenantKeys == nil || empty.TenantKeyIDs == nil || empty.Picks == nil ||
		len(empty.TenantKeys)+len(empty.TenantKeyIDs)+len(empty.Picks) != 0 {
		t.Errorf("a project with none: %+v %+v %+v, want three empty maps", empty.TenantKeys, empty.TenantKeyIDs, empty.Picks)
	}
}

// TestTenancyStubs: every tenancy store method answers ErrNotBuilt, a not-found error, until its task merges. The
// PG has no pool: no stub touches the database.
func TestTenancyStubs(t *testing.T) {
	ctx := context.Background()
	st := &store.PG{}
	a := core.Audit{Reason: "r", Actor: "ci", ActorKind: "key"}
	errs := map[string]error{}
	_, _, errs["PutTenantKey"] = st.PutTenantKey(ctx, core.TenantKey{Project: "demo", Tenant: "acme", Vendor: "fake-a"}, a)
	_, _, errs["SetTenantKeyMode"] = st.SetTenantKeyMode(ctx, "demo", "acme", "fake-a", core.KeyModeExclusive, a)
	_, _, errs["RevokeTenantKey"] = st.RevokeTenantKey(ctx, "demo", "acme", "fake-a", a)
	_, _, errs["ListTenantKeys"] = st.ListTenantKeys(ctx, "demo", "", "", 0, "")
	_, errs["TenantKeyHealth"] = st.TenantKeyHealth(ctx, "demo", []string{"tk_a"}, time.Now())
	_, _, errs["PutPick"] = st.PutPick(ctx, core.Pick{Project: "demo", Operation: "support.reply", Tenant: "acme", Model: "large-1"}, a)
	_, _, errs["DeletePick"] = st.DeletePick(ctx, core.Pick{Project: "demo", Operation: "support.reply", Tenant: "acme"}, a)
	_, _, errs["ListPicks"] = st.ListPicks(ctx, "demo", core.PickFilter{})
	if len(errs) != 8 {
		t.Fatalf("checked %d methods, want 8", len(errs))
	}
	for name, err := range errs {
		if !errors.Is(err, core.ErrNotFound) || !errors.Is(err, store.ErrNotBuilt) {
			t.Errorf("%s answered %v, want ErrNotBuilt", name, err)
		}
	}
}

// TestCheckTenancyRunsOnWrites: with the tenancy checks on every write path, writes the stubs pass still succeed,
// privacy fields included, and a write checkRefs refuses is still refused.
func TestCheckTenancyRunsOnWrites(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	put := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	for _, p := range []core.PutObject{
		put(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","privacy":{"zdr":"account","evidence":"contract"}}`),
		put(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1","privacy":{"no_training":"account","evidence":"contract"}}]}]}`),
		put(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","privacy":{"no_training":true},"tenant_keys":"off"}}`),
	} {
		if _, _, err := st.Put(ctx, p); err != nil {
			t.Fatalf("put %s %s: %v", p.Kind, p.Name, err)
		}
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		put(core.KindGroup, "billing", `{"settings":{"picks":{"models":[{"model":"small-1"}]}}}`),
		put(core.KindOperation, "billing.run", `{"group":"billing","type":"chat","settings":{"model":"small-1"}}`),
	}); err != nil {
		t.Fatalf("put many: %v", err)
	}

	_, _, err := st.Put(ctx, put(core.KindOperation, "support.other", `{"group":"nope","type":"chat"}`))
	if !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an operation in a group that does not exist: %v, want ErrInvalid", err)
	}
	_, _, err = st.PutMany(ctx, []core.PutObject{put(core.KindOperation, "billing.other", `{"group":"nope","type":"chat"}`)})
	if !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a batch with an operation in a group that does not exist: %v, want ErrInvalid", err)
	}
}
