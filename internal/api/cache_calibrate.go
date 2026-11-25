// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// cacheCalibrations serves GET /admin/v1/cache/calibrations (cache task 17). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheCalibrator is nil.
func (a *API) cacheCalibrations(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// cacheCalibrate serves POST /admin/v1/cache/calibrate (cache task 17). The handler that replaces this stub
// answers a.notBuilt first while a.p.CacheCalibrator is nil.
func (a *API) cacheCalibrate(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
