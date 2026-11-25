// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cacheSimulate serves POST /admin/v1/cache/simulate (cache task 18). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheSimulator is nil.
func (a *API) cacheSimulate(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
