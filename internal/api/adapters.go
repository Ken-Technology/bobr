// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// listAdapters is GET /admin/v1/adapters. Task 20 builds it; until then it answers 404 not built yet.
func (a *API) listAdapters(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// listPresets is GET /admin/v1/presets. Task 20 builds it; until then it answers 404 not built yet.
func (a *API) listPresets(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
