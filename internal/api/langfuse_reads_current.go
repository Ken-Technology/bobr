// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Langfuse's score reads (v1 and v2 paths, v3) and its v2 observations. Task 78 fills them.

func (a *API) langfuseListScores(w http.ResponseWriter, r *http.Request)         { a.notBuilt(w, r) } // task 78
func (a *API) langfuseListObservationsV2(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 78
func (a *API) langfuseListScoresV3(w http.ResponseWriter, r *http.Request)       { a.notBuilt(w, r) } // task 78
