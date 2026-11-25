// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// checkBody is the body of POST /admin/v1/prompts/{name}/check (CheckPromptRequest).
type checkBody struct {
	Version int64  `json:"version"`
	Label   string `json:"label,omitempty"` // empty means production
}

// checkAnswer is its answer (CheckPromptResult).
type checkAnswer struct {
	Name        string             `json:"name"`
	Label       string             `json:"label"`
	FromVersion int64              `json:"from_version"` // the version the label names now; 0 for a new label
	Version     int64              `json:"version"`
	Protected   bool               `json:"protected"`
	OK          bool               `json:"ok"` // every result that is not advisory passed
	Checks      []core.CheckResult `json:"checks"`
}

// checkPrompt serves POST /admin/v1/prompts/{name}/check: the results of the checks a move of label to version
// would run, for any label, protected or not, whatever the caller's role. It writes nothing and calls no model.
// A failed advisory result is listed and leaves ok true. A label that already names version moves nothing, so no
// check runs and the answer lists none.
func (a *API) checkPrompt(w http.ResponseWriter, r *http.Request) {
	var body checkBody
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	name := r.PathValue("name")
	if !core.ValidObjectName(core.KindPrompt, name) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("%s is not a valid prompt name", name))
		return
	}
	if body.Version < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "version must be a positive number")
		return
	}
	label := body.Label
	if label == "" {
		label = core.DefaultPromptLabel
	}
	if !core.ValidPromptLabel(label) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("%q is not a label name: 1-64 characters of a-z, 0-9, _ and -, not latest and not v and digits", label))
		return
	}

	ctx, project := r.Context(), principal(r).Project
	if _, err := a.p.Store.GetObject(ctx, project, core.KindPrompt, name); err != nil {
		if errors.Is(err, core.ErrNotFound) {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s does not exist", name))
			return
		}
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	labels, _, err := a.readLabels(ctx, project, name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	protected, err := prompts.Protected(ctx, a.p.Store, project, label)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	results, err := prompts.CheckMove(ctx, a.p.Store, project, name, label, body.Version)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	ans := checkAnswer{Name: name, Label: label, FromVersion: labels[label], Version: body.Version, Protected: protected, OK: true,
		Checks: []core.CheckResult{}}
	for _, c := range results {
		ans.Checks = append(ans.Checks, c)
		if !c.OK && !c.Advisory {
			ans.OK = false
		}
	}
	writeJSON(w, http.StatusOK, ans)
}
