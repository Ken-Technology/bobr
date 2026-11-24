// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// OTLP ingest, POST /otlp/v1/traces. Observability task 08 fills it.

// otlpTraces takes OTLP spans from an app that skips the gateway and turns model calls into ledger rows.
func (a *API) otlpTraces(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
