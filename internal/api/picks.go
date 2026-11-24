// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Stored picks: PUT, DELETE and GET /admin/v1/picks. Task 06 of the tenancy workstream builds them; until then
// each answers 404 not built yet.

// putPick serves PUT /admin/v1/picks: stores a model for a tenant, an entity or both, on an operation or a group.
func (a *API) putPick(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}

// deletePick serves DELETE /admin/v1/picks: deletes one stored pick.
func (a *API) deletePick(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}

// listPicks serves GET /admin/v1/picks: the stored picks, a page at a time.
func (a *API) listPicks(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}
