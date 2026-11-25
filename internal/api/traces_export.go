// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Trace export, send and delete. Observability task 52 fills them.

// getTraceOTLP answers one trace as an OTLP ExportTraceServiceRequest.
func (a *API) getTraceOTLP(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 52

// sendTraces sends a window of stored traces to one exporter.
func (a *API) sendTraces(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 52

// deleteTrace deletes one trace and everything of it.
func (a *API) deleteTrace(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 52

// deleteTraces deletes the traces a filter selects.
func (a *API) deleteTraces(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 52
