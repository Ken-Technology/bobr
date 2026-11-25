// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The span export and ingest status, GET /admin/v1/otel/status.

// otelStatus answers GET /admin/v1/otel/status (read): every exporter's health as each process wrote it, and
// today's ingest funnel, with every outcome of core.IngestOutcomes (0 where nothing was counted).
func (a *API) otelStatus(w http.ResponseWriter, r *http.Request) {
	p := principal(r).Project
	day := a.p.Clock.Now().UTC().Truncate(24 * time.Hour)
	health, err := a.p.Store.ExportHealth(r.Context(), p)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if health == nil {
		health = []core.ExportHealth{} // "exporters" is a list, never null
	}
	stored, err := a.p.Store.IngestStats(r.Context(), p, day)
	if err != nil && !errors.Is(err, core.ErrNotFound) { // not found: ingest is not built yet, or counted nothing today
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	counts := make(map[string]int64, len(core.IngestOutcomes))
	for _, o := range core.IngestOutcomes {
		counts[o] = stored[o]
	}
	writeJSON(w, http.StatusOK, core.OtelStatus{Exporters: health,
		Ingest: core.IngestDay{Day: day.Format(time.DateOnly), Counts: counts}})
}
