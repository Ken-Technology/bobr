// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Saved views: named queries, personal or shared. Observability task 15 fills them.

// listViews answers the shared views and the caller's own.
func (a *API) listViews(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// getView answers one view.
func (a *API) getView(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// putView creates or replaces a view; a shared one needs change.
func (a *API) putView(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// deleteView deletes a view; a shared one needs change.
func (a *API) deleteView(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// savedQuery returns the query of the view q.Saved names for p (own, then shared, then preset), with every
// field q sets laid over it and Saved cleared. No such view: an error wrapping core.ErrNotFound.
func (a *API) savedQuery(ctx context.Context, p core.Principal, q core.QuerySpec) (core.QuerySpec, error) {
	return q, core.Errorf(core.ErrNotFound, "saved views are not built yet")
}
