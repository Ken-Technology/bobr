// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Catalog model import: the catalog routes task 24 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) importCatalogModel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
