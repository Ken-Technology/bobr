// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// changeSetResult is the answer of a write of a change set: the set (nil when fewer than two objects changed), the
// changes it made, the "<kind> <name>" of each object it left as it was, and the write's warnings.
type changeSetResult struct {
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Changes   []core.Change      `json:"changes"`
	Unchanged []string           `json:"unchanged"`
	Warnings  []core.CheckResult `json:"warnings"`
}

// revertChangeSet writes each object of a change set back to its state before the set, as one new set:
// POST /admin/v1/change-sets/{id}/revert. When an object changed after the set, it answers 409 naming each one and
// writes nothing, unless force=true.
func (a *API) revertChangeSet(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(r.PathValue("id"))
	if !ok {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "the change set id must be a positive number")
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	force := false
	if v := r.URL.Query().Get("force"); v != "" {
		if force, err = strconv.ParseBool(v); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "force must be true or false")
			return
		}
	}
	p := principal(r)
	set, changes, err := a.p.Store.GetChangeSet(r.Context(), p.Project, id)
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("change set %d does not exist", id))
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	base := core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role,
		OnBehalfOf: onBehalfOf, DryRun: dryRun}
	puts, unchanged, since, err := a.undoPuts(r.Context(), set, changes, base, force)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(since) > 0 {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", fmt.Sprintf(
			"change set %d cannot be undone as it is: %s. Undo with force=true to write their state from before the set anyway.",
			id, strings.Join(since, ", ")))
		return
	}
	// Each write meets the admin rule a single write meets. Below admin, it is pinned to the version the check read.
	for i := range puts {
		version, ok := a.checkAdmin(w, r, puts[i])
		if !ok {
			return
		}
		if !RoleAtLeast(p.Role, core.RoleAdmin) {
			puts[i].ExpectedVersion = &version
		}
	}
	ans := changeSetResult{Changes: []core.Change{}, Unchanged: unchanged, Warnings: []core.CheckResult{}}
	if len(puts) > 0 {
		var warnings []core.CheckResult
		ans.ChangeSet, _, ans.Changes, err = core.PutSet(ab.CollectWarnings(r.Context(), &warnings), a.p.Store,
			core.ChangeSetInput{Title: "Undo: " + set.Title, Note: reason, Actor: p.Name, ActorKind: p.Kind,
				OnBehalfOf: onBehalfOf, RevertOf: &set.ID}, puts)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		ans.Warnings = append(ans.Warnings, warnings...)
		// A put whose spec equals the live one changed nothing: the object is already at its state before the set.
		for _, in := range puts {
			if !slices.ContainsFunc(ans.Changes, func(c core.Change) bool { return c.Kind == in.Kind && c.Name == in.Name }) {
				ans.Unchanged = append(ans.Unchanged, string(in.Kind)+" "+in.Name)
			}
		}
	}
	if ans.Changes == nil {
		ans.Changes = []core.Change{}
	}
	if !dryRun && len(ans.Changes) > 0 {
		ans.Warnings = append(ans.Warnings, a.refresh(r, p.Project)...)
	}
	writeJSON(w, http.StatusOK, ans)
}

