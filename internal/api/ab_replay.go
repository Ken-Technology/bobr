// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The replay route. Each answers "not built yet" until task 18 merges.
// Task 18 replaces each body; keep the method names, which Routes names.

// replayExperiment answers POST /admin/v1/experiments/{name}/replay: replays a phase's arms on an eval suite.
func (a *API) replayExperiment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
