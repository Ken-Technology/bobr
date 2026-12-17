// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestTenantDataDeleterRules: admin or the tenant_data grant, never for another tenant than the key's own; no other
// grant opens it.
func TestTenantDataDeleterRules(t *testing.T) {
	grant := []string{core.GrantTenantData}
	for _, c := range []struct {
		name   string
		p      core.Principal
		tenant string
		ok     bool
		msg    string
	}{
		{"admin", core.Principal{Role: core.RoleAdmin}, "acme", true, ""},
		{"call with the grant", core.Principal{Role: core.RoleCall, Grants: grant}, "acme", true, ""},
		{"change with the grant", core.Principal{Role: core.RoleChange, Grants: grant}, "beta", true, ""},
		{"call", core.Principal{Role: core.RoleCall}, "acme", false, msgTenantDataDeleter},
		{"read", core.Principal{Role: core.RoleRead}, "acme", false, msgTenantDataDeleter},
		{"change", core.Principal{Role: core.RoleChange}, "acme", false, msgTenantDataDeleter},
		{"call with tenant_keys", core.Principal{Role: core.RoleCall, Grants: []string{core.GrantTenantKeys}}, "acme", false, msgTenantDataDeleter},
		{"bound to acme with the grant, on beta", core.Principal{Role: core.RoleCall, Tenant: "acme", Grants: grant}, "beta", false, errTenantBound.Error()},
		{"admin bound to acme, on beta", core.Principal{Role: core.RoleAdmin, Tenant: "acme"}, "beta", false, errTenantBound.Error()},
		{"bound to acme with tenant_keys, on acme", core.Principal{Role: core.RoleCall, Tenant: "acme", Grants: []string{core.GrantTenantKeys}}, "acme", false, msgTenantDataDeleter},
	} {
		if ok, msg := tenantDataDeleter(c.p, c.tenant); ok != c.ok || msg != c.msg {
			t.Errorf("%s: %v %q, want %v %q", c.name, ok, msg, c.ok, c.msg)
		}
	}
	if msgTenantDataDeleter != "deleting a tenant's data needs the admin role or the tenant_data grant" {
		t.Errorf("message %q", msgTenantDataDeleter)
	}
}

// keyBindingProblem refuses tenant_data on a key bound to a tenant, with the store's message, and takes it on an
// unbound call or change key.
func TestKeyBindingTenantData(t *testing.T) {
	const bound = "a key bound to a tenant cannot carry tenant_data"
	for _, c := range []struct {
		role   core.Role4Key
		tenant string
		grants []string
		want   string
	}{
		{core.RoleCall, "", []string{core.GrantTenantData}, ""},
		{core.RoleChange, "", []string{core.GrantTenantKeys, core.GrantTenantData}, ""},
		{core.RoleCall, "acme", []string{core.GrantTenantData}, bound},
		{core.RoleChange, "acme", []string{core.GrantTenantKeys, core.GrantTenantData}, bound},
		{core.RoleCall, "acme", []string{core.GrantTenantKeys}, ""},
		{core.RoleAdmin, "", []string{core.GrantTenantData}, "tenant and grants are allowed only on call and change keys"},
		{core.RoleCall, "", []string{"tenant-data"}, `grant must be tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> or prompts:<prompt or prefix/>, not "tenant-data"`},
	} {
		if got := keyBindingProblem(c.role, c.tenant, c.grants); got != c.want {
			t.Errorf("%s %q %v: %q, want %q", c.role, c.tenant, c.grants, got, c.want)
		}
	}
}
