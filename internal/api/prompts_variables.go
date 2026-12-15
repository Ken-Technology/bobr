// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// listPromptVariables serves GET /admin/v1/prompt-variables: every template variable of the project's prompts, with
// the prompts that use it, filtered by prefix, label and tag as listPrompts filters.
func (a *API) listPromptVariables(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := prompts.VariablesFilter{Prefix: q.Get("prefix"), Label: q.Get("label"), Tag: q.Get("tag")}
	if f.Label != "" && f.Label != core.LatestLabel && !core.ValidPromptLabel(f.Label) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("%q is not a label name", f.Label))
		return
	}
	vars, errs, err := prompts.Variables(r.Context(), a.p.Store, principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Variables []prompts.VariableUse    `json:"variables"`
		Errors    []prompts.VariablesError `json:"errors"`
	}{vars, errs})
}
