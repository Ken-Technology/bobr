// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The analytics query, POST /admin/v1/query.

// postQuery answers one query over the ledger of the key's project: the body is a core.QuerySpec, the answer a
// core.QueryResult. With saved, the saved view's query runs, with the fields sent beside it laid over it. An
// until left out is the server clock's now; internal/analytics fills the other defaults and checks the rest.
func (a *API) postQuery(w http.ResponseWriter, r *http.Request) {
	var q core.QuerySpec
	if err := readJSON(w, r, 64<<10, &q); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if q.Window != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "window is only for a saved view")
		return
	}
	p := principal(r)
	if q.Saved != "" {
		var err error
		if q, err = a.savedQuery(r.Context(), p, q); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	if q.Until.IsZero() {
		q.Until = a.p.Clock.Now().UTC()
	}
	res, err := a.p.Store.Query(r.Context(), p.Project, q)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
