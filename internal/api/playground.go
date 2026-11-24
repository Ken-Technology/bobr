// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// createPlaygroundRun serves POST /admin/v1/playground/runs; prompts task 14 builds it.
func (a *API) createPlaygroundRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
