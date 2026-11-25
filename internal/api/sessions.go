// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Sessions and users. Observability task 48 fills them.

// listSessions answers one page of sessions.
func (a *API) listSessions(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 48

// getSession answers one session with its traces and the calls outside them.
func (a *API) getSession(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 48

// listUsers answers one page of users.
func (a *API) listUsers(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 48

// getUser answers one user with their sessions.
func (a *API) getUser(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 48
