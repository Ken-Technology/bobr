// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Moves a person asks for: a revert of a family's last move, and a move to a member the person names. Each is
// one audited write of the family's current with the caller as actor and the caller's reason. The role and lock
// checks are the API's: these methods trust their caller.

// MoveRequest is a manual move of family Family to To, a model of the project or a catalog identity.
type MoveRequest struct {
	Project, Family, To                  string
	Version                              int64 // the family version the handler read; 0: the version read here
	Reason, Actor, ActorKind, OnBehalfOf string
	ActorRole                            core.Role4Key // the caller's role, for the store's role checks on the family write
	DryRun                               bool
	Prober                               core.Prober // what gate 70 probes with; nil: no probe can pass
}

// MoveResult is the contract's FamilyMoveResult, the answer of both routes.
type MoveResult struct {
	Move      core.Move    `json:"move"`       // on a dry run the unsaved move, id 0
	Change    *core.Change `json:"change"`     // the family write (a dry run's unsaved change)
	Notice    *core.Notice `json:"notice"`     // null on a dry run
	WouldHold []string     `json:"would_hold"` // [] when none; always [] for a revert
	// Warnings are the store's advisory checks of the family write: a thinking_level for each setting the move
	// leaves asking for a level the new model lacks. The routes fill it, [] when none.
	Warnings []core.CheckResult `json:"warnings"`
}

// RevertRequest is a revert of family Family's last move.
type RevertRequest struct {
	Project, Family                      string
	Version                              int64 // the family version the handler read; 0: the version read here
	ExpectedMove                         int64 // the move the caller saw as the last one; 0: whichever is last
	Reason, Actor, ActorKind, OnBehalfOf string
	ActorRole                            core.Role4Key // the caller's role, for the store's role checks on the family write
	DryRun                               bool
}

// Revert sets the family's current back to the from_model of its newest move that is not reverted yet, marks
// that move reverted and sends a family.reverted notice. It never deletes the model it leaves. Gate 40 then keeps
// the planner from moving the family back to that identity by itself. With ExpectedMove set, another last move
// (a newer one landed, or that one is reverted already) is a conflict and changes nothing. A dry run writes nothing
// and sends nothing.
func (s *Service) Revert(ctx context.Context, req RevertRequest) (MoveResult, error) {
	obj, fam, err := s.manualFamily(ctx, req.Project, req.Family)
	if err != nil {
		return MoveResult{}, err
	}
	moves, err := s.store.ListMoves(ctx, req.Project, req.Family)
	if err != nil {
		return MoveResult{}, err
	}
	i := slices.IndexFunc(moves, func(m core.Move) bool { return m.Status == "moved" })
	if i < 0 {
		return MoveResult{}, core.Errorf(core.ErrConflict, "family %s has no move to revert", req.Family)
	}
	mv := moves[i]
	if req.ExpectedMove != 0 && mv.ID != req.ExpectedMove {
		return MoveResult{}, core.Errorf(core.ErrConflict, "family %s's last move to revert is move %d, not move %d; read its moves again",
			req.Family, mv.ID, req.ExpectedMove)
	}
	if fam.Current != mv.ToModel {
		return MoveResult{}, core.Errorf(core.ErrConflict, "family %s is on %s, not on %s that move %d set; write the family to change it",
			req.Family, fam.Current, mv.ToModel, mv.ID)
	}
	if _, err := s.manualCatalogOf(ctx, req.Project, mv.FromModel); errors.Is(err, core.ErrNotFound) {
		return MoveResult{}, core.Errorf(core.ErrConflict, "model %s no longer exists; write the family to change it", mv.FromModel)
	} else if err != nil {
		return MoveResult{}, err
	}

	fam.Current = mv.FromModel
	raw, err := json.Marshal(fam)
	if err != nil {
		return MoveResult{}, err
	}
	version := cmp.Or(req.Version, obj.Version)
	_, change, err := s.store.Put(ctx, core.PutObject{Project: req.Project, Kind: core.KindFamily, Name: req.Family, Spec: raw,
		Reason: req.Reason, Actor: req.Actor, ActorKind: req.ActorKind, ActorRole: req.ActorRole, OnBehalfOf: req.OnBehalfOf,
		ExpectedVersion: &version, DryRun: req.DryRun})
	if err != nil {
		return MoveResult{}, err
	}
	res := MoveResult{Move: mv, Change: change, WouldHold: []string{}}
	if req.DryRun {
		return res, nil
	}

	// The family is back: the refresh, the move row and the notice finish even when the caller has gone, and a
	// failed move row write is only logged, since the write it records has landed. The row is read again right
	// before its write, so a measure or an eval stored meanwhile is kept.
	ctx = context.WithoutCancel(ctx)
	if err := s.registry.Refresh(ctx, req.Project); err != nil {
		s.log.Warn("snapshot not refreshed after a revert", "project", req.Project, "family", req.Family, "err", err)
	}
	if moves, err = s.store.ListMoves(ctx, req.Project, req.Family); err != nil {
		s.log.Warn("move not read again after a revert; marked from the first read", "project", req.Project,
			"family", req.Family, "move", mv.ID, "err", err)
	} else if j := slices.IndexFunc(moves, func(m core.Move) bool { return m.ID == mv.ID }); j >= 0 {
		mv = moves[j]
	}
	mv.Status = "reverted"
	if err := s.store.UpdateMove(ctx, mv); err != nil {
		s.log.Warn("move not marked reverted after a revert", "project", req.Project, "family", req.Family, "move", mv.ID, "err", err)
	} else {
		res.Move = mv
	}
	data, err := json.Marshal(revertMessage{MoveID: mv.ID, Family: req.Family, FromModel: mv.ToModel, ToModel: mv.FromModel,
		Identity: mv.ToCatalog, Actor: req.Actor, Reason: req.Reason})
	if err != nil {
		s.log.Warn("family.reverted notice not sent", "project", req.Project, "family", req.Family, "move", mv.ID, "err", err)
		return res, nil
	}
	rr := &RunResult{}
	s.notify(ctx, rr, core.Notice{Project: req.Project, Type: "family.reverted", Subject: "family:" + req.Family, Data: data})
	if len(rr.Notices) > 0 {
		res.Notice = &rr.Notices[0]
	}
	return res, nil
}

