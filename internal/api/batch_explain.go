// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxExplainCustomID is the most bytes of the custom_id an explain takes, a row's own bound.
const maxExplainCustomID = 256

// explainBatchJob answers GET /admin/v1/batch/jobs/{id}/explain: the job, its chunks, its events with the plans
// and the escalations among them, and with ?custom_id= one row's attempts from the ledger. An id that is not a
// UUID is not found, as a job of another project is.
func (a *API) explainBatchJob(w http.ResponseWriter, r *http.Request) {
	ex := a.Parts().Batch.Explainer
	if ex == nil {
		a.notBuilt(w, r)
		return
	}
	id := r.PathValue("id")
	if !core.ValidID(id) {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "batch job "+id+" does not exist")
		return
	}
	customID := r.URL.Query().Get("custom_id")
	if customID != "" && !plainText(customID, maxExplainCustomID) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "custom_id must be at most 256 bytes of plain text")
		return
	}
	out, err := ex.Explain(r.Context(), principal(r), id, customID)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
