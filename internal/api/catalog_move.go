// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Family move and revert: the catalog routes task 17 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) moveFamily(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) revertFamily(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
