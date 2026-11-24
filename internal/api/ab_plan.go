// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The plan route. Each answers "not built yet" until task 12 merges.
// Task 12 replaces each body; keep the method names, which Routes names.

// planExperiment answers GET /admin/v1/operations/{name}/plan: how many units and days a test needs.
func (a *API) planExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
