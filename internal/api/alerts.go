// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The alert routes. Observability task 16 fills them.

// listAlerts answers each alert with the state of each of its series.
func (a *API) listAlerts(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// listAlertEvents answers an alert's state changes, newest first.
func (a *API) listAlertEvents(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
