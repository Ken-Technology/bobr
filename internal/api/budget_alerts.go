// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Budget alerts: the budget route task 05 of the budgets workstream builds. It answers 404 not built yet until then.

func (a *API) listBudgetAlerts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
