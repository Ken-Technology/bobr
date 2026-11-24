// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// renderPrompt serves POST /admin/v1/prompts/render; prompts task 10 builds it.
func (a *API) renderPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// fetchPrompt serves GET /v1/prompts/{name}; prompts task 10 builds it.
func (a *API) fetchPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// fetchPrompts serves GET /v1/prompts; prompts task 10 builds it.
func (a *API) fetchPrompts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
