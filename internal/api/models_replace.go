// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	Digest    string                `json:"digest,omitempty"`  // names the plan's writes; an apply sends it back as expect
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
		Expect   string                        `json:"expect"` // the preview's digest: the apply writes only that plan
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
	a.catalogContext(r.Context(), snap, plan)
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
	// The digest names exactly the writes this plan makes, on the versions it read: an apply that sends its preview's
	// digest is refused when the plan made now differs, so it never writes what the person did not see.
	if len(puts) > 0 {
		ans.Digest = replaceDigest(puts)
	}
	if !dryRun && body.Expect != "" && body.Expect != ans.Digest {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", "the places changed after the preview: preview again, then apply")
		return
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

// catalogContext gives each compared model that sets no context window its catalog identity's, as the model's page
// shows it. A model added by the replace reads the copy's identity. A catalog the store cannot read leaves it 0.
func (a *API) catalogContext(ctx context.Context, snap *core.Snapshot, plan *modelops.ReplacePlan) {
	fill := func(f *modelops.ModelFacts, spec core.ModelSpec) {
		if f.ContextWindow > 0 || spec.Catalog == "" {
			return
		}
		if m, err := a.p.Store.GetCatalogModel(ctx, spec.Catalog); err == nil {
			f.ContextWindow = m.ContextWindow
		}
	}
	for i := range plan.Compare.From {
		fill(&plan.Compare.From[i], snap.Models[plan.Compare.From[i].Name])
	}
	to := snap.Models[plan.Compare.To.Name]
	if plan.Create != nil {
		to = *plan.Create
	}
	fill(&plan.Compare.To, to)
}

// replaceDigest is the SHA-256, in hex, of puts in order: each one's kind, name, former name, expected version and spec.
func replaceDigest(puts []core.PutObject) string {
	h := sha256.New()
	for _, p := range puts {
		v := int64(-1)
		if p.ExpectedVersion != nil {
			v = *p.ExpectedVersion
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00", p.Kind, p.Name, p.RenameFrom, v)
		h.Write(p.Spec)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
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
