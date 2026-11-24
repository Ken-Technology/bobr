// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Vendor bills: the budget routes task 13 of the budgets workstream builds. Each answers 404 not built yet until then.

func (a *API) putBills(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) reconcileBills(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
