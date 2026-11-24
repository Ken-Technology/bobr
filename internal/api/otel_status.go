// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The span export and ingest status, GET /admin/v1/otel/status. Observability task 05 fills it.

// otelStatus answers each exporter's health and today's ingest funnel.
func (a *API) otelStatus(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
