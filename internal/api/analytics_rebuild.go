// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Rebuilding the hourly rollups, POST /admin/v1/analytics/rebuild. Observability task 13 fills it.

// rebuildAnalytics marks the hours of a window for recomputing.
func (a *API) rebuildAnalytics(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
