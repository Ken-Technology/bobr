// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cacheAlerts serves GET /admin/v1/cache/alerts (cache task 22). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheAlerts is nil.
func (a *API) cacheAlerts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
