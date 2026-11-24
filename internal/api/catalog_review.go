// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The review queue: the catalog routes task 07 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) catalogReview(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) acceptReview(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) rejectReview(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
