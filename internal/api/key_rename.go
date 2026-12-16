// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keyRenameResult is the answer of a key rename: the key as it is after the write, the changes written, and their
// set when two or more changed.
type keyRenameResult struct {
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Key       *core.APIKey       `json:"key"`
	Changes   []core.Change      `json:"changes"`
	Warnings  []core.CheckResult `json:"warnings,omitempty"`
}

// renameKey renames a key of the caller's project, with the budgets and the quota that name it as a caller:
// POST /admin/v1/keys/{id}/rename. Every key check reads the key from the database, so the key's next call is made
// under its new name.
func (a *API) renameKey(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		To string `json:"to"`
	}
	if err := readJSON(w, r, 4096, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	var res keyRenameResult
	res.ChangeSet, res.Key, res.Changes, err = a.p.Store.RenameKey(r.Context(), p.Project, r.PathValue("id"), body.To, audit, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun {
		a.p.Log.Info("key renamed", "project", p.Project, "name", res.Key.Name, "from", res.Changes[0].RenamedFrom,
			"changes", len(res.Changes))
		res.Warnings = a.refresh(r, p.Project)
	}
	writeJSON(w, http.StatusOK, res)
}
