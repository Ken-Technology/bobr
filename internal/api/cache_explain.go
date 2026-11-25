// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// callCache serves GET /admin/v1/calls/{id}/cache (cache task 19). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheExplainer is nil.
func (a *API) callCache(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
