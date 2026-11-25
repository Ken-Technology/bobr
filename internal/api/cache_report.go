// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cacheReport serves GET /admin/v1/cache/report (cache task 16). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheReporter is nil.
func (a *API) cacheReport(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// cacheRefresh serves POST /admin/v1/cache/refresh (cache task 16). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheReporter is nil.
func (a *API) cacheRefresh(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
