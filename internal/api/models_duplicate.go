// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelops"
)

// duplicateModel adds a model copied from another: POST /admin/v1/models/{name}/duplicate. It never overwrites:
// the write expects the new name not to exist.
func (a *API) duplicateModel(w http.ResponseWriter, r *http.Request) {
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		invalid(err.Error())
		return
	}
	var body struct {
		To           string            `json:"to"`
		Catalog      string            `json:"catalog"`
		VendorModels map[string]string `json:"vendor_models"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		invalid(err.Error())
		return
	}
	p, from := principal(r), r.PathValue("name")
	switch {
	case body.To == "":
		invalid("to is required: the new model's name")
		return
	case body.To == from:
		invalid("to must differ from " + from)
		return
	}
	obj, err := a.p.Store.GetObject(r.Context(), p.Project, core.KindModel, from)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	decoded, err := core.DecodeSpec(core.KindModel, obj.Spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrUnreadable, "model %s: %v", from, err))
		return
	}
	src := *decoded.(*core.ModelSpec)
	for _, vendor := range slices.Sorted(maps.Keys(body.VendorModels)) {
		switch {
		case !routesTo(src, vendor):
			invalid(fmt.Sprintf("vendor_models names %s, which is not in the route of %s", vendor, from))
			return
		case body.VendorModels[vendor] == "":
			invalid(fmt.Sprintf("vendor_models gives %s an empty id: give the new model's id at %s", vendor, vendor))
			return
		}
	}
	spec, notes := modelops.Duplicate(src, modelops.DuplicateOptions{From: from, Name: body.To, Catalog: body.Catalog,
		VendorModels: body.VendorModels})
	raw, err := json.Marshal(spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	warnings := make([]core.CheckResult, 0, len(notes))
	for _, n := range notes {
		warnings = append(warnings, core.CheckResult{Name: "duplicate", Message: n, Advisory: true})
	}
	zero := int64(0)
	a.writeObjectWith(w, r, core.PutObject{Project: p.Project, Kind: core.KindModel, Name: body.To, Spec: raw,
		Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun,
		ExpectedVersion: &zero}, "the spec equals the stored one", warnings)
}

// routesTo reports whether any entry of m's route is at vendor.
func routesTo(m core.ModelSpec, vendor string) bool {
	for _, tier := range m.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor {
				return true
			}
		}
	}
	return false
}
