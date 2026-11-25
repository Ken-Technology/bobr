// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cacheStats serves GET /admin/v1/cache/stats (cache task 04). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheAdmin is nil.
func (a *API) cacheStats(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// cachePurge serves POST /admin/v1/cache/purge (cache task 04). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheAdmin is nil.
func (a *API) cachePurge(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
