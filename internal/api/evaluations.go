// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// evaluations is POST /v1/evaluations. Task 03 builds it; until then it answers 404 not built yet.
func (a *API) evaluations(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
