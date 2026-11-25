// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
)

// One run and the catalog diff: what each run changed in the catalog, field by field.

// catalogRun shows one run and its changes: GET /admin/v1/catalog/runs/{id}. A run of another project does not
// exist for the caller.
func (a *API) catalogRun(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	// ParseUint takes no sign: "+3" is not a run id.
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	if err != nil || id < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "catalog run id must be a positive whole number")
		return
	}
	detail, err := cat.GetRunDetail(r.Context(), principal(r).Project, int64(id))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// catalogDiff answers every catalog change since a time or a run, newest first: GET /admin/v1/catalog/diff.
func (a *API) catalogDiff(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 500")
			return
		}
		limit = n
	}
	diff, err := cat.Diff(r.Context(), q.Get("since"), limit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}
