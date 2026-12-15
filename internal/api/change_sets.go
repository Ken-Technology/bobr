// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// changeSetWrite is the body of POST /admin/v1/change-sets.
type changeSetWrite struct {
	Title  string               `json:"title"`
	Writes []changeSetWriteItem `json:"writes"`
}

// changeSetWriteItem is one write of a change set: exactly one of Spec, Patch or Delete.
type changeSetWriteItem struct {
	Kind            core.Kind       `json:"kind"`
	Name            string          `json:"name"`
	Spec            json.RawMessage `json:"spec"`
	Patch           json.RawMessage `json:"patch"`
	Delete          bool            `json:"delete"`
	ExpectedVersion *int64          `json:"expected_version"`
}

// maxChangeSetTitle is the most bytes a change set's title may have.
const maxChangeSetTitle = 200

// writeChangeSet writes many registry objects as one change set: all of them or none, one entry in history.
// Each write is held to the rule of a single write (checkAdmin), and below admin it lands on the version that
// check read, so the whole set is refused when one write needs admin or another write landed in between.
func (a *API) writeChangeSet(w http.ResponseWriter, r *http.Request) {
	invalid := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		invalid(err.Error())
		return
	}
	var body changeSetWrite
	if err := readJSON(w, r, 8<<20, &body); err != nil {
		invalid(err.Error())
		return
	}
	body.Title = strings.TrimSpace(body.Title) // a blank title takes the store's default, as a blank note is none
	if msg := checkChangeSetWrite(body); msg != "" {
		invalid(msg)
		return
	}

	p := principal(r)
	base := core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role,
		OnBehalfOf: onBehalfOf, DryRun: dryRun}
	puts := make([]core.PutObject, 0, len(body.Writes))
	for i, wr := range body.Writes {
		in := base
		in.Kind, in.Name, in.ExpectedVersion = wr.Kind, wr.Name, wr.ExpectedVersion
		switch {
		case wr.Delete:
			in.Delete = true
		case wr.Patch != nil:
			// As PATCH /admin/v1/objects/{kind}/{name}: merged over the live spec, expecting the version it read.
			live, err := a.readObject(r.Context(), p.Project, wr.Kind, wr.Name)
			if err != nil {
				a.writeStoreError(w, FormatAdmin, err)
				return
			}
			merged, err := mergePatch(live.Spec, wr.Patch)
			if err != nil {
				invalid(fmt.Sprintf("write %d: %v", i+1, err))
				return
			}
			in.Spec = merged
			if in.ExpectedVersion == nil {
				in.ExpectedVersion = &live.Version
			}
		default:
			in.Spec = wr.Spec
		}
		version, ok := a.checkAdmin(w, r, in)
		if !ok {
			return
		}
		if !RoleAtLeast(p.Role, core.RoleAdmin) {
			in.ExpectedVersion = &version // checkAdmin already answered conflict for any other expected version
		}
		puts = append(puts, in)
	}

	var warnings []core.CheckResult
	set, _, changes, err := core.PutSet(ab.CollectWarnings(r.Context(), &warnings), a.p.Store,
		core.ChangeSetInput{Title: body.Title, Note: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, puts)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun && len(changes) > 0 {
		warnings = append(warnings, a.refresh(r, p.Project)...)
	}
	changed := map[string]bool{}
	for _, c := range changes {
		changed[string(c.Kind)+" "+c.Name] = true
	}
	unchanged := []string{}
	for _, wr := range body.Writes {
		if k := string(wr.Kind) + " " + wr.Name; !changed[k] {
			unchanged = append(unchanged, k)
		}
	}
	if changes == nil {
		changes = []core.Change{}
	}
	if warnings == nil {
		warnings = []core.CheckResult{}
	}
	writeJSON(w, http.StatusOK, struct {
		ChangeSet *core.ChangeSet    `json:"change_set"`
		Changes   []core.Change      `json:"changes"`
		Unchanged []string           `json:"unchanged"`
		Warnings  []core.CheckResult `json:"warnings"`
	}{set, changes, unchanged, warnings})
}

// checkChangeSetWrite is the message of the first thing wrong with body, or "". The names follow apply's rules,
// and each spec is decoded here, so a bad write is refused before any object is read.
func checkChangeSetWrite(body changeSetWrite) string {
	switch {
	case len(body.Writes) == 0:
		return "writes must name at least one object"
	case len(body.Writes) > core.MaxChangeSetWrites:
		return fmt.Sprintf("a change set holds at most %d writes, not %d", core.MaxChangeSetWrites, len(body.Writes))
	case !plainText(body.Title, maxChangeSetTitle):
		return fmt.Sprintf("title must be at most %d bytes of valid UTF-8, with no control characters", maxChangeSetTitle)
	}
	seen := map[string]bool{}
	for i, wr := range body.Writes {
		n := i + 1
		forms := 0
		for _, given := range []bool{wr.Spec != nil, wr.Patch != nil, wr.Delete} {
			if given {
				forms++
			}
		}
		key := string(wr.Kind) + " " + wr.Name
		switch {
		case !slices.Contains(core.AllKinds, wr.Kind):
			return fmt.Sprintf("write %d: unknown kind %q", n, wr.Kind)
		case !core.ValidObjectName(wr.Kind, wr.Name) && (wr.Kind == core.KindPrompt || wr.Kind == core.KindPromptLabels):
			return fmt.Sprintf("write %d: %s name %q must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', "+
				"each starting with a letter or digit, joined by '/', with no '..'", n, wr.Kind, wr.Name)
		case !core.ValidObjectName(wr.Kind, wr.Name):
			return fmt.Sprintf("write %d: %s name %q must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit",
				n, wr.Kind, wr.Name)
		case wr.Kind == core.KindSettings && wr.Name != "project":
			return fmt.Sprintf("write %d: the settings object is named project, not %q", n, wr.Name)
		case forms != 1:
			return fmt.Sprintf("write %d: give one of spec, patch or delete", n)
		case wr.Spec != nil && !bytes.HasPrefix(bytes.TrimSpace(wr.Spec), []byte("{")): // "spec": null too
			return fmt.Sprintf("write %d: spec must be a JSON object", n)
		case wr.Patch != nil && !bytes.HasPrefix(bytes.TrimSpace(wr.Patch), []byte("{")):
			return fmt.Sprintf("write %d: patch must be a JSON object", n)
		case seen[key]:
			return fmt.Sprintf("%s is written twice", key)
		}
		seen[key] = true
		if wr.Spec != nil {
			if _, err := core.DecodeSpec(wr.Kind, wr.Spec); err != nil {
				return fmt.Sprintf("%s: %v", key, err)
			}
		}
	}
	return ""
}

// getChangeSet answers one change set and its changes, in id order: GET /admin/v1/change-sets/{id}.
func (a *API) getChangeSet(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(r.PathValue("id"))
	if !ok {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "the change set id must be a positive number")
		return
	}
	set, changes, err := a.p.Store.GetChangeSet(r.Context(), principal(r).Project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err) // ErrNotFound: "change set N does not exist"
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Changes   []core.Change   `json:"changes"`
	}{set, changes})
}
