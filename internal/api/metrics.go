// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The Prometheus metrics, GET /metrics. Observability task 18 fills it.

// serveMetrics writes every Parts.Metrics source in the Prometheus text format.
func (a *API) serveMetrics(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
