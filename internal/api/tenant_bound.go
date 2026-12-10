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

// tenantBoundPatterns are the routes a key bound to a tenant may use. Every other route is 403 for it,
// /mcp and POST /v1/ledger/calls included (a posted row could name any tenant). A workstream that adds a call
// route adds its pattern here.
var tenantBoundPatterns = map[string]bool{
	"POST /v1/chat/completions": true,
	"POST /v1/messages":         true,
	"POST /v1/embeddings":       true,
	"POST /v1/rerank":           true,
	"POST /v2/rerank":           true,
	"POST /v1/calls":            true,
	"GET /v1/models":            true,
	"GET /admin/v1/resolve":     true,
	"PUT /admin/v1/picks":       true,
	"DELETE /admin/v1/picks":    true,
	"GET /admin/v1/picks":       true,

	// budgets: the check, for the key's own tenant only (tenantQueryPatterns).
	"GET /admin/v1/budget-check": true,

	// adapters: the OCR and image routes.
	"POST /v1/ocr":                true,
	"POST /v1/images/generations": true,
	"POST /v1/images/edits":       true,

	"PUT /admin/v1/tenants/{tenant}/keys/{vendor}":    true,
	"PATCH /admin/v1/tenants/{tenant}/keys/{vendor}":  true,
	"DELETE /admin/v1/tenants/{tenant}/keys/{vendor}": true,
	"GET /admin/v1/tenants/{tenant}/keys":             true,
}

// tenantQueryPatterns take the tenant in the query: boundQuery checks it for a bound key.
var tenantQueryPatterns = map[string]bool{"GET /admin/v1/resolve": true, "GET /admin/v1/picks": true, "DELETE /admin/v1/picks": true,
	"GET /admin/v1/budget-check": true}

// tenantAllowed reports whether p may act for tenant: true when p is not bound to a tenant or is bound to this one.
func tenantAllowed(p core.Principal, tenant string) bool {
	return p.Tenant == "" || p.Tenant == tenant
}

// checkTenantBound applies the key's tenant to a call. A call of a bound key that names no tenant gets the key's;
// one that names another is errTenantBound, and its tenant is set to the key's first, so the refused row names
// the key's tenant and no other tenant's traffic. An unbound key's call keeps its tenant.
func checkTenantBound(in *CallInput) error {
	bound := in.Principal.Tenant
	switch {
	case bound == "" || in.Tenant == bound:
		return nil
	case in.Tenant == "":
		in.Tenant = bound
		return nil
	}
	in.Tenant = bound
	return errTenantBound
}

// tenantBoundRoute reports whether p may use rt: any route when p is not bound to a tenant, else only the routes
// of tenantBoundPatterns.
func tenantBoundRoute(rt Route, p core.Principal) bool {
	return p.Tenant == "" || tenantBoundPatterns[rt.Pattern]
}

// boundQuery applies a bound key's tenant to the tenant query of the routes that take one. It writes the
// 403 itself and returns false when the query names another tenant.
func boundQuery(w http.ResponseWriter, r *http.Request, rt Route, p core.Principal) bool {
	if p.Tenant == "" || !tenantQueryPatterns[rt.Pattern] {
		return true
	}
	q := r.URL.Query()
	switch {
	case q.Get("tenant") == "": // none, or empty: the key's
		q.Set("tenant", p.Tenant)
		r.URL.RawQuery = q.Encode()
		return true
	case q.Get("tenant") == p.Tenant && len(q["tenant"]) == 1: // its own, named once
		return true
	}
	writeError(w, rt.Format, http.StatusForbidden, "forbidden", errTenantBound.Error())
	return false
}
