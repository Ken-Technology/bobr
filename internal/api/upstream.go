// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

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
// create only in one write, all or none: two or more are one change set, titled "Add <n> models from <vendor>" with
// the note as its note. With no note, each change says "add <model> from <vendor>" or "add <n> models from <vendor>".
// A write closes the open inbox items whose id a model now sends (closeUsedItems). An id a model already sends at the
// vendor is a conflict, and one id twice is invalid.
func (a *API) addVendorModels(w http.ResponseWriter, r *http.Request) {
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
	snap, err := a.p.Registry.Snapshot(p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	sent := map[string]bool{} // the ids of this request so far
	created := make([]vendorModelAdded, 0, len(body.Models))
	puts := make([]core.PutObject, 0, len(body.Models))
	zero := int64(0) // create only: a model that exists answers 409
	for i, m := range body.Models {
		if m.ID == "" {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("models[%d] has no id: send an id the vendor lists", i))
			return
		}
		if sent[m.ID] {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("models[%d] repeats the id %s: send each id once", i, m.ID))
			return
		}
		sent[m.ID] = true
		// As the inbox's Add model: a model that sends the id already makes a second one moot.
		if at := modelcat.RoutedAt(snap, vendor, m.ID); at != "" {
			a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrConflict,
				"model %s already sends %s at %s: a second model would send the same id", at, m.ID, vendor))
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
	note := reason // the set's note is the person's own; each change gets bobr's sentence when there is none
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
	set, _, changes, err := core.PutSet(r.Context(), a.p.Store, core.ChangeSetInput{
		Title: fmt.Sprintf("Add %d models from %s", len(created), vendor), Note: note,
		Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, puts)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var warnings []core.CheckResult
	if !dryRun {
		warnings = a.refresh(r, p.Project) // registry_reload when this process could not reload; the poll retries it
		a.closeUsedItems(r, p.Project)
	}
	writeJSON(w, http.StatusOK, struct {
		Created   []vendorModelAdded `json:"created"`
		ChangeSet *core.ChangeSet    `json:"change_set"`
		Changes   []core.Change      `json:"changes"`
		Warnings  []core.CheckResult `json:"warnings,omitempty"`
	}{created, set, changes, warnings})
}

// closeUsedItems closes the open new_version and new_model items whose id a model of project now sends, after a
// write that may have added one (modelcat.CloseRoutedItems). A failure is logged: the catalog's next run closes them.
func (a *API) closeUsedItems(r *http.Request, project string) {
	if a.p.Catalog == nil {
		return
	}
	if _, err := a.p.Catalog.CloseRoutedItems(r.Context(), project); err != nil {
		a.p.Log.Warn("inbox items for ids in use not closed", "project", project, "err", err)
	}
}
