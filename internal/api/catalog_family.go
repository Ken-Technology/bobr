// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Family status and moves: where a family stands, and the moves it made. Both only read.

// familyStatus answers GET /admin/v1/families/{name}/status.
func (a *API) familyStatus(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	st, err := cat.FamilyStatus(r.Context(), principal(r).Project, r.PathValue("name"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// familyMoves answers GET /admin/v1/families/{name}/moves: {"moves": [...]}, newest first.
func (a *API) familyMoves(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	moves, err := cat.FamilyMoves(r.Context(), principal(r).Project, r.PathValue("name"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if moves == nil {
		moves = []core.Move{}
	}
	writeJSON(w, http.StatusOK, map[string][]core.Move{"moves": moves})
}
