// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// The catalog workstream's handlers are in catalog_<part>.go, one file per task that builds them.

// The API is the catalog's prober: a probe goes through the gateway pipeline in process.
var _ core.Prober = (*API)(nil)

// catalogService returns the catalog service, or answers the route as not built and returns nil.
func (a *API) catalogService(w http.ResponseWriter, r *http.Request) *modelcat.Service {
	if a.p.Catalog == nil {
		a.notBuilt(w, r)
		return nil
	}
	return a.p.Catalog
}
