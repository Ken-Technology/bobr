// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// Family move and revert: a person moves a family now, or moves it back from its last move. Each needs the change
// role, or admin on a locked family, and a reason, and is one audited write of the family with the caller as actor,
// whose answer lists the store's warnings.

// moveFamily answers POST /admin/v1/families/{name}/move with {"to": "<model or identity>"}.
func (a *API) moveFamily(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	in, obj, ok := a.manualFamilyWrite(w, r)
	if !ok {
		return
	}
	var body struct {
		To string `json:"to"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	// The store's warnings of the family write (a setting left asking for a level the new model lacks) go in the answer.
	var warnings []core.CheckResult
	res, err := cat.MoveTo(ab.CollectWarnings(r.Context(), &warnings), modelcat.MoveRequest{Project: in.Project, Family: in.Name, To: body.To,
		Version: obj.Version, Reason: in.Reason, Actor: in.Actor, ActorKind: in.ActorKind, ActorRole: in.ActorRole, OnBehalfOf: in.OnBehalfOf,
		DryRun: in.DryRun, Prober: a})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	res.Warnings = append([]core.CheckResult{}, warnings...)
	writeJSON(w, http.StatusOK, res)
}

// revertFamily answers POST /admin/v1/families/{name}/revert. Its body is empty, {}, or {"expected_move": <id>}:
// the move the caller saw as the family's last, so that another last move answers conflict and changes nothing.
func (a *API) revertFamily(w http.ResponseWriter, r *http.Request) {
	cat := a.catalogService(w, r)
	if cat == nil {
		return
	}
	in, obj, ok := a.manualFamilyWrite(w, r)
	if !ok {
		return
	}
	var req struct {
		ExpectedMove *int64 `json:"expected_move"`
	}
	const limit = 4 << 10
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil && len(bytes.TrimSpace(body)) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(body))
		err = readJSON(w, r, limit, &req)
	}
	var expected int64 // 0: whichever move is last
	if err == nil && req.ExpectedMove != nil {
		if expected = *req.ExpectedMove; expected < 1 {
			err = fmt.Errorf("expected_move must be a move id, 1 or more, not %d", expected)
		}
	}
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", `revert takes no body, {} or {"expected_move": <move id>}: `+err.Error())
		return
	}
	var warnings []core.CheckResult
	res, err := cat.Revert(ab.CollectWarnings(r.Context(), &warnings), modelcat.RevertRequest{Project: in.Project, Family: in.Name,
		Version: obj.Version, ExpectedMove: expected, Reason: in.Reason, Actor: in.Actor, ActorKind: in.ActorKind, ActorRole: in.ActorRole,
		OnBehalfOf: in.OnBehalfOf, DryRun: in.DryRun})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	res.Warnings = append([]core.CheckResult{}, warnings...)
	writeJSON(w, http.StatusOK, res)
}

// manualFamilyWrite reads what a move and a revert share: the audit headers, the family as stored, and the lock
// check the object routes make for a family write. A move or a revert writes only current, so locked is the same
// before and after and the stored spec decides. It answers the error itself and returns false on a bad request.
func (a *API) manualFamilyWrite(w http.ResponseWriter, r *http.Request) (core.PutObject, *core.Object, bool) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return core.PutObject{}, nil, false
	}
	p := principal(r)
	in := core.PutObject{Project: p.Project, Kind: core.KindFamily, Name: r.PathValue("name"), Reason: reason,
		Actor: p.Name, ActorKind: p.Kind, ActorRole: p.Role, OnBehalfOf: onBehalfOf, DryRun: dryRun}
	obj, err := a.p.Store.GetObject(r.Context(), in.Project, core.KindFamily, in.Name)
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "family "+in.Name+" does not exist")
		return core.PutObject{}, nil, false
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return core.PutObject{}, nil, false
	}
	in.Spec = obj.Spec
	if _, ok := a.checkAdmin(w, r, in); !ok {
		return core.PutObject{}, nil, false
	}
	return in, obj, true
}
