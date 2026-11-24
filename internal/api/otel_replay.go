// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Replaying stored calls to an exporter, POST /admin/v1/otel/replay. Observability task 07 fills it.

// otelReplay exports a window of stored calls again to one exporter.
func (a *API) otelReplay(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
