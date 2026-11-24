// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// listPromptVersions serves GET /admin/v1/prompts/{name}/versions; prompts task 09 builds it.
func (a *API) listPromptVersions(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// diffPrompt serves GET /admin/v1/prompts/{name}/diff; prompts task 09 builds it.
func (a *API) diffPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// getPromptStats serves GET /admin/v1/prompts/{name}/stats; prompts task 09 builds it.
func (a *API) getPromptStats(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
