// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// importCatalogModel is POST /admin/v1/catalog/models/{lab}/{model}/import: one audited registry write of a new
// model built from the identity, routed to the vendors the caller names. The caller is the actor, never catalog.
// It fetches and calls nothing: the catalog and the project's listings already hold what it reads.
func (a *API) importCatalogModel(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Name  string     `json:"name"`
		Tiers [][]string `json:"tiers"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	spec, err := cat.ImportSpec(r.Context(), p.Project, modelcat.ImportRequest{Identity: r.PathValue("lab") + "/" + r.PathValue("model"),
		Name: body.Name, Tiers: body.Tiers})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	zero := int64(0) // create only: a model that exists answers 409
	a.writeObject(w, r, core.PutObject{Project: p.Project, Kind: core.KindModel, Name: body.Name, Spec: raw, Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun, ExpectedVersion: &zero})
}
