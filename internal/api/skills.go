// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// listSkills answers GET /admin/v1/skills: every skill in the binary, as a SkillList.
// Task 04 fills it; until then it answers 404 not_found.
func (a *API) listSkills(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// getSkill answers GET /admin/v1/skills/{name}[?file=<path>]: one Skill, with every file or only that one.
// Task 04 fills it; until then it answers 404 not_found.
func (a *API) getSkill(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
