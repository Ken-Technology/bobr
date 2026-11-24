// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// checkPrompt serves POST /admin/v1/prompts/{name}/check; prompts task 08 builds it.
func (a *API) checkPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
