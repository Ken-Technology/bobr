// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// A key's tenant and grants reach FindKey, ListKeys, the snapshot and its change row; a plain key's change row is
// what it always was.
func TestCreateKeyWithTenantAndGrants(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")

	bound := core.APIKey{ID: core.NewID(), Project: "demo", Name: "acme-app", Role: core.RoleCall, Prefix: "bobr_acmeapp",
		Tenant: "acme", Grants: []string{core.GrantTenantKeys}}
	const boundHash = "1111111111111111111111111111111111111111111111111111111111111111"
	ch, err := st.CreateKey(ctx, bound, boundHash, audit)
	if err != nil {
		t.Fatal(err)
	}
	if string(ch.After) != `{"name":"acme-app","role":"call","tenant":"acme","grants":["tenant_keys"]}` {
		t.Fatalf("bound key after: %s", ch.After)
	}
	same := func(where string, k core.APIKey) {
		t.Helper()
		if k.ID != bound.ID || k.Tenant != "acme" || !slices.Equal(k.Grants, []string{core.GrantTenantKeys}) {
			t.Errorf("%s: %+v", where, k)
		}
	}
	found, err := st.FindKey(ctx, boundHash)
	if err != nil {
		t.Fatal(err)
	}
	same("FindKey", *found)
	keys, err := st.ListKeys(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(keys, func(k core.APIKey) bool { return k.Name == "acme-app" })
	if i < 0 {
		t.Fatalf("ListKeys has no acme-app: %+v", keys)
	}
	same("ListKeys", keys[i])
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	same("LoadSnapshot", snap.Keys[boundHash])
	stored, err := st.ListChanges(ctx, "demo", core.KindKey, "acme-app", 0, 1)
	if err != nil || len(stored) != 1 || !sameJSON(t, stored[0].After, `{"name":"acme-app","role":"call","tenant":"acme","grants":["tenant_keys"]}`) {
		t.Fatalf("stored change: %+v %v", stored, err)
	}

	plain := core.APIKey{ID: core.NewID(), Project: "demo", Name: "ci", Role: core.RoleCall, Prefix: "bobr_ciprefx"}
	const plainHash = "2222222222222222222222222222222222222222222222222222222222222222"
	ch, err = st.CreateKey(ctx, plain, plainHash, audit)
	if err != nil {
		t.Fatal(err)
	}
	if string(ch.After) != `{"name":"ci","role":"call"}` {
		t.Fatalf("plain key after: %s", ch.After)
	}
	found, err = st.FindKey(ctx, plainHash)
	if err != nil || found.Tenant != "" || found.Grants != nil {
		t.Fatalf("plain key: %+v %v", found, err)
	}
	if snap, err = st.LoadSnapshot(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if k := snap.Keys[plainHash]; k.ID != plain.ID || k.Tenant != "" || k.Grants != nil {
		t.Fatalf("plain key in the snapshot: %+v", k)
	}
}

// A tenant or grant the rules refuse is ErrInvalid and stores nothing; a change key may carry both.
func TestCreateKeyBindingRules(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")

	for name, k := range map[string]core.APIKey{
		"read with a tenant":  {Role: core.RoleRead, Tenant: "acme"},
		"admin with a grant":  {Role: core.RoleAdmin, Grants: []string{core.GrantTenantKeys}},
		"grant bogus":         {Role: core.RoleCall, Grants: []string{"bogus"}},
		"grant given twice":   {Role: core.RoleCall, Grants: []string{core.GrantTenantKeys, core.GrantTenantKeys}},
		"tenant line break":   {Role: core.RoleCall, Tenant: "ac\nme"},
		"tenant of 257 bytes": {Role: core.RoleCall, Tenant: strings.Repeat("t", 257)},
		"tenant with a space": {Role: core.RoleCall, Tenant: " acme"},
		"tenant with a tab":   {Role: core.RoleCall, Tenant: "acme\t"},
		"read budget-limits":  {Role: core.RoleRead, Grants: []string{core.BudgetLimitsGrant("ai-allowance")}},
		"bound tenant_data":   {Role: core.RoleCall, Tenant: "acme", Grants: []string{core.GrantTenantData}},
		"admin tenant_data":   {Role: core.RoleAdmin, Grants: []string{core.GrantTenantData}},
	} {
		k.ID, k.Project, k.Name, k.Prefix = core.NewID(), "demo", "refused", "bobr_refused"
		if _, err := st.CreateKey(ctx, k, "hash-"+k.ID, audit); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	keys, err := st.ListKeys(ctx, "demo")
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys after the refusals: %+v %v", keys, err)
	}

	msgs := map[string]core.APIKey{
		"tenant must be at most 256 bytes of plain text": {Role: core.RoleCall, Tenant: "a\x7f"},
		`grant must be tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> or prompts:<prompt or prefix/>, not "bogus"`: {Role: core.RoleCall, Grants: []string{"bogus"}},
		"grant tenant_keys is given twice":                           {Role: core.RoleChange, Grants: []string{core.GrantTenantKeys, core.GrantTenantKeys}},
		"tenant and grants are allowed only on call and change keys": {Role: core.RoleRead, Grants: []string{core.GrantTenantKeys}},
		"a key bound to a tenant cannot carry tenant_data":           {Role: core.RoleChange, Tenant: "acme", Grants: []string{core.GrantTenantKeys, core.GrantTenantData}},
	}
	for want, k := range msgs {
		k.ID, k.Project, k.Name, k.Prefix = core.NewID(), "demo", "refused", "bobr_refused"
		if _, err := st.CreateKey(ctx, k, "hash-"+k.ID, audit); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	spaced := core.APIKey{ID: core.NewID(), Project: "demo", Name: "refused", Role: core.RoleCall, Prefix: "bobr_refused", Tenant: "acme "}
	if _, err := st.CreateKey(ctx, spaced, "hash-spaced", audit); err == nil ||
		err.Error() != "tenant must be at most 256 bytes of plain text, with no space at either end" {
		t.Errorf("a tenant ending in a space: %v", err)
	}

	change := core.APIKey{ID: core.NewID(), Project: "demo", Name: "acme-agent", Role: core.RoleChange, Prefix: "bobr_acmeagt",
		Tenant: "acme", Grants: []string{core.GrantTenantKeys}}
	if _, err := st.CreateKey(ctx, change, "hash-acme-agent", audit); err != nil {
		t.Fatal(err)
	}
	found, err := st.FindKey(ctx, "hash-acme-agent")
	if err != nil || found.Role != core.RoleChange || found.Tenant != "acme" || !slices.Equal(found.Grants, []string{core.GrantTenantKeys}) {
		t.Fatalf("change key: %+v %v", found, err)
	}

	limits := core.APIKey{ID: core.NewID(), Project: "demo", Name: "acme-limits", Role: core.RoleCall, Prefix: "bobr_acmelim",
		Grants: []string{core.BudgetLimitsGrant("ai-allowance")}}
	if _, err := st.CreateKey(ctx, limits, "hash-acme-limits", audit); err != nil {
		t.Fatal(err)
	}
	found, err = st.FindKey(ctx, "hash-acme-limits")
	if err != nil || found.Role != core.RoleCall || !slices.Equal(found.Grants, []string{"budget-limits:ai-allowance"}) {
		t.Fatalf("budget-limits key: %+v %v", found, err)
	}

	// tenant_data is for an unbound call or change key: the backend that deletes a tenant's data acts for every tenant.
	for role, prefix := range map[core.Role4Key]string{core.RoleCall: "bobr_erasecl", core.RoleChange: "bobr_erasech"} {
		k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "erase-" + string(role), Role: role, Prefix: prefix,
			Grants: []string{core.GrantTenantData}}
		if _, err := st.CreateKey(ctx, k, "hash-erase-"+string(role), audit); err != nil {
			t.Fatalf("%s key with tenant_data: %v", role, err)
		}
		found, err = st.FindKey(ctx, "hash-erase-"+string(role))
		if err != nil || found.Role != role || found.Tenant != "" || !slices.Equal(found.Grants, []string{"tenant_data"}) {
			t.Fatalf("%s key with tenant_data: %+v %v", role, found, err)
		}
	}
}

// Revoking a bound key writes a change whose before holds its tenant and grants.
func TestRevokeKeyChangeKeepsBinding(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")

	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "acme-app", Role: core.RoleCall, Prefix: "bobr_acmeapp",
		Tenant: "acme", Grants: []string{core.GrantTenantKeys}}
	if _, err := st.CreateKey(ctx, k, "hash-acme-app", audit); err != nil {
		t.Fatal(err)
	}
	revoked, ch, err := st.RevokeKey(ctx, "demo", k.ID, audit)
	if err != nil {
		t.Fatal(err)
	}
	if revoked.RevokedAt == nil || revoked.Tenant != "acme" || !slices.Equal(revoked.Grants, []string{core.GrantTenantKeys}) {
		t.Fatalf("revoked: %+v", revoked)
	}
	if ch.After != nil || string(ch.Before) != `{"name":"acme-app","role":"call","tenant":"acme","grants":["tenant_keys"]}` {
		t.Fatalf("revoke change: before %s after %s", ch.Before, ch.After)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Keys["hash-acme-app"]; ok {
		t.Fatal("the revoked key is still in the snapshot")
	}
}
