// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Runs and their results: the eval handlers evals task 04 builds. Each answers a.notBuilt until then.

func (a *API) listRuns(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) startRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) stopRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) listResults(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
