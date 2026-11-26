// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
)

// catalogRetiring answers the project's retirement map: GET /admin/v1/catalog/retiring?within_days=, default 90.
// Each model whose identity or route offer retires within the window, what names it, its last 30 days of calls
// and spend, and the newest served member of its family to move to.
func (a *API) catalogRetiring(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	n := 90
	if q := r.URL.Query(); q.Has("within_days") {
		v, err := strconv.Atoi(q.Get("within_days"))
		if err != nil || v < 1 || v > 3650 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "within_days must be a whole number from 1 to 3650")
			return
		}
		n = v
	}
	ans, err := cat.Retiring(r.Context(), principal(r).Project, n)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}
