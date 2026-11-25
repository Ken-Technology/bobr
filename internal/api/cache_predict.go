// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cachePredict serves POST /admin/v1/cache/predict (cache task 20). The handler that replaces this stub
// answers a.notBuilt first while a.p.CachePredictor is nil.
func (a *API) cachePredict(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
