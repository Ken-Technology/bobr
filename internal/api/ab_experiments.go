// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The experiment routes: read one, start it, change its weights. Each answers "not built yet" until task 02 merges.
// Task 02 replaces each body; keep the method names, which Routes names.

// getExperiment answers GET /admin/v1/experiments/{name}: one experiment with its phases and events.
func (a *API) getExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// startExperiment answers POST /admin/v1/experiments/{name}/start: starts a draft experiment.
func (a *API) startExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// rampExperiment answers POST /admin/v1/experiments/{name}/ramp: changes a running experiment's weights.
func (a *API) rampExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