// MoveTo moves the family to To now, as a person asks. Gates 20 to 50 do not stop it: each reason they would have
// held it for goes into WouldHold. Gate 10 (a preview or retired member), gate 55 (a vendor order the new model's
// route lacks, a family write the store refuses) and the gates from 60 (build the model, probe it) still refuse. The move is the planner's move: one family write, the move row with trigger person, the
// after-move hooks and the family.moved notice. A dry run writes nothing and sends nothing.
func (s *Service) MoveTo(ctx context.Context, req MoveRequest) (MoveResult, error) {
	obj, fam, err := s.manualFamily(ctx, req.Project, req.Family)
	if err != nil {
		return MoveResult{}, err
	}
	if req.To == "" {
		return MoveResult{}, core.Errorf(core.ErrInvalid, "to is required: a model name or a catalog identity")
	}
	m, err := s.manualTarget(ctx, req.Project, fam, req.To)
	if err != nil {
		return MoveResult{}, err
	}
	curID, err := s.manualCatalogOf(ctx, req.Project, fam.Current)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return MoveResult{}, err
	}
	if req.To == fam.Current || curID == m.ID {
		return MoveResult{}, core.Errorf(core.ErrConflict, "family %s is already on %s", req.Family, fam.Current)
	}

	// The plan reads the project's snapshot: load it now, so it shows what the handler read.
	if err := s.registry.Refresh(ctx, req.Project); err != nil {
		return MoveResult{}, err
	}
	p, err := s.loadPlan(ctx, req.Project, req.Family, RunOptions{DryRun: req.DryRun, Prober: req.Prober})
	switch {
	case errors.Is(err, errNoAnchor):
		return MoveResult{}, core.Errorf(core.ErrConflict,
			"family %s's current model %s has no catalog identity with a release date; write the family to change it", req.Family, fam.Current)
	case err != nil:
		return MoveResult{}, err
	}
	p.Version = cmp.Or(req.Version, obj.Version)
	p.Manual, p.DryRun, p.Trigger = true, req.DryRun, "person"
	p.Actor, p.ActorKind, p.ActorRole, p.OnBehalfOf, p.Reason = req.Actor, req.ActorKind, req.ActorRole, req.OnBehalfOf, req.Reason

	// With Manual set, a gate from 20 to 50 only adds to WouldHold: a refusal here is gate 10's or gate 55's.
	if v := s.selectMember(ctx, p, m); v.Kind != "pass" {
		return MoveResult{}, core.Errorf(core.ErrConflict, "%s", v.Reason)
	}
	have := manualModelFor(p.Snap, m.ID) // the model gate 60 moves to, "" when it has to build one
	if req.DryRun && have == "" {
		return MoveResult{}, core.Errorf(core.ErrConflict,
			"a dry run cannot show a move to %s before its model is built; run it without --dry-run", m.ID)
	}
	if !strings.Contains(req.To, "/") && have != req.To { // gate 60 would pick another model of the same identity
		return MoveResult{}, core.Errorf(core.ErrConflict,
			"models %s and %s both have catalog identity %s, and a move goes to %s, the first by name; write the family to move it to %s",
			have, req.To, m.ID, have, req.To)
	}
	if v := s.prepare(ctx, p, m); v.Kind != "pass" {
		reason := v.Reason
		if reason == "" {
			reason = fmt.Sprintf("the model for %s could not be written now; try again", m.ID)
		}
		return MoveResult{}, core.Errorf(core.ErrConflict, "%s; family %s stays on %s", reason, req.Family, p.From)
	}
	mv, change, n, err := s.move(ctx, p, m, nil)
	if err != nil {
		return MoveResult{}, err
	}
	res := MoveResult{Move: mv, Change: change, WouldHold: p.WouldHold}
	if res.WouldHold == nil {
		res.WouldHold = []string{}
	}
	if !req.DryRun && n.ID != 0 {
		res.Notice = &n
	}
	return res, nil
}

