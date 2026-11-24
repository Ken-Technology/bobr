// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// GET /admin/v1/batch/jobs/{id}/explain. The batch explain task fills it.

func (a *API) explainBatchJob(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
