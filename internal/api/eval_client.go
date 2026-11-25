// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Client runs: results and the finish: the eval handlers evals task 18 builds. Each answers a.notBuilt until then.

func (a *API) postResults(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) finishRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
