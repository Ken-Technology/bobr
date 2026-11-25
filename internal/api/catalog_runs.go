// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Catalog runs: the catalog routes task 12 of the catalog workstream builds.

// catalogRuns lists the runs of server sources and of the caller's project, newest first:
// GET /admin/v1/catalog/runs. The cursor is a run id: the page holds the runs with a lower id.
func (a *API) catalogRuns(w http.ResponseWriter, r *http.Request) {
	if a.catalogService(w, r) == nil {
		return
	}
	q := r.URL.Query()
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	source := q.Get("source")
	if source != "" && !core.ValidName(source) {
		bad("source is not a source name")
		return
	}
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			bad("limit must be a whole number from 1 to 500")
			return
		}
		limit = n
	}
	var cursor int64
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			bad("cursor must be a run id")
			return
		}
		cursor = n
	}
	runs, err := a.p.Store.ListRuns(r.Context(), source, principal(r).Project, cursor, limit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if runs == nil {
		runs = []core.CatalogRun{}
	}
	next := ""
	if len(runs) == limit {
		next = strconv.FormatInt(runs[len(runs)-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, struct {
		Runs       []core.CatalogRun `json:"runs"`
		NextCursor string            `json:"next_cursor"`
	}{runs, next})
}
