// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The scores of a trace or a session. Observability task 50 fills them.

// listTraceScores answers the scores of a trace, or of one span of it.
func (a *API) listTraceScores(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 50

// listSessionScores answers the scores whose target is a session.
func (a *API) listSessionScores(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 50
