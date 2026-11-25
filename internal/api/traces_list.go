// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The trace list. Observability task 46 fills it.

// listTraces answers one page of traces the trace filter q selects.
func (a *API) listTraces(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 46
