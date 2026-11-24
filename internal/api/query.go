// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The analytics query, POST /admin/v1/query. Observability task 03 fills it.

// postQuery answers one query over the ledger.
func (a *API) postQuery(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
