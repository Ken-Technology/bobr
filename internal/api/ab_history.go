// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The experiment list and history routes. Each answers "not built yet" until task 06 merges.
// Task 06 replaces each body; keep the method names, which Routes names.

// listExperiments answers GET /admin/v1/experiments: every experiment with its newest report.
func (a *API) listExperiments(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// getExperimentHistory answers GET /admin/v1/experiments/{name}/history: one metric's hourly values over a phase.
func (a *API) getExperimentHistory(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
