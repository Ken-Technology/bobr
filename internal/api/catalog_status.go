// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Catalog status: the catalog route task 13 of the catalog workstream builds.

// catalogStatus answers whether the catalog is ready, its size and each source's state:
// GET /admin/v1/catalog/status.
func (a *API) catalogStatus(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	status, err := cat.Status(r.Context(), principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
