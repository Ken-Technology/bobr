// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// imageGenerations is POST /v1/images/generations. Task 05 builds it; until then it answers 404 not built yet.
func (a *API) imageGenerations(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
