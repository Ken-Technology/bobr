// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// renameObjects renames many objects of one kind, and every reference to each, as one change set:
// POST /admin/v1/renames. It takes the kinds the one-object route takes, refuses the list whole when one rename would
// be refused, and writes as renameObject does (applyRenames).
func (a *API) renameObjects(w http.ResponseWriter, r *http.Request) {
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		invalid(err.Error())
		return
	}
	var body struct {
		Kind    core.Kind    `json:"kind"`
		Renames []renamePair `json:"renames"`
	}
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		invalid(err.Error())
		return
	}
	kind, pairs := body.Kind, body.Renames
	switch {
	case kind == "":
		invalid("kind is required: the kind of every object renamed")
		return
	case !slices.Contains(core.AllKinds, kind):
		invalid(fmt.Sprintf("unknown kind %q; an object kind is one of %s", kind, core.JoinKinds(core.AllKinds)))
		return
	case !slices.Contains(renameKinds, kind):
		invalid(notRenamable(kind))
		return
	case len(pairs) == 0:
		invalid("renames is required: one or more {from, to} pairs")
		return
	case len(pairs) > maxRenames:
		invalid(fmt.Sprintf("renames holds %d pairs; rename at most %d at once", len(pairs), maxRenames))
		return
	}
	if msg := renamesRefusal(kind, pairs); msg != "" {
		invalid(msg)
		return
	}
	title := fmt.Sprintf("Rename %d %s", len(pairs), core.KindPlural(kind))
	if len(pairs) == 1 {
		title = fmt.Sprintf("Rename %s %s to %s", kind, pairs[0].From, pairs[0].To)
	}
	a.applyRenames(w, r, kind, pairs, title, reason, onBehalfOf, dryRun)
}

// renamesRefusal is why the list of renames of kind is refused before anything is read: an object renamed twice, two
// renames to one name, a new name another rename moves away from, or a pair's own refusal (renameRefusal); "" when
// none is.
func renamesRefusal(kind core.Kind, pairs []renamePair) string {
	from, to := map[string]bool{}, map[string]string{} // to: new name -> the name it is given to
	for _, p := range pairs {
		if from[p.From] {
			return fmt.Sprintf("%s %s is renamed twice", kind, p.From)
		}
		from[p.From] = true
	}
	for _, p := range pairs {
		if msg := renameRefusal(kind, p.From, p.To); msg != "" {
			return fmt.Sprintf("renaming %s %s to %q: %s", kind, p.From, p.To, msg)
		}
		if other, ok := to[p.To]; ok {
			return fmt.Sprintf("%s %s and %s %s would both be named %s", kind, other, kind, p.From, p.To)
		}
		to[p.To] = p.From
		if from[p.To] {
			return fmt.Sprintf("%s %s would be named %s, which another rename moves away: rename in two steps", kind, p.From, p.To)
		}
	}
	return ""
}
