// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The analytics query, POST /admin/v1/query.

// postQuery answers one query over the ledger of the key's project: the body is a core.QuerySpec, the answer a
// core.QueryResult. With saved, the saved view's query runs, with the fields sent beside it laid over it. An
// until left out is the server clock's now; internal/analytics fills the other defaults and checks the rest: a
// filter, limit, grain or order it refuses is 400 invalid with its message. A project that already runs
// analytics.MaxConcurrent queries is 429 limited, with Retry-After: 1.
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
	now := a.p.Clock.Now().UTC()
	if q.Until.IsZero() {
		q.Until = now
	}
	res, err := a.p.Store.Query(r.Context(), p.Project, q, now)
	if errors.Is(err, analytics.ErrBusy) {
		w.Header().Set("Retry-After", "1")
		writeError(w, FormatAdmin, http.StatusTooManyRequests, "limited", err.Error())
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
