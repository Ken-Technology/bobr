// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// One run and the catalog diff: the catalog routes task 14 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) catalogRun(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) catalogDiff(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
