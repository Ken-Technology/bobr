// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Budget reads: the budget routes task 08 of the budgets workstream builds. Each answers 404 not built yet until then.

func (a *API) listBudgets(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getBudget(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
