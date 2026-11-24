// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// langfuseGetPrompt serves GET /api/public/v2/prompts/{name}; prompts task 11 builds it.
func (a *API) langfuseGetPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// langfuseListPrompts serves GET /api/public/v2/prompts; prompts task 11 builds it.
func (a *API) langfuseListPrompts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
