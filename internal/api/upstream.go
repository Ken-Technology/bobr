// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

const maxVendorModels = 50 // the most models one add takes

// upstreamVendorModels is GET /admin/v1/upstream/vendors/{name}/models.
func (a *API) upstreamVendorModels(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	list, err := cat.VendorListedModels(r.Context(), principal(r).Project, r.PathValue("name"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// vendorModelAdded is one model addVendorModels built.
type vendorModelAdded struct {
	Name           string `json:"name"`
	VendorModel    string `json:"vendor_model"`
	PriceConfirmed bool   `json:"price_confirmed"`
}

// addVendorModels is POST /admin/v1/upstream/vendors/{name}/models: one model per id (ModelFromListing), written
// create only in one PutMany, all or none. With no note: "add <model> from <vendor>" or "add <n> models from <vendor>".
func (a *API) addVendorModels(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	reason, onBehalfOf, dryRun, err := upstreamNote(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			From string `json:"from"`
		} `json:"models"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if n := len(body.Models); n < 1 || n > maxVendorModels {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("models holds %d ids; send 1 to %d", n, maxVendorModels))
		return
	}
	p, vendor := principal(r), r.PathValue("name")
	created := make([]vendorModelAdded, 0, len(body.Models))
	puts := make([]core.PutObject, 0, len(body.Models))
	zero := int64(0) // create only: a model that exists answers 409
	for i, m := range body.Models {
		if m.ID == "" {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("models[%d] has no id: send an id the vendor lists", i))
			return
		}
		b, err := cat.ModelFromListing(r.Context(), p.Project, modelcat.ListingModel{Vendor: vendor, VendorModel: m.ID, Name: m.Name, From: m.From})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if slices.ContainsFunc(created, func(c vendorModelAdded) bool { return c.Name == b.Name }) {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "two of the models would be named "+b.Name+": give one a name")
			return
		}
		raw, err := json.Marshal(b.Spec)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		puts = append(puts, core.PutObject{Project: p.Project, Kind: core.KindModel, Name: b.Name, Spec: raw, Actor: p.Name,
			ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun, ExpectedVersion: &zero})
		created = append(created, vendorModelAdded{Name: b.Name, VendorModel: m.ID, PriceConfirmed: b.PriceConfirmed})
	}
	if reason == "" {
		reason = fmt.Sprintf("add %d models from %s", len(created), vendor)
		if len(created) == 1 {
			reason = fmt.Sprintf("add %s from %s", created[0].Name, vendor)
		}
	}
	for i := range puts {
		puts[i].Reason = reason
		if _, ok := a.checkAdmin(w, r, puts[i]); !ok {
			return
		}
	}
	_, changes, err := a.p.Store.PutMany(r.Context(), puts)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var warnings []core.CheckResult
	if !dryRun {
		warnings = a.refresh(r, p.Project) // registry_reload when this process could not reload; the poll retries it
	}
	writeJSON(w, http.StatusOK, struct {
		Created  []vendorModelAdded `json:"created"`
		Changes  []core.Change      `json:"changes"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{created, changes, warnings})
}

// upstreamNote is audited with the note optional: a sent note is checked as audited checks it; none answers "".
func upstreamNote(r *http.Request) (reason, onBehalfOf string, dryRun bool, err error) {
	if strings.TrimSpace(r.Header.Get(core.HeaderReason)) != "" {
		return audited(r)
	}
	r = r.Clone(r.Context()) // Clone copies the headers: the caller's request keeps none
	r.Header.Set(core.HeaderReason, "none")
	_, onBehalfOf, dryRun, err = audited(r)
	return "", onBehalfOf, dryRun, err
}
