// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Sync, sources, the catalog's models and families, and listings: the catalog routes task 02 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) catalogSync(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) catalogSources(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) putCatalogSource(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) catalogModels(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) catalogModel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) catalogFamily(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) catalogListings(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
