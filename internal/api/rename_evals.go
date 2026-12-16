// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// evals: suites and judges take the object rename route. Added here rather than in renameKinds' literal so each
// workstream's kinds stay in its own file.
func init() { renameKinds = append(renameKinds, core.KindSuite, core.KindJudge) }

// renameDataset renames a dataset and every suite that names it: POST /admin/v1/eval/datasets/{name}/rename. A
// dataset is no registry object, so it has its own route; it answers what the object rename route answers. A labels
// dataset keeps its name, which is how its rubric finds it: the store refuses it for every key, so no role check
// here could let an admin through.
func (a *API) renameDataset(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body struct {
		To string `json:"to"`
	}
	if err := readJSON(w, r, 4096, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p, name := principal(r), r.PathValue("name")
	res := renameResult{Warnings: []core.CheckResult{}}
	res.ChangeSet, res.Changes, err = a.p.Store.RenameDataset(r.Context(), p.Project, name, body.To, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if !dryRun { // the suites it rewrote, and the former name the registry snapshot holds
		res.Warnings = append(res.Warnings, a.refresh(r, p.Project)...)
	}
	writeJSON(w, http.StatusOK, res)
}
