// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The dataset batches: delete many datasets, and give many one description, each in one write. Their changes are of
// kind dataset, so a set of them cannot be undone (core.ChangeOnlyKinds).

// datasetBatchResult is the answer of the dataset batch routes: one change per dataset that changed, in the order of
// names; their set when two or more changed; and each dataset already as asked, as "dataset <name>".
type datasetBatchResult struct {
	ChangeSet *core.ChangeSet `json:"change_set"`
	Changes   []core.Change   `json:"changes"`
	Unchanged []string        `json:"unchanged"`
}

// deleteDatasets deletes many datasets: POST /admin/v1/eval/datasets/delete. A labels dataset needs an admin key, as
// DELETE /admin/v1/eval/datasets/{name} asks; one named with a key below admin refuses the whole batch.
func (a *API) deleteDatasets(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body struct {
		Names []string `json:"names"`
	}
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p := principal(r)
	if p.Role != core.RoleAdmin {
		ds, err := a.p.Store.ListDatasets(r.Context(), p.Project)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		for _, d := range ds {
			if d.Kind == core.DatasetLabels && slices.Contains(body.Names, d.Name) {
				a.writeEvalError(w, core.Errorf(core.ErrForbidden, "deleting labels dataset %s needs an admin key", d.Name))
				return
			}
		}
	}
	res := datasetBatchResult{Unchanged: []string{}}
	res.ChangeSet, res.Changes, err = a.p.Store.DeleteDatasets(r.Context(), p.Project, body.Names, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// updateDatasets gives many datasets one description: POST /admin/v1/eval/datasets/update. An empty description
// clears it; a labels dataset is refused, as PUT /admin/v1/eval/datasets/{name} refuses to write one.
func (a *API) updateDatasets(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body struct {
		Names       []string `json:"names"`
		Description *string  `json:"description"`
	}
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	if body.Description == nil {
		adminBadRequest(w, "description is required; an empty one clears it")
		return
	}
	var res datasetBatchResult
	res.ChangeSet, res.Changes, res.Unchanged, err = a.p.Store.SetDatasetDescriptions(r.Context(), principal(r).Project,
		body.Names, *body.Description, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
