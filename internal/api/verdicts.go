// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// callVerdicts answers GET /admin/v1/calls/{id}/verdicts: the call's verdict rows in the caller's project.
// A call with none (sensitive, failed, not an evaluation, unknown, or another project's) answers an empty list.
func (a *API) callVerdicts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rows, err := a.p.Store.ListVerdicts(r.Context(), principal(r).Project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		CallID   string            `json:"call_id"`
		Verdicts []core.VerdictRow `json:"verdicts"`
	}{id, rows})
}
