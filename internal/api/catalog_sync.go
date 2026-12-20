// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// Sync, sources, the catalog's models and families, and listings.

// catalogSync runs sources now: POST /admin/v1/catalog/sync, one source query value per source.
func (a *API) catalogSync(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	sources := r.URL.Query()["source"]
	res, err := cat.Sync(r.Context(), p.Project, sources, modelcat.RunOptions{DryRun: dryRun, Prober: a})
	runs := make([]int64, 0, len(res.Runs))
	for _, run := range res.Runs {
		runs = append(runs, run.ID)
	}
	a.p.Log.Info("catalog sync", "project", p.Project, "by", p.Name, "reason", reason, "on_behalf_of", onBehalfOf,
		"dry_run", dryRun, "runs", runs, "running", res.Running)
	var limited *modelcat.LimitedError
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", strconv.Itoa(limited.RetrySeconds()))
		writeError(w, FormatAdmin, http.StatusTooManyRequests, "limited", limited.Error())
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// catalogSources lists the sources: GET /admin/v1/catalog/sources. editable says whether the caller may change each one.
func (a *API) catalogSources(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	p := principal(r)
	sources, err := cat.Sources(r.Context(), p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// editable: the write needs the admin role in the catalog admin project, so only its admins get a switch.
	admin, err := cat.AdminProject(r.Context())
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	editable := p.Project == admin && RoleAtLeast(p.Role, core.RoleAdmin)
	for i := range sources {
		sources[i].Editable = editable
		if sources[i].Kind != "vendors" {
			continue
		}
		if sources[i].Vendors, err = cat.VendorStates(r.Context(), p.Project); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Sources []modelcat.SourceInfo `json:"sources"`
	}{sources})
}

// putCatalogSource merges a patch into one source's catalog_source object, in the catalog admin project only:
// PUT /admin/v1/catalog/sources/{name}.
func (a *API) putCatalogSource(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	admin, err := cat.AdminProject(r.Context())
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	p := principal(r)
	if p.Project != admin {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "catalog sources are set in the catalog admin project, "+admin)
		return
	}
	var patch modelcat.SourcePatch
	if err := readJSON(w, r, 64<<10, &patch); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	name := r.PathValue("name")
	if !core.ValidName(name) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "a catalog source name is 1 to 128 bytes of letters, digits, . _ and -")
		return
	}
	merged, err := cat.MergeSource(r.Context(), name, patch)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.writeObject(w, r, core.PutObject{Project: admin, Kind: core.KindCatalogSource, Name: name, Spec: merged, Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf, DryRun: dryRun})
}

// catalogStatuses are the statuses a catalog model may have.
var catalogStatuses = []string{"ga", "preview", "deprecated", "retired"}

// catalogModels searches the catalog: GET /admin/v1/catalog/models.
func (a *API) catalogModels(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	cq := core.CatalogQuery{Q: q.Get("q"), Lab: q.Get("lab"), Family: q.Get("family"), Provider: q.Get("provider"),
		Status: q.Get("status"), Cursor: q.Get("cursor")}
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	switch {
	case len(cq.Q) > 256:
		invalid("q is at most 256 bytes")
		return
	case cq.Lab != "" && !core.ValidName(cq.Lab):
		invalid("lab is not a lab name")
		return
	case cq.Family != "" && !core.ValidIdentity(cq.Family):
		invalid("family is a catalog family, <lab>/<line>")
		return
	case cq.Provider != "" && !core.ValidName(cq.Provider):
		invalid("provider is not a provider name")
		return
	case cq.Status != "" && !slices.Contains(catalogStatuses, cq.Status):
		invalid("status is ga, preview, deprecated or retired")
		return
	case cq.Cursor != "" && !core.ValidIdentity(cq.Cursor):
		invalid("cursor is not a cursor this route gave")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			invalid("limit is a whole number from 1 to 500")
			return
		}
		cq.Limit = n
	}
	models, next, err := a.p.Store.ListCatalogModels(r.Context(), cq)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Models     []core.CatalogModel `json:"models"`
		NextCursor string              `json:"next_cursor"`
	}{models, next})
}

// catalogModelDetail is one catalog model, its offers, its family's members and the project's models that are it.
type catalogModelDetail struct {
	Model          core.CatalogModel   `json:"model"`
	Offers         []core.Offer        `json:"offers"`
	Members        []core.CatalogModel `json:"members"`
	RegistryModels []string            `json:"registry_models"`
}

// catalogModel shows one identity: GET /admin/v1/catalog/models/{lab}/{model}.
func (a *API) catalogModel(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	id := r.PathValue("lab") + "/" + r.PathValue("model")
	if !core.ValidIdentity(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "a catalog model is <lab>/<model>, such as acme/swift-3")
		return
	}
	ctx := r.Context()
	m, err := a.p.Store.GetCatalogModel(ctx, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	out := catalogModelDetail{Model: m, Members: []core.CatalogModel{}, RegistryModels: []string{}}
	if out.Offers, err = a.p.Store.OffersFor(ctx, "", id); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if m.Family != "" {
		if out.Members, err = a.p.Store.FamilyMembers(ctx, m.Family); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	snap, err := a.p.Registry.Snapshot(principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	for name, spec := range snap.Models {
		if spec.Catalog == id {
			out.RegistryModels = append(out.RegistryModels, name)
		}
	}
	slices.Sort(out.RegistryModels)
	writeJSON(w, http.StatusOK, out)
}

// catalogFamily shows one catalog family: GET /admin/v1/catalog/families/{lab}/{line}.
func (a *API) catalogFamily(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	lab := r.PathValue("lab")
	id := lab + "/" + r.PathValue("line")
	if !core.ValidIdentity(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "a catalog family is <lab>/<line>, such as acme/swift")
		return
	}
	members, err := a.p.Store.FamilyMembers(r.Context(), id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(members) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "catalog family "+id+" has no members")
		return
	}
	writeJSON(w, http.StatusOK, core.CatalogFamily{ID: id, Lab: lab, Members: members})
}

// catalogListings lists what the project's vendors list: GET /admin/v1/catalog/listings.
func (a *API) catalogListings(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	var matched *bool
	if v := q.Get("matched"); v != "" {
		if v != "true" && v != "false" {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "matched must be true or false")
			return
		}
		b := v == "true"
		matched = &b
	}
	listings, err := a.p.Store.ListListings(r.Context(), principal(r).Project, q.Get("vendor"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if matched != nil {
		listings = slices.DeleteFunc(listings, func(l core.Listing) bool { return (l.ModelID != "") != *matched })
	}
	writeJSON(w, http.StatusOK, struct {
		Listings []core.Listing `json:"listings"`
	}{listings})
}
