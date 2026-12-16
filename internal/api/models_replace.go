// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelops"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// replaceAnswer is what POST /admin/v1/models/replace answers.
type replaceAnswer struct {
	Compare   modelops.Compare      `json:"compare"`
	Refs      []modelops.ReplaceRef `json:"refs"`
	Created   *core.Object          `json:"created"`
	ChangeSet *core.ChangeSet       `json:"change_set"`
	Changes   []core.Change         `json:"changes"`
	Refusal   string                `json:"refusal,omitempty"` // on a dry run: the sentence the apply would refuse with
	Warnings  []core.CheckResult    `json:"warnings,omitempty"`
}

// replaceModel replaces models with another wherever they are named: POST /admin/v1/models/replace. The writes land
// in one change set, so one undo takes them all back. A dry run is the preview: each place, what changes there, and
// each place that cannot take the model, and the refusal the apply would answer when it would refuse.
func (a *API) replaceModel(w http.ResponseWriter, r *http.Request) {
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		invalid(err.Error())
		return
	}
	var body struct {
		From     []string                      `json:"from"`
		To       string                        `json:"to"`
		Refs     []string                      `json:"refs"`
		Thinking map[string]core.ThinkingLevel `json:"thinking"`
		Create   *modelops.CreateOptions       `json:"create"`
	}
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		invalid(err.Error())
		return
	}
	p := principal(r)
	snap, err := a.p.Registry.Snapshot(p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The objects refs.Load reads, with their versions too, so each write lands on the version it was planned on.
	objs, versions := refs.Objects{}, map[string]int64{}
	for _, kind := range core.AllKinds {
		list, err := a.p.Store.ListObjects(r.Context(), p.Project, kind)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		objs[kind] = map[string]json.RawMessage{}
		for _, o := range list {
			objs[kind][o.Name], versions[string(kind)+"/"+o.Name] = o.Spec, o.Version
		}
	}
	plan, err := modelops.PlanReplace(objs, snap, modelops.ReplaceRequest{From: body.From, To: body.To, Refs: body.Refs,
		Thinking: body.Thinking, Create: body.Create})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	ans := replaceAnswer{Compare: plan.Compare, Refs: plan.Refs, Changes: []core.Change{}, Warnings: replaceNotes(plan.Warnings)}
	if err := plan.Err(); err != nil {
		if !dryRun {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		ans.Refusal = err.Error()
		writeJSON(w, http.StatusOK, ans) // the preview names each place that cannot take the model
		return
	}
	puts := plan.Puts(core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind,
		ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun})
	for i := range puts {
		if puts[i].ExpectedVersion == nil {
			v := versions[string(puts[i].Kind)+"/"+puts[i].Name]
			puts[i].ExpectedVersion = &v
		}
	}
	var from []string // the planner's From, a name given twice once
	for _, f := range plan.Compare.From {
		from = append(from, f.Name)
	}
	in := core.ChangeSetInput{Title: fmt.Sprintf("Replace %s with %s", strings.Join(from, ", "), body.To),
		Note: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	admin := RoleAtLeast(p.Role, core.RoleAdmin)
	var (
		set       *core.ChangeSet
		written   []core.Object
		changes   []core.Change
		collected []core.CheckResult
	)
	if !admin || dryRun {
		// A dry run first: it returns exactly the changes the write would make, so the role check sees those. On a
		// dry run it is the answer.
		check := slices.Clone(puts)
		for i := range check {
			check[i].DryRun = true
		}
		if set, written, changes, err = core.PutSet(ab.CollectWarnings(r.Context(), &collected), a.p.Store, in, check); err != nil {
			if msg := invalidText(err); dryRun && msg != "" {
				ans.Refusal = msg
				ans.Warnings = append(ans.Warnings, collected...)
				writeJSON(w, http.StatusOK, ans) // the preview says what the apply would refuse
				return
			}
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if !admin {
			if msg := changesNeedAdmin(snap, changes); msg != "" {
				writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
				return
			}
		}
	}
	if !dryRun {
		collected = nil // the write raises the dry run's warnings again
		if set, written, changes, err = core.PutSet(ab.CollectWarnings(r.Context(), &collected), a.p.Store, in, puts); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if len(changes) > 0 {
			collected = append(collected, a.refresh(r, p.Project)...)
			a.closeUsedItems(r, p.Project)
		}
	}
	ans.ChangeSet, ans.Changes = set, append(ans.Changes, changes...)
	for i, o := range written {
		if plan.Create != nil && o.Kind == core.KindModel && o.Name == body.To {
			ans.Created = &written[i]
		}
	}
	ans.Warnings = append(ans.Warnings, collected...)
	writeJSON(w, http.StatusOK, ans)
}

// invalidText is the sentence a write refused as invalid answers 400 with (in writeStoreError's order), which a dry
// run carries in refusal instead; "" for any other error (a failed check, a conflict, a missing object), which a dry
// run answers as the write does.
func invalidText(err error) string {
	var ce *core.CheckError
	switch {
	case errors.As(err, &ce), errors.Is(err, core.ErrCheckFailed), errors.Is(err, core.ErrForbidden), errors.Is(err, core.ErrNotFound),
		!errors.Is(err, core.ErrInvalid):
		return ""
	}
	return err.Error()
}

// replaceNotes are the plan's notes as the advisory warnings every write answer carries.
func replaceNotes(notes []string) []core.CheckResult {
	var out []core.CheckResult
	for _, n := range notes {
		out = append(out, core.CheckResult{Name: "replace", Message: n, Advisory: true})
	}
	return out
}

// changesNeedAdmin is the refusal a caller below admin gets for changes, worded as apply words it: what the
// project's admin_only setting locks first, then a change only an admin may make; "" when there is none.
func changesNeedAdmin(snap *core.Snapshot, changes []core.Change) string {
	for _, c := range changes {
		if msg := adminOnlyRefusal(snap, c.Kind, c.Name, c.Before, c.After); msg != "" {
			return msg
		}
	}
	for _, c := range changes {
		if core.NeedsAdmin(c.Kind, c.Before, c.After) {
			return fmt.Sprintf("this change to %s %s needs the admin role", c.Kind, c.Name)
		}
	}
	return ""
}
