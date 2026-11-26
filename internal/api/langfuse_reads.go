// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Langfuse's v1 reads of traces, observations and sessions. Task 77 fills them.

func (a *API) langfuseListTraces(w http.ResponseWriter, r *http.Request)       { a.notBuilt(w, r) } // task 77
func (a *API) langfuseGetTrace(w http.ResponseWriter, r *http.Request)         { a.notBuilt(w, r) } // task 77
func (a *API) langfuseListObservations(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 77
func (a *API) langfuseGetObservation(w http.ResponseWriter, r *http.Request)   { a.notBuilt(w, r) } // task 77
func (a *API) langfuseListSessions(w http.ResponseWriter, r *http.Request)     { a.notBuilt(w, r) } // task 77
func (a *API) langfuseGetSession(w http.ResponseWriter, r *http.Request)       { a.notBuilt(w, r) } // task 77
