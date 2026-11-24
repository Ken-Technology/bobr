// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// errTenantBound refuses a key bound to a tenant acting for another tenant or on a route it may not use.
var errTenantBound = &core.Refusal{Status: http.StatusForbidden, Code: "forbidden", Kind: core.ErrBadRequest,
	Message: "this key may act only for the tenant it is bound to"}

// tenantAllowed reports whether p may act for tenant: true when p is not bound to a tenant or is bound to this one.
func tenantAllowed(p core.Principal, tenant string) bool {
	return p.Tenant == "" || p.Tenant == tenant
}

// checkTenantBound applies the key's tenant to a call. Task 10 fills it; nil until then.
func checkTenantBound(in *CallInput) error {
	return nil
}

// tenantBoundRoute reports whether p may use rt. Task 10 fills it; true until then.
func tenantBoundRoute(rt Route, p core.Principal) bool {
	return true
}
