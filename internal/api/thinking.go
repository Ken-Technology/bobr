// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/thinking"
)

// thinkingLevels is the answer of GET /admin/v1/thinking/levels.
type thinkingLevels struct {
	Models []thinking.ModelThinking `json:"models"`
}

// listThinkingLevels is GET /admin/v1/thinking/levels: each chat model and family of the project with the levels
// its model has and what each route entry is sent for each level, in the vendor's words. ?model= answers one; a
// name that is no chat model or family is not_found.
func (a *API) listThinkingLevels(w http.ResponseWriter, r *http.Request) {
	snap, err := a.p.Store.LoadSnapshot(r.Context(), principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	models := thinking.ModelsThinking(thinking.Registry{Models: snap.Models, Families: snap.Families}, snap.Vendors)
	if name := r.URL.Query().Get("model"); name != "" {
		i := slices.IndexFunc(models, func(m thinking.ModelThinking) bool { return m.Name == name })
		if i < 0 {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "no chat model or family is named "+cutRunes(name, 256))
			return
		}
		models = models[i : i+1]
	}
	writeJSON(w, http.StatusOK, thinkingLevels{Models: models})
}
