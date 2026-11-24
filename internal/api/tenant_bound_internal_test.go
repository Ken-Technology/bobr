// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestTenantAllowed(t *testing.T) {
	unbound := core.Principal{Project: "demo", Name: "app", Kind: "key", Role: core.RoleCall}
	for _, tenant := range []string{"", "acme", "beta"} {
		if !tenantAllowed(unbound, tenant) {
			t.Errorf("an unbound key may not act for tenant %q", tenant)
		}
	}
	bound := unbound
	bound.Tenant = "acme"
	for tenant, want := range map[string]bool{"acme": true, "beta": false, "": false} {
		if got := tenantAllowed(bound, tenant); got != want {
			t.Errorf("a key bound to acme, tenant %q: %v, want %v", tenant, got, want)
		}
	}

	// The stubs task 10 fills: nothing is refused yet.
	in := CallInput{Principal: bound, Tenant: "beta"}
	if err := checkTenantBound(&in); err != nil || in.Tenant != "beta" {
		t.Errorf("checkTenantBound = %v, tenant %q", err, in.Tenant)
	}
	if !tenantBoundRoute(Route{Pattern: "GET /admin/v1/tenant-keys", Role: core.RoleRead}, bound) {
		t.Error("tenantBoundRoute refuses a route")
	}

	var rf *core.Refusal
	if !errors.As(error(errTenantBound), &rf) || rf.Status != http.StatusForbidden || rf.Code != "forbidden" || rf.Kind != core.ErrBadRequest {
		t.Errorf("errTenantBound = %+v", errTenantBound)
	}
	if status, code := callErrorStatus(errTenantBound); status != http.StatusForbidden || code != "forbidden" {
		t.Errorf("callErrorStatus(errTenantBound) = %d %s", status, code)
	}
}
