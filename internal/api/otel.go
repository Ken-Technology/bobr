// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The span exporter's admin routes. Observability task 02 fills it.

// testExporter sends one test span to an exporter of the settings.
func (a *API) testExporter(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
