// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// One trace: its summary, spans, calls and steps. Observability task 41, then 47, fills it.

// getTrace answers one trace with its spans, calls, steps and failing steps.
func (a *API) getTrace(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 41, then 47
