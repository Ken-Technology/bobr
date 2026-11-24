// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The experiment lifecycle routes: stop and conclude. Each answers "not built yet" until task 11 merges.
// Task 11 replaces each body; keep the method names, which Routes names.

// stopExperiment answers POST /admin/v1/experiments/{name}/stop: stops a running experiment.
func (a *API) stopExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// concludeExperiment answers POST /admin/v1/experiments/{name}/conclude: concludes an experiment and ships one variant.
func (a *API) concludeExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
