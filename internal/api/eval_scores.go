// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Scores on calls: the eval handlers evals task 22 builds. Each answers a.notBuilt until then.

func (a *API) postScores(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) listCallScores(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
