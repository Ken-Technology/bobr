// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The outcome routes. Each answers "not built yet" until task 08 merges.
// Task 08 replaces each body; keep the method names, which Routes names.

// postOutcomes answers POST /v1/outcomes: stores the business outcomes an app reports.
func (a *API) postOutcomes(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// listOutcomes answers GET /admin/v1/outcomes: one page of outcomes.
func (a *API) listOutcomes(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
