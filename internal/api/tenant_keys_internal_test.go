// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestTenantKeyAccessRules: the grant and the tenant binding, before any key can be minted with them.
func TestTenantKeyAccessRules(t *testing.T) {
	grant := []string{core.GrantTenantKeys}
	for _, c := range []struct {
		name   string
		p      core.Principal
		tenant string
		ok     bool
		msg    string
	}{
		{"admin", core.Principal{Role: core.RoleAdmin}, "acme", true, ""},
		{"call with the grant", core.Principal{Role: core.RoleCall, Grants: grant}, "acme", true, ""},
		{"change", core.Principal{Role: core.RoleChange}, "acme", false, msgTenantKeyWriter},
		{"call", core.Principal{Role: core.RoleCall}, "acme", false, msgTenantKeyWriter},
		{"bound to acme, on acme", core.Principal{Role: core.RoleCall, Tenant: "acme", Grants: grant}, "acme", true, ""},
		{"bound to acme, on beta", core.Principal{Role: core.RoleCall, Tenant: "acme", Grants: grant}, "beta", false, errTenantBound.Error()},
		{"admin bound to acme, on beta", core.Principal{Role: core.RoleAdmin, Tenant: "acme"}, "beta", false, errTenantBound.Error()},
		{"bound to acme without the grant", core.Principal{Role: core.RoleCall, Tenant: "acme"}, "acme", false, msgTenantKeyWriter},
	} {
		if ok, msg := tenantKeyWriter(c.p, c.tenant); ok != c.ok || msg != c.msg {
			t.Errorf("writer, %s: %v %q, want %v %q", c.name, ok, msg, c.ok, c.msg)
		}
	}
	for _, c := range []struct {
		name   string
		p      core.Principal
		tenant string
		ok     bool
		msg    string
	}{
		{"read", core.Principal{Role: core.RoleRead}, "acme", true, ""},
		{"admin", core.Principal{Role: core.RoleAdmin}, "acme", true, ""},
		{"call", core.Principal{Role: core.RoleCall}, "acme", false, msgTenantKeyReader},
		{"call bound to acme, on acme", core.Principal{Role: core.RoleCall, Tenant: "acme"}, "acme", true, ""},
		{"call bound to acme, on beta", core.Principal{Role: core.RoleCall, Tenant: "acme"}, "beta", false, errTenantBound.Error()},
		{"read bound to acme, on beta", core.Principal{Role: core.RoleRead, Tenant: "acme"}, "beta", false, errTenantBound.Error()},
	} {
		if ok, msg := tenantKeyReader(c.p, c.tenant); ok != c.ok || msg != c.msg {
			t.Errorf("reader, %s: %v %q, want %v %q", c.name, ok, msg, c.ok, c.msg)
		}
	}
}

func TestTenantKeyIDAndHint(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id, err := newTenantKeyID()
		if err != nil || !regexp.MustCompile(`^tk_[a-z2-7]{26}$`).MatchString(id) || seen[id] {
			t.Fatalf("newTenantKeyID = %q, %v", id, err)
		}
		seen[id] = true
	}
	for key, want := range map[string]string{"acme-1": "me-1", "abcde": "bcde", "abcd": "", "ab": "", "": ""} {
		if got := keyHint(key); got != want {
			t.Errorf("keyHint(%q) = %q, want %q", key, got, want)
		}
	}
}

