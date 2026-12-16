// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// listChanges answers one page of the project's changes, newest first. The
// cursor is the id of the last change of the previous page. change_set keeps
// one set's changes; collapse=sets shows each set once, as its newest change.
// With either, the answer also carries the sets the page's changes belong to.
func (a *API) listChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := core.Kind(q.Get("kind"))
	if kind != "" && !slices.Contains(core.ChangeOnlyKinds, kind) && !slices.Contains(core.AllKinds, kind) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("unknown kind %q", kind))
		return
	}
	limit, before, ok := pageParams(w, q.Get("limit"), q.Get("cursor"))
	if !ok {
		return
	}
	var setID int64
	if v := q.Get("change_set"); v != "" {
		if setID, ok = positiveID(v); !ok {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "change_set must be a positive number")
			return
		}
	}
	collapse := false
	switch q.Get("collapse") {
	case "":
	case "sets":
		collapse = true
	default:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", `collapse must be "sets"`)
		return
	}
	project := principal(r).Project
	changes, err := a.p.Store.ListChangesBy(r.Context(), project, core.ChangeFilter{Kind: kind, Name: q.Get("name"),
		ChangeSet: setID, CollapseSets: collapse, BeforeID: before, Limit: limit})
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
	if !collapse && setID == 0 {
		writeJSON(w, http.StatusOK, struct {
			Changes    []core.Change `json:"changes"`
			NextCursor string        `json:"next_cursor"`
		}{changes, next})
		return
	}
	var ids []int64
	for _, c := range changes {
		if c.ChangeSet != nil && !slices.Contains(ids, *c.ChangeSet) {
			ids = append(ids, *c.ChangeSet)
		}
	}
	sets, err := a.p.Store.GetChangeSets(r.Context(), project, ids)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if sets == nil {
		sets = []core.ChangeSet{}
	}
	writeJSON(w, http.StatusOK, struct {
		Changes    []core.Change    `json:"changes"`
		NextCursor string           `json:"next_cursor"`
		ChangeSets []core.ChangeSet `json:"change_sets"`
	}{changes, next, sets})
}

// pageParams reads a list's limit (1 to 500, default 50) and cursor (the id the
// page starts below, 0 for none). It answers a bad value itself and returns false.
func pageParams(w http.ResponseWriter, limitParam, cursorParam string) (limit int, before int64, ok bool) {
	limit = 50
	if limitParam != "" {
		n, ok := positiveID(limitParam)
		if !ok || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a number from 1 to 500")
			return 0, 0, false
		}
		limit = int(n)
	}
	if cursorParam != "" {
		n, ok := positiveID(cursorParam)
		if !ok {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "cursor is not valid")
			return 0, 0, false
		}
		before = n
	}
	return limit, before, true
}

// positiveID parses v as a whole number of 1 or more, written in decimal digits only: no sign, no spaces.
func positiveID(v string) (int64, bool) {
	if v == "" || strings.Trim(v, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && n >= 1
}

// revertChange writes a change's before back: POST /admin/v1/changes/{id}/revert.
func (a *API) revertChange(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(r.PathValue("id"))
	if !ok {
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
		Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun}, ch)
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

// revertTo writes ch's before back, or deletes the object when before is null. A rename change made alone is
// reverted by renaming the object back, with its spec from before; one in a change set is refused, naming the set,
// since the set's undo also puts back every reference it rewrote.
// in arrives with the project, kind, name, reason, actor and dry run filled.
// There is no version check against the reverted change: a revert writes the old state whatever happened since.
// Below admin, the write is pinned to the version the role check read, so a write in between answers conflict.
func (a *API) revertTo(w http.ResponseWriter, r *http.Request, in core.PutObject, ch *core.Change) {
	if slices.Contains(core.ChangeOnlyKinds, ch.Kind) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", core.AKindChange(ch.Kind)+" cannot be reverted")
		return
	}
	id := ch.ID
	in.RevertOf = &id
	if ch.RenamedFrom != "" {
		// A rename rewrote every place that named the object, in its set: only the set's undo puts them all back.
		if ch.ChangeSet != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf(
				"change %d renamed %s %s; undo its change set %d to rename it back", ch.ID, ch.Kind, ch.RenamedFrom, *ch.ChangeSet))
			return
		}
		in.Name, in.RenameFrom, in.Spec = ch.RenamedFrom, ch.Name, ch.Before
		a.writeObject(w, r, in)
		return
	}
	live, err := a.p.Store.GetObject(r.Context(), in.Project, in.Kind, in.Name)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if isJSONNull(ch.Before) {
		in.Delete = true
	} else {
		in.Spec = ch.Before
	}
	if in.Delete && live == nil {
		// The role check runs first, as it does for every revert that writes.
		if _, ok := a.checkAdmin(w, r, in); !ok {
			return
		}
		// The no-change body writeObject writes, for an object that is already gone, at the version it was
		// deleted at: every write's change has the object's new version, so that is the newest change's.
		version := ch.Version
		newest, err := a.p.Store.ListChanges(r.Context(), in.Project, in.Kind, in.Name, 0, 1)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if len(newest) > 0 {
			version = newest[0].Version
		}
		writeJSON(w, http.StatusOK, struct {
			Error   errorDetail    `json:"error"`
			Changed bool           `json:"changed"`
			Object  map[string]any `json:"object"`
		}{
			Error:  errorDetail{Code: "no_change", Message: fmt.Sprintf("%s %s is already deleted", in.Kind, in.Name)},
			Object: map[string]any{"project": in.Project, "kind": in.Kind, "name": in.Name, "version": version, "deleted": true},
		})
		return
	}
	a.writeObject(w, r, in)
}
