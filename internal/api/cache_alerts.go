// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheAlerts serves GET /admin/v1/cache/alerts (cache task 22): the project's cache alert events, newest first,
// with what each channel answered, filtered by operation (an operation name) and by since (an RFC 3339 time) when
// set. Not built while CacheAlerts is nil.
func (a *API) cacheAlerts(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheAlerts == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	in := core.CacheAlertsInput{Project: principal(r).Project, Operation: q.Get("operation")}
	if in.Operation != "" && !core.ValidName(in.Operation) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", cacheReportOperationMsg)
		return
	}
	if s := q.Get("since"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
			return
		}
		in.Since = t
	}
	alerts, err := a.p.CacheAlerts.List(r.Context(), in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if alerts == nil {
		alerts = []core.CacheAlert{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
}