// undoPuts returns the writes that put each object of set back to its state before the set: its spec before, or a
// delete when the set created it. base carries the project, the reason, the actor, on-behalf-of and the dry run flag.
// Each put is a revert of its change and expects the object's live version, so a write that lands during the undo
// answers a version conflict instead of being overwritten. unchanged lists the "<kind> <name>" of each object the set
// created that is already gone. changedSince describes each object whose newest change is not the set's change for
// it; with it non-empty, puts is nil. force leaves changedSince empty and writes every object back all the same. A
// rename is undone by renaming the object back to its name before the set, with its spec from before, ahead of the
// other writes. A set holding a change only the change log has is ErrInvalid.
func (a *API) undoPuts(ctx context.Context, set *core.ChangeSet, changes []core.Change, base core.PutObject, force bool) (
	puts []core.PutObject, unchanged []string, changedSince []string, err error) {
	for _, c := range changes {
		if slices.Contains(core.ChangeOnlyKinds, c.Kind) {
			return nil, nil, nil, core.Errorf(core.ErrInvalid, "change set %d cannot be undone: it holds %s, which cannot be reverted",
				set.ID, core.AKindChange(c.Kind))
		}
	}
	// A rename is undone by renaming the object back, first, so the other writes find it under its old name. Each
	// budget the set rewrote keeps counting the calls made under every name it is renamed back from.
	backFields := map[string][][2]string{} // budget field -> each name renamed back from, and the name it takes again
	for _, c := range changes {
		if field, ok := budgetFieldOfKind[c.Kind]; ok && c.Renames() {
			backFields[field] = append(backFields[field], [2]string{c.Name, c.RenamedFrom})
		}
	}
	var renames, rest []core.Change
	for _, c := range changes {
		if c.Renames() {
			renames = append(renames, c)
		} else {
			rest = append(rest, c)
		}
	}
	changes = append(renames, rest...)
	unchanged = []string{}
	for _, c := range changes {
		live, err := a.p.Store.GetObject(ctx, base.Project, c.Kind, c.Name)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return nil, nil, nil, err
		}
		newest, err := a.p.Store.ListChanges(ctx, base.Project, c.Kind, c.Name, 0, 1)
		if err != nil {
			return nil, nil, nil, err
		}
		if len(newest) > 0 && newest[0].ID != c.ID && !force {
			if live != nil {
				changedSince = append(changedSince, fmt.Sprintf("%s %s changed after it (now version %d)", c.Kind, c.Name, live.Version))
			} else {
				changedSince = append(changedSince, fmt.Sprintf("%s %s was deleted after it", c.Kind, c.Name))
			}
			continue
		}
		in := base
		in.Kind, in.Name = c.Kind, c.Name
		rid := c.ID
		in.RevertOf = &rid
		version := int64(0)
		if live != nil {
			version = live.Version
		}
		in.ExpectedVersion = &version
		switch {
		case c.Renames():
			in.Name, in.RenameFrom, in.Spec = c.RenamedFrom, c.Name, c.Before
		case isJSONNull(c.Before):
			// The set created the object: the undo deletes it, unless it is gone already.
			if live == nil {
				unchanged = append(unchanged, string(c.Kind)+" "+c.Name)
				continue
			}
			in.Delete = true
		case c.Kind == core.KindBudget:
			in.Spec = c.Before
			for _, field := range slices.Sorted(maps.Keys(backFields)) {
				for _, names := range backFields[field] {
					if in.Spec, _, err = budgetWithFormerName(in.Spec, field, names[0], names[1]); err != nil {
						return nil, nil, nil, err
					}
				}
			}
		default:
			in.Spec = c.Before
		}
		puts = append(puts, in)
	}
	if len(changedSince) > 0 {
		return nil, nil, changedSince, nil
	}
	return puts, unchanged, nil, nil
}

// maxActorFilter is the most bytes the actor filter of the change set list may have.
const maxActorFilter = 256

// listChangeSets answers one page of the project's change sets, newest first: GET /admin/v1/change-sets. The cursor
// is the id of the last set of the previous page.
func (a *API) listChangeSets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	actor := q.Get("actor")
	if !plainText(actor, maxActorFilter) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("actor must be at most %d bytes of valid UTF-8, with no control characters", maxActorFilter))
		return
	}
	limit, before, ok := pageParams(w, q.Get("limit"), q.Get("cursor"))
	if !ok {
		return
	}
	sets, err := a.p.Store.ListChangeSets(r.Context(), principal(r).Project, core.ChangeSetFilter{Actor: actor, BeforeID: before, Limit: limit})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if sets == nil {
		sets = []core.ChangeSet{}
	}
	next := ""
	if len(sets) == limit {
		next = strconv.FormatInt(sets[len(sets)-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, struct {
		ChangeSets []core.ChangeSet `json:"change_sets"`
		NextCursor string           `json:"next_cursor"`
	}{sets, next})
}
