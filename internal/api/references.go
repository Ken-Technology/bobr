// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// objectReferences answers every field of the project's live objects that names this object, sorted by id:
// GET /admin/v1/objects/{kind}/{name}/references. An unknown kind or an object that does not exist is not_found,
// as for GET /admin/v1/objects/{kind}/{name}; the settings object always exists.
func (a *API) objectReferences(w http.ResponseWriter, r *http.Request) {
	kind, err := objectKind(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", err.Error())
		return
	}
	project, name := principal(r).Project, r.PathValue("name")
	if _, err := a.readObject(r.Context(), project, kind, name); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	objs, err := refs.Load(r.Context(), a.p.Store, project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	found := refs.Find(objs, kind, name)
	if found == nil {
		found = []core.Reference{} // the list is [] when nothing names the object, never null
	}
	writeJSON(w, http.StatusOK, struct {
		References []core.Reference `json:"references"`
	}{found})
}
