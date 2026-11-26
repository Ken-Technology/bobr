// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// batchTargets is GET /admin/v1/batch/targets: every target of the key's project with its measured numbers or
// its priors, filtered by the optional model and vendor.
func (a *API) batchTargets(w http.ResponseWriter, r *http.Request) {
	targets := a.Parts().Batch.Targets
	if targets == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	if msg := textFilters(q, "model", "vendor"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	list, err := targets.Targets(r.Context(), principal(r).Project, core.TargetFilter{Model: q.Get("model"), Vendor: q.Get("vendor")})
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Targets []core.TargetView `json:"targets"`
	}{list})
}
