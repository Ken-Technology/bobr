// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Family status and moves: the catalog routes task 03 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) familyStatus(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) familyMoves(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
