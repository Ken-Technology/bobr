// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"
)

// Rebuilding the hourly rollups, POST /admin/v1/analytics/rebuild.

// rebuildInput is the body of a rebuild: until left out is the server clock's now.
type rebuildInput struct {
	Since *time.Time `json:"since"`
	Until *time.Time `json:"until"`
}

// rebuildResult is the answer of a rebuild: since rounded down to the hour, until, and the hours marked.
type rebuildResult struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	Hours int       `json:"hours"`
}

// rebuildAnalytics marks every hour of the key's project from since to until for recomputing; the job
// observability.rollups recomputes them from the ledger within a few minutes. Not audited: a rollup is derived data,
// not config. until not after since, or a range over 400 days, is 400 invalid with the store's message.
func (a *API) rebuildAnalytics(w http.ResponseWriter, r *http.Request) {
	var in rebuildInput
	if err := readJSON(w, r, 4<<10, &in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if in.Since == nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since is required")
		return
	}
	since, until := in.Since.UTC(), a.p.Clock.Now().UTC()
	if in.Until != nil {
		until = in.Until.UTC()
	}
	if err := a.p.Store.MarkRollupsDirty(r.Context(), principal(r).Project, since, until); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	from := since.Truncate(time.Hour)
	writeJSON(w, http.StatusOK, rebuildResult{Since: from, Until: until, Hours: int((until.Sub(from) + time.Hour - 1) / time.Hour)})
}
