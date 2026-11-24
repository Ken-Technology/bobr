// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// listPrompts serves GET /admin/v1/prompts; prompts task 05 builds it.
func (a *API) listPrompts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// getPrompt serves GET /admin/v1/prompts/{name}; prompts task 05 builds it.
func (a *API) getPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// setPromptLabel serves PUT /admin/v1/prompts/{name}/labels/{label}; prompts task 05 builds it.
func (a *API) setPromptLabel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// deletePromptLabel serves DELETE /admin/v1/prompts/{name}/labels/{label}; prompts task 05 builds it.
func (a *API) deletePromptLabel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// bindPrompt serves PUT /admin/v1/operations/{name}/prompt; prompts task 05 builds it.
func (a *API) bindPrompt(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
