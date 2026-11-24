// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The experiment report route. Each answers "not built yet" until task 03 merges.
// Task 03 replaces each body; keep the method names, which Routes names.

// getExperimentReport answers GET /admin/v1/experiments/{name}/report: the report of one phase.
func (a *API) getExperimentReport(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
