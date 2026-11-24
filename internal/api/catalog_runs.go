// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Catalog runs: the catalog routes task 12 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) catalogRuns(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
