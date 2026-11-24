// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Tenant keys: the /admin/v1/tenants/{tenant}/keys routes and GET /admin/v1/tenant-keys. Task 07 of the tenancy
// workstream builds them; until then each answers 404 not built yet.

// putTenantKey serves PUT /admin/v1/tenants/{tenant}/keys/{vendor}: sets the tenant's key for a vendor.
func (a *API) putTenantKey(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}

// patchTenantKey serves PATCH /admin/v1/tenants/{tenant}/keys/{vendor}: changes the live key's mode in place.
func (a *API) patchTenantKey(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}

// deleteTenantKey serves DELETE /admin/v1/tenants/{tenant}/keys/{vendor}: revokes and shreds the live key.
func (a *API) deleteTenantKey(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}

// listTenantKeys serves GET /admin/v1/tenants/{tenant}/keys: one tenant's live keys with their health.
func (a *API) listTenantKeys(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}

// listProjectTenantKeys serves GET /admin/v1/tenant-keys: every live tenant key of the project.
func (a *API) listProjectTenantKeys(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}
