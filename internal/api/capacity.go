// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Learned capacity: the budget routes task 10 of the budgets workstream builds. Each answers 404 not built yet until then.

func (a *API) listCapacity(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) resetCapacity(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
