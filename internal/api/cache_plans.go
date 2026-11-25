// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cachePlans serves GET /admin/v1/cache/plans (cache task 21). The handler that replaces this stub
// answers a.notBuilt first while a.p.CachePlans is nil.
func (a *API) cachePlans(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// cachePlanHistory serves GET /admin/v1/cache/plans/history (cache task 21). The handler that replaces this stub
// answers a.notBuilt first while a.p.CachePlans is nil.
func (a *API) cachePlanHistory(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// cachePlansCompute serves POST /admin/v1/cache/plans/compute (cache task 21). The handler that replaces this stub
// answers a.notBuilt first while a.p.CachePlans is nil.
func (a *API) cachePlansCompute(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
