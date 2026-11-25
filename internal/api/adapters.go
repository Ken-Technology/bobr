// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/adapter/presets"
	"github.com/Ken-Technology/bobr/internal/core"
)

// adapterView is one adapter as GET /admin/v1/adapters shows it: core.AdapterInfo without its function fields.
type adapterView struct {
	Name      string               `json:"name"`
	Types     []core.OperationType `json:"types"`
	Auth      []string             `json:"auth"`
	KeyHeader string               `json:"key_header"`
	Dialects  bool                 `json:"dialects"`
}

// listAdapters is GET /admin/v1/adapters: every adapter registered in this binary, sorted by name.
func (a *API) listAdapters(w http.ResponseWriter, r *http.Request) {
	infos := core.ListAdapters()
	views := make([]adapterView, 0, len(infos))
	for _, info := range infos {
		v := adapterView{Name: info.Name, Types: info.Types, Auth: info.Auth, KeyHeader: info.KeyHeader, Dialects: info.Dialects}
		if v.Types == nil { // an adapter whose types come from each vendor's spec (mapped) lists none
			v.Types = []core.OperationType{}
		}
		views = append(views, v)
	}
	writeJSON(w, http.StatusOK, views)
}

// listPresets is GET /admin/v1/presets: every vendor preset bobr ships, sorted by name.
func (a *API) listPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, presets.All())
}
