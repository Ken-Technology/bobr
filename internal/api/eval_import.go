// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The export and the imports of results and labels: the eval handlers evals task 19 builds. Each answers a.notBuilt until then.

func (a *API) exportRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) importResults(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) importLabels(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
