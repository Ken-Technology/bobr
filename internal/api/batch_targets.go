// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// GET /admin/v1/batch/targets. The batch target stats task fills it.

func (a *API) batchTargets(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
