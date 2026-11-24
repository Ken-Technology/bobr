// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Price drift: the catalog routes task 23 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) catalogDrift(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
