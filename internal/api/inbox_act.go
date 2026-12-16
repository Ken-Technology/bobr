// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/inbox"
)

// actInbox carries out one action on one inbox item: POST /admin/v1/inbox/act. It takes the audit headers every
// audited write takes, the note optional as on every one: with none, the action writes a sentence of its own. The service
// checks the action, the item's state and what the item offers, and applies the role rule of the object routes.
func (a *API) actInbox(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r) // the note is optional, as on every audited write
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var in struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := readJSON(w, r, 4<<10, &in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if in.ID == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "id is required")
		return
	}
	p := principal(r)
	warnings := []core.CheckResult{}
	res, err := a.Inbox().Act(ab.CollectWarnings(r.Context(), &warnings), inbox.ActInput{Project: p.Project, ID: in.ID, Action: in.Action,
		Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf, ActorRole: p.Role, DryRun: dryRun})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun && len(res.Changes) > 0 {
		warnings = append(warnings, a.refresh(r, p.Project)...)
	}
	writeJSON(w, http.StatusOK, struct {
		Item     core.InboxItem     `json:"item"`
		Changes  []core.Change      `json:"changes"`
		Warnings []core.CheckResult `json:"warnings"`
	}{res.Item, res.Changes, warnings})
}

// actInboxMany carries out many inbox items' actions as one change set: POST /admin/v1/inbox/act-many. It takes the
// audit headers act takes; the note, when given, is the set's note and each change's reason.
func (a *API) actInboxMany(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r) // the note is optional, as on act
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var in struct {
		Acts []struct {
			ID     string `json:"id"`
			Action string `json:"action"`
		} `json:"acts"`
	}
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	picks := make([]inbox.ActPick, 0, len(in.Acts))
	for _, x := range in.Acts {
		picks = append(picks, inbox.ActPick{ID: x.ID, Action: x.Action})
	}
	p := principal(r)
	warnings := []core.CheckResult{}
	res, err := a.Inbox().ActMany(ab.CollectWarnings(r.Context(), &warnings), inbox.ActManyInput{Project: p.Project, Picks: picks,
		Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf, ActorRole: p.Role, DryRun: dryRun})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun && len(res.Changes) > 0 {
		warnings = append(warnings, a.refresh(r, p.Project)...)
	}
	writeJSON(w, http.StatusOK, struct {
		Items     []core.InboxItem   `json:"items"`
		Changes   []core.Change      `json:"changes"`
		ChangeSet *core.ChangeSet    `json:"change_set"`
		Warnings  []core.CheckResult `json:"warnings"`
	}{res.Items, res.Changes, res.ChangeSet, warnings})
}
