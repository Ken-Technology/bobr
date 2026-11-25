// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Cases from calls and the dataset revert: the eval handlers evals task 12 builds. Each answers a.notBuilt until then.

func (a *API) addCasesFromCalls(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) revertDataset(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