// TestCheckTenantKeyPrivacy: a key's claims describe the tenant's own account, with evidence; nothing is inferred.
func TestCheckTenantKeyPrivacy(t *testing.T) {
	ok := []*core.VendorPrivacy{
		{ZDR: core.PrivacyAccount, Evidence: "a DPA"},
		{NoTraining: core.PrivacyAccount, Evidence: "the settings page", Regions: []string{"eu-west-1", "eu"}},
		{Regions: []string{"us-east-1"}},
		{Regions: []string{"us-east-1"}, Evidence: "the console"},
	}
	for _, v := range ok {
		if got, err := checkTenantKeyPrivacy(v); err != nil || got != v {
			t.Errorf("%+v: %+v, %v", v, got, err)
		}
	}
	for _, v := range []*core.VendorPrivacy{nil, {}} {
		if got, err := checkTenantKeyPrivacy(v); err != nil || got != nil {
			t.Errorf("%+v: %+v, %v; want nil", v, got, err)
		}
	}
	many := make([]string, 17)
	for i := range many {
		many[i] = "r" + strings.Repeat("x", i)
	}
	for _, c := range []struct {
		v    core.VendorPrivacy
		want string
	}{
		{core.VendorPrivacy{Request: &core.SendExtra{Body: nil}}, "a tenant key's claims describe the tenant's own account: request fields come from the vendor object"},
		{core.VendorPrivacy{ZDR: core.PrivacyRequest}, `zdr must be account or empty on a tenant key, not "request"`},
		{core.VendorPrivacy{NoTraining: "always", Evidence: "x"}, `no_training must be account or empty on a tenant key, not "always"`},
		{core.VendorPrivacy{Regions: many}, "a tenant key declares at most 16 regions"},
		{core.VendorPrivacy{Regions: []string{"EU"}}, `region "EU" must be lowercase letters, digits and dashes`},
		{core.VendorPrivacy{Regions: []string{"-eu"}}, `region "-eu" must be lowercase letters, digits and dashes`},
		{core.VendorPrivacy{Regions: []string{"eu--1"}}, `region "eu--1" must be lowercase letters, digits and dashes`},
		{core.VendorPrivacy{Regions: []string{strings.Repeat("a", 65)}}, `region "` + strings.Repeat("a", 64) + `" must be lowercase letters, digits and dashes`},
		{core.VendorPrivacy{Regions: []string{"none"}}, `region "none" is reserved: none is what two requirements with no region in common narrow to`},
		{core.VendorPrivacy{Regions: []string{"none-1"}}, `region "none-1" is reserved: none is what two requirements with no region in common narrow to`},
		{core.VendorPrivacy{ZDR: core.PrivacyAccount}, "an account claim needs evidence: say why the tenant's account has it"},
		{core.VendorPrivacy{NoTraining: core.PrivacyAccount, Evidence: "  "}, "an account claim needs evidence: say why the tenant's account has it"},
		{core.VendorPrivacy{Evidence: "a DPA"}, "evidence needs a claim: zdr, no_training or regions"},
		{core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: strings.Repeat("e", 1025)}, "evidence is at most 1024 bytes of plain text"},
		{core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "a\nDPA"}, "evidence is at most 1024 bytes of plain text"},
	} {
		if _, err := checkTenantKeyPrivacy(&c.v); err == nil || err.Error() != c.want {
			t.Errorf("%+v: %v, want %q", c.v, err, c.want)
		}
	}
}

// TestTenantKeyChangeJSON: the dry run's change holds what the store's does, never the sealed bytes.
func TestTenantKeyChangeJSON(t *testing.T) {
	k := core.TenantKey{ID: "tk_a", Project: "demo", Tenant: "acme", Vendor: "fake-a", Hint: "me-1", Verified: "ok",
		Mode: core.KeyModeExclusive, CreatedBy: "admin", Sealed: []byte("sealed-bytes")}
	if got := string(tenantKeyChangeJSON(k)); got != `{"id":"tk_a","tenant":"acme","vendor":"fake-a","hint":"me-1","verified":"ok","mode":"exclusive"}` {
		t.Errorf("tenantKeyChangeJSON = %s", got)
	}
	k.Privacy = &core.VendorPrivacy{Regions: []string{"eu"}}
	if got := string(tenantKeyChangeJSON(k)); !strings.HasSuffix(got, `"mode":"exclusive","privacy":{"regions":["eu"]}}`) {
		t.Errorf("tenantKeyChangeJSON with privacy = %s", got)
	}
}
