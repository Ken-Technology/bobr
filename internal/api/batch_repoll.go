// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// POST /admin/v1/batch/chunks/{id}/repoll. The batch recovery task fills it.

func (a *API) repollBatchChunk(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
