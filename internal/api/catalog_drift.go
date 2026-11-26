// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
)

// catalogDrift answers the cost vendors reported for the project's production calls against the cost at bobr's
// price, per vendor, model and model version: GET /admin/v1/catalog/drift?days=. It reads token sums and costs from
// the ledger, never call text, and makes no call.
func (a *API) catalogDrift(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	days := 7
	if s := r.URL.Query().Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 90 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "days must be a whole number from 1 to 90")
			return
		}
		days = n
	}
	ans, err := cat.Drift(r.Context(), principal(r).Project, days)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}
