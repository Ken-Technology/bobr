// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The Langfuse-shaped trace routes under /api/public. Observability task 53 fills them.

// langfuseOTLP takes OTLP spans as POST /otlp/v1/traces does, on Langfuse's path.
func (a *API) langfuseOTLP(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53

// langfuseProjects answers the key's project in Langfuse's shape.
func (a *API) langfuseProjects(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53

// langfuseScores takes one score or a list of them.
func (a *API) langfuseScores(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53

// langfuseIngestion takes a Langfuse ingestion batch.
func (a *API) langfuseIngestion(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53

// langfuseMediaStart answers a media id and, when the bytes are new, an upload URL.
func (a *API) langfuseMediaStart(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53

// langfuseMediaUpload takes a media item's bytes; a signed token in the query stands for the key.
func (a *API) langfuseMediaUpload(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53

// langfuseMediaPatch records how a media upload went.
func (a *API) langfuseMediaPatch(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 53
