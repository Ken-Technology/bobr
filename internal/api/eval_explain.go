// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// A result's explanation and a run's diff: the eval handlers evals task 09 builds. Each answers a.notBuilt until then.

func (a *API) explainResult(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) diffRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
