// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// pushPrompts serves POST /admin/v1/prompts/push; prompts task 12 builds it.
func (a *API) pushPrompts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
