// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// callVerdicts is GET /admin/v1/calls/{id}/verdicts. Task 06 builds it; until then it answers 404 not built yet.
func (a *API) callVerdicts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
