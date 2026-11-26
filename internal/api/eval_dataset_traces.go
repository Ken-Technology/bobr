// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// addCasesFromTraces adds a dataset's cases from traces or sessions. Task 74 fills it.
func (a *API) addCasesFromTraces(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 74
