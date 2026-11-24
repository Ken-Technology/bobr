// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Explain, recount and preview: the budget routes task 07 of the budgets workstream builds. Each answers 404 not built yet
// until then.

func (a *API) explainBudget(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) recountBudget(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) previewBudget(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
