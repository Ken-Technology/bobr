// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/skillset"
)

// listSkills answers GET /admin/v1/skills: every skill in the binary, as a SkillList.
func (a *API) listSkills(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"skills": skillset.List(a.p.Version)})
}

// getSkill answers GET /admin/v1/skills/{name}[?file=<path>]: one Skill, with every file or only that one.
// A skill or file the binary does not carry is 404 not_found.
func (a *API) getSkill(w http.ResponseWriter, r *http.Request) {
	s, err := skillset.Get(r.PathValue("name"), r.URL.Query().Get("file"), a.p.Version)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}
