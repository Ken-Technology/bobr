// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// keyBatchResult is the answer of the key batch routes: every key named, in the order named, as it is after the
// write; the changes written; and their set when two or more keys changed.
type keyBatchResult struct {
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Keys      []core.APIKey      `json:"keys"`
	Changes   []core.Change      `json:"changes"`
	Warnings  []core.CheckResult `json:"warnings,omitempty"`
}

// revokeKeys revokes many keys of the caller's project in one write and one change set: POST /admin/v1/keys/revoke.
func (a *API) revokeKeys(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	a.keyBatch(w, r, &body, func(audit core.Audit, project string, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
		return a.p.Store.RevokeKeys(r.Context(), project, body.IDs, audit, dryRun)
	})
}

// updateKeys gives many keys of the caller's project one role in one write and one change set:
// POST /admin/v1/keys/update. Every process's key check reads the key from the database, so the role holds from
// each key's next request.
func (a *API) updateKeys(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs  []string      `json:"ids"`
		Role core.Role4Key `json:"role"`
	}
	a.keyBatch(w, r, &body, func(audit core.Audit, project string, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
		return a.p.Store.UpdateKeyRoles(r.Context(), project, body.IDs, body.Role, audit, dryRun)
	})
}

// keyBatch reads the audit headers and body, runs write, and answers its result. After a write that changed a key it
// refreshes this process's keys, which a request falls back on while the database does not answer.
func (a *API) keyBatch(w http.ResponseWriter, r *http.Request, body any,
	write func(audit core.Audit, project string, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error)) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err := readJSON(w, r, 1<<20, body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	var res keyBatchResult
	res.ChangeSet, res.Keys, res.Changes, err = write(audit, p.Project, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun && len(res.Changes) > 0 {
		a.p.Log.Info("keys changed", "project", p.Project, "path", r.URL.Path, "changes", len(res.Changes))
		res.Warnings = a.refresh(r, p.Project)
	}
	writeJSON(w, http.StatusOK, res)
}
