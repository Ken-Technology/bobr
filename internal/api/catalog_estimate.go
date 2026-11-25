// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// catalogEstimate answers the expected monthly change of moving the project's calls from one model to another:
// GET /admin/v1/catalog/estimate?from=&to=&family=. It reads token sums from the ledger, never call text.
func (a *API) catalogEstimate(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if from == "" || to == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "from and to are required")
		return
	}
	est, err := cat.Estimator.Estimate(r.Context(), core.EstimateQuery{Project: principal(r).Project, From: from, To: to,
		Family: q.Get("family")})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, est)
}
