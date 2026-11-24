// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// verdictDrift is GET /admin/v1/verdicts/drift. Task 21 builds it; until then it answers 404 not built yet.
func (a *API) verdictDrift(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
