// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// listChanges answers one page of the project's changes, newest first. The
// cursor is the id of the last change of the previous page.
func (a *API) listChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := core.Kind(q.Get("kind"))
	if kind != "" && kind != core.KindKey && kind != core.KindSecret && !slices.Contains(core.AllKinds, kind) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("unknown kind %q", kind))
		return
	}
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a number from 1 to 500")
			return
		}
		limit = n
	}
	var before int64
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "cursor is not valid")
			return
		}
		before = n
	}
	changes, err := a.p.Store.ListChanges(r.Context(), principal(r).Project, kind, q.Get("name"), before, limit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if changes == nil {
		changes = []core.Change{}
	}
	next := ""
	if len(changes) == limit {
		next = strconv.FormatInt(changes[len(changes)-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, struct {
		Changes    []core.Change `json:"changes"`
		NextCursor string        `json:"next_cursor"`
	}{changes, next})
}

// revertChange writes a change's before back: POST /admin/v1/changes/{id}/revert.
func (a *API) revertChange(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "change id must be a positive number")
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	ch, err := a.p.Store.GetChange(r.Context(), p.Project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.revertTo(w, r, core.PutObject{Project: p.Project, Kind: ch.Kind, Name: ch.Name, Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf, DryRun: dryRun}, ch)
}

// revertObject reverts an object's newest change: POST /admin/v1/objects/{kind}/{name}/revert.
// Reverting twice undoes the first revert, which is then the newest change.
func (a *API) revertObject(w http.ResponseWriter, r *http.Request) {
	in, ok := a.objectWrite(w, r)
	if !ok {
		return
	}
	newest, err := a.p.Store.ListChanges(r.Context(), in.Project, in.Kind, in.Name, 0, 1)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(newest) == 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("%s %s has no change to revert", in.Kind, in.Name))
		return
	}
	a.revertTo(w, r, in, &newest[0])
}

// revertTo writes ch's before back, or deletes the object when before is null.
// in arrives with the project, kind, name, reason, actor and dry run filled.
// There is no version check: a revert writes the old state whatever happened
// since, and the change it writes records both sides.
func (a *API) revertTo(w http.ResponseWriter, r *http.Request, in core.PutObject, ch *core.Change) {
	if ch.Kind == core.KindKey || ch.Kind == core.KindSecret {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "a key or secret change cannot be reverted")
		return
	}
	id := ch.ID
	in.RevertOf = &id
	var liveSpec json.RawMessage // null: not live
	live, err := a.p.Store.GetObject(r.Context(), in.Project, in.Kind, in.Name)
	switch {
	case err == nil:
		liveSpec = live.Spec
	case !errors.Is(err, core.ErrNotFound):
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if isJSONNull(ch.Before) {
		in.Delete = true
	} else {
		in.Spec = ch.Before
	}
	if core.NeedsAdmin(in.Kind, liveSpec, in.Spec) && principal(r).Role != core.RoleAdmin {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden",
			fmt.Sprintf("this change to %s %s needs the admin role", in.Kind, in.Name))
		return
	}
	if in.Delete && live == nil {
		// The no-change body writeObject writes, for an object that is already gone.
		writeJSON(w, http.StatusOK, struct {
			Error   errorDetail    `json:"error"`
			Changed bool           `json:"changed"`
			Object  map[string]any `json:"object"`
		}{
			Error:  errorDetail{Code: "no_change", Message: fmt.Sprintf("%s %s is already deleted", in.Kind, in.Name)},
			Object: map[string]any{"project": in.Project, "kind": in.Kind, "name": in.Name, "version": ch.Version, "deleted": true},
		})
		return
	}
	a.writeObject(w, r, in)
}
