// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The experiment lifecycle routes: stop and conclude. Both write through writeExperimentPuts, as start does:
// the admin rule on each put, one transaction marked as a state change, and a refresh after a real write.

// stopExperiment answers POST /admin/v1/experiments/{name}/stop: stops a running experiment. The operation's
// weights stay as they are.
func (a *API) stopExperiment(w http.ResponseWriter, r *http.Request) {
	p, name := principal(r), r.PathValue("name")
	base, ok := auditedPut(w, r)
	if !ok {
		return
	}
	obj, stored, ok := a.readExperiment(w, r, p.Project, name)
	if !ok {
		return
	}
	if st := stored.WithDefaults().State; st != core.ExperimentRunning {
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", fmt.Sprintf("%s: experiment %s is %s, not running", st, name, st))
		return
	}
	put, err := ab.WithFields(base, core.KindExperiment, name, obj, map[string]any{
		"state":      core.ExperimentStopped,
		"ended_at":   a.p.Clock.Now().UTC(),
		"end_reason": stoppedBy(p.Name),
	})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.writeExperimentPuts(w, r, []core.PutObject{put})
}

// stoppedBy is the end_reason of a stop by who: "stopped by <who>", cut at a rune boundary to the 256 bytes
// end_reason holds, since a signed-in user's email can be longer.
func stoppedBy(who string) string {
	s, n := "stopped by "+who, 256
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// concludeExperiment answers POST /admin/v1/experiments/{name}/conclude: ships one variant at 100 and every
// other at 0, and marks the experiment concluded, in one write. A running experiment ends now; a stopped one
// keeps the end its stop wrote.
func (a *API) concludeExperiment(w http.ResponseWriter, r *http.Request) {
	ctx, project, name := r.Context(), principal(r).Project, r.PathValue("name")
	base, ok := auditedPut(w, r)
	if !ok {
		return
	}
	var body struct {
		Ship string `json:"ship"`
	}
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Ship == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "ship is required")
		return
	}
	expObj, stored, ok := a.readExperiment(w, r, project, name)
	if !ok {
		return
	}
	spec := stored.WithDefaults()
	switch spec.State {
	case core.ExperimentDraft:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict", fmt.Sprintf("draft: experiment %s has not started", name))
		return
	case core.ExperimentConcluded:
		writeError(w, FormatAdmin, http.StatusConflict, "conflict",
			fmt.Sprintf("concluded: experiment %s is already concluded; create a new one", name))
		return
	}

	opObj, err := a.p.Store.GetObject(ctx, project, core.KindOperation, spec.Operation)
	if errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("operation %s does not exist", spec.Operation))
		return
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	decoded, err := core.DecodeSpec(core.KindOperation, opObj.Spec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin,
			core.Errorf(core.ErrUnreadable, "operation %s is stored in a form this server cannot read", spec.Operation))
		return
	}
	op := decoded.(*core.OperationSpec)
	weights := map[string]int{body.Ship: 100}
	for _, v := range op.Variants {
		if v.Name != body.Ship {
			weights[v.Name] = 0
		}
	}
	variants, changed, err := withWeights(spec.Operation, op.Variants, weights)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}

	var puts []core.PutObject
	if changed {
		put, err := ab.WithFields(base, core.KindOperation, spec.Operation, opObj, map[string]any{"variants": variants})
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		puts = append(puts, put)
	}
	set := map[string]any{"state": core.ExperimentConcluded, "shipped": body.Ship}
	if spec.State == core.ExperimentRunning {
		set["ended_at"], set["end_reason"] = a.p.Clock.Now().UTC(), "concluded"
	}
	put, err := ab.WithFields(base, core.KindExperiment, name, expObj, set)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.writeExperimentPuts(w, r, append(puts, put))
}

// auditedPut reads the audit headers and the dry run into a PutObject with no kind or name yet. It answers a bad
// request itself and returns false.
func auditedPut(w http.ResponseWriter, r *http.Request) (core.PutObject, bool) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return core.PutObject{}, false
	}
	p := principal(r)
	return core.PutObject{Project: p.Project, Reason: reason, Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf,
		DryRun: dryRun}, true
}