// manualFamily reads a family of the project and its spec.
func (s *Service) manualFamily(ctx context.Context, project, name string) (*core.Object, core.FamilySpec, error) {
	obj, err := s.store.GetObject(ctx, project, core.KindFamily, name)
	if errors.Is(err, core.ErrNotFound) {
		return nil, core.FamilySpec{}, core.Errorf(core.ErrNotFound, "family %s does not exist", name)
	}
	if err != nil {
		return nil, core.FamilySpec{}, err
	}
	var fam core.FamilySpec
	if err := json.Unmarshal(obj.Spec, &fam); err != nil {
		return nil, core.FamilySpec{}, fmt.Errorf("family %s does not decode: %w", name, err)
	}
	return obj, fam, nil
}

// manualCatalogOf is the catalog identity of a model of the project, "" when it has none. A model the project does
// not have is ErrNotFound.
func (s *Service) manualCatalogOf(ctx context.Context, project, model string) (string, error) {
	obj, err := s.store.GetObject(ctx, project, core.KindModel, model)
	if err != nil {
		return "", err
	}
	var spec struct {
		Catalog string `json:"catalog"`
	}
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return "", fmt.Errorf("model %s does not decode: %w", model, err)
	}
	return spec.Catalog, nil
}

// manualTarget is the member a manual move goes to: to itself when it has a "/", which must be in the catalog,
// else the catalog identity of the project's model to. Either must be a member of the family's catalog family.
// A to that cannot be an identity or a model name, a NUL byte say, is refused before the store reads it.
func (s *Service) manualTarget(ctx context.Context, project string, fam core.FamilySpec, to string) (core.CatalogModel, error) {
	id := to
	if strings.Contains(to, "/") {
		if !core.ValidIdentity(to) {
			return core.CatalogModel{}, core.Errorf(core.ErrInvalid, "%s is not in the catalog", to)
		}
		if _, err := s.store.GetCatalogModel(ctx, to); errors.Is(err, core.ErrNotFound) {
			return core.CatalogModel{}, core.Errorf(core.ErrInvalid, "%s is not in the catalog", to)
		} else if err != nil {
			return core.CatalogModel{}, err
		}
	} else {
		if !core.ValidName(to) {
			return core.CatalogModel{}, core.Errorf(core.ErrInvalid, "model %s does not exist", to)
		}
		catalog, err := s.manualCatalogOf(ctx, project, to)
		switch {
		case errors.Is(err, core.ErrNotFound):
			return core.CatalogModel{}, core.Errorf(core.ErrInvalid, "model %s does not exist", to)
		case err != nil:
			return core.CatalogModel{}, err
		case catalog == "":
			return core.CatalogModel{}, core.Errorf(core.ErrInvalid, "model %s has no catalog identity; a family moves only to a member of %s",
				to, fam.CatalogFamily)
		}
		id = catalog
	}
	members, err := s.store.FamilyMembers(ctx, fam.CatalogFamily)
	if err != nil {
		return core.CatalogModel{}, err
	}
	if i := slices.IndexFunc(members, func(m core.CatalogModel) bool { return m.ID == id }); i >= 0 {
		return members[i], nil
	}
	return core.CatalogModel{}, core.Errorf(core.ErrInvalid, "%s is not a member of %s", id, fam.CatalogFamily)
}

// manualModelFor is the model gate 60 uses for an identity: the first by name whose catalog is it, "" when none.
func manualModelFor(snap *core.Snapshot, identity string) string {
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		if snap.Models[name].Catalog == identity {
			return name
		}
	}
	return ""
}
