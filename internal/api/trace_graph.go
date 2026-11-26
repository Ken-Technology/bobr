// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// getTraceGraph answers a trace drawn as steps and edges. Task 71 fills it.
func (a *API) getTraceGraph(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 71
