// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// callCache serves GET /admin/v1/calls/{id}/cache (cache task 19): why one call of the project read what it did
// from the response cache and the vendor's prompt cache, with positions, counts, ids and reasons, never text. A
// call the project does not have is 404 not_found. It answers not built while a.p.CacheExplainer is nil.
func (a *API) callCache(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheExplainer == nil {
		a.notBuilt(w, r)
		return
	}
	exp, err := a.p.CacheExplainer.Explain(r.Context(), principal(r).Project, r.PathValue("id"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, exp)
}
