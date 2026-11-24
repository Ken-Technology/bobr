// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The OpenAI-compatible batch routes. The batch OpenAI batches task fills them.

func (a *API) createBatch(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) listBatches(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getBatch(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) cancelBatch(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
