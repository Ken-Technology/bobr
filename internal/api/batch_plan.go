// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// POST /v1/batch/plan. The batch plan route task fills it.

func (a *API) planBatch(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
