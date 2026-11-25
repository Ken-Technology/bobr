// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The label queue: the eval handlers evals task 14 builds. Each answers a.notBuilt until then.

func (a *API) listLabelQueues(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) enqueueLabels(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) nextLabel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) submitLabel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) skipLabel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
