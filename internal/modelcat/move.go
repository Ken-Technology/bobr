// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The move: one audited write of the family's current, a family_moves row, the after-move hooks and one
// family.moved notice. The family's open hold and probe items about the identity it moved to close.

// move writes the family's current as p.To, expecting the version the plan read, then refreshes the project's
// snapshot, closes the hold and probe items about m, stores the move row, runs the after-move hooks and sends the family.moved notice, and adds the move
// and the notice to rr when it is not nil. An error from the family write is returned as it is (the caller tells a
// version conflict apart). A dry run writes nothing and returns the unsaved move and the change.
func (s *Service) move(ctx context.Context, p *famPlan, m core.CatalogModel, rr *RunResult) (core.Move, *core.Change, core.Notice, error) {
	est, err := s.Estimator.Estimate(ctx, core.EstimateQuery{Project: p.Project, From: p.From, To: p.To, FromSpec: &p.FromSpec,
		ToSpec: &p.ToSpec, Family: p.Name})
	if err != nil {
		s.log.Warn("move estimate failed", "project", p.Project, "family", p.Name, "err", err)
		est = core.Estimate{From: p.From, To: p.To, Unknown: "monthly change unknown"}
	}

	fam := p.Family
	fam.Current = p.To
	raw, err := json.Marshal(fam)
	if err != nil {
		return core.Move{}, nil, core.Notice{}, err
	}
	reason := p.Reason // a person's move keeps the note they gave, "" when none
	if reason == "" && !p.Manual {
		reason = followReason(m.ID, p.Served)
	}
	version := p.Version
	_, change, err := s.store.Put(ctx, core.PutObject{Project: p.Project, Kind: core.KindFamily, Name: p.Name, Spec: raw,
		Reason: reason, Actor: p.Actor, ActorKind: p.ActorKind, ActorRole: p.ActorRole, OnBehalfOf: p.OnBehalfOf, ExpectedVersion: &version,
		DryRun: p.DryRun})
	if err != nil {
		return core.Move{}, nil, core.Notice{}, err
	}
	// The family has moved: the refresh, the move row, the hooks and the notice finish even when the caller has gone.
	ctx = context.WithoutCancel(ctx)
	mv := core.Move{Project: p.Project, Family: p.Name, ChangeID: change.ID, FromModel: p.From, ToModel: p.To, ToCatalog: m.ID,
		Trigger: p.Trigger, TemplateRoute: slices.Clone(p.FromSpec.Route), Predicted: est, Evals: []core.CompareResult{},
		Status: "moved", CreatedAt: s.clock.Now()}
	if mv.TemplateRoute == nil {
		mv.TemplateRoute = []core.Tier{}
	}
	if p.DryRun {
		return mv, change, core.Notice{}, nil
	}

	before := p.Snap // the snapshot before the move: who followed the family, and who pinned one of its models
	if err := s.registry.Refresh(ctx, p.Project); err != nil {
		s.log.Warn("snapshot not refreshed after a move", "project", p.Project, "family", p.Name, "err", err)
	}
	s.closeHeld(ctx, p, m.ID)
	stored, err := s.store.AddMove(ctx, mv)
	if err != nil {
		return mv, change, core.Notice{}, err
	}

	members := make(map[string]bool, len(p.Members))
	for _, mm := range p.Members {
		members[mm.ID] = true
	}
	msg := core.MoveMessage{MoveID: stored.ID, Family: p.Name, From: p.From, To: p.To, Identity: m.ID, Released: m.ReleaseDate,
		Trigger: p.Trigger, ServedBy: slices.Clone(p.Served), NotYet: slices.Clone(p.NotYet), Prices: []core.PriceLine{}, Predicted: est}
	if msg.ServedBy == nil {
		msg.ServedBy = []core.VendorSince{}
	}
	for _, v := range p.Served {
		if _, ok := routeVendor(p.ToSpec, v.Vendor); !ok {
			continue
		}
		msg.Prices = append(msg.Prices, core.PriceLine{Vendor: v.Vendor, Old: vendorPrice(p.FromSpec, v.Vendor),
			New: vendorPrice(p.ToSpec, v.Vendor), Unknown: carried(p.ToSpec, v.Vendor)})
	}
	msg.Moved, msg.Pinned = familyUsers(before, p.Name, members)

	ms := &moveState{Plan: p, Move: &stored, Msg: &msg}
	evals := len(stored.Evals)
	for _, h := range afterMoves {
		if err := h.f(ctx, s, ms); err != nil {
			s.log.Warn("after-move hook failed", "hook", h.name, "project", p.Project, "family", p.Name, "move", stored.ID, "err", err)
		}
	}
	if len(stored.Evals) != evals {
		if err := s.store.UpdateMove(ctx, stored); err != nil {
			s.log.Warn("move evals not stored", "project", p.Project, "family", p.Name, "move", stored.ID, "err", err)
		}
	}

	if rr == nil {
		rr = &RunResult{}
	}
	rr.Moves = append(rr.Moves, stored)
	var notice core.Notice
	if data, err := json.Marshal(msg); err != nil {
		s.log.Warn("family.moved notice not sent", "project", p.Project, "family", p.Name, "move", stored.ID, "err", err)
	} else {
		n := len(rr.Notices)
		s.notify(ctx, rr, core.Notice{Project: p.Project, Type: "family.moved", Subject: "family:" + p.Name, Data: data})
		if len(rr.Notices) > n {
			notice = rr.Notices[len(rr.Notices)-1]
		}
	}
	return stored, change, notice, nil
}

// heldKinds are the review items about one candidate of a family that a move to it ends: a hold, and a probe
// that failed three times.
var heldKinds = []string{"hold", "probe"}

// closeHeld closes the family's open hold and probe items about the identity it moved to, with status closed and
// by catalog: they no longer apply. An error is logged, and the move goes on.
func (s *Service) closeHeld(ctx context.Context, p *famPlan, identity string) {
	subject := "family:" + p.Name + ":" + identity
	reason := "family " + p.Name + " moved to " + identity
	for _, kind := range heldKinds {
		items, err := s.store.ListReview(ctx, core.ReviewQuery{Project: p.Project, Kind: kind})
		if err != nil {
			s.log.Warn("review items not closed after a move", "project", p.Project, "family", p.Name, "kind", kind, "err", err)
			continue
		}
		for _, it := range items {
			if it.Project != p.Project || it.Subject != subject {
				continue
			}
			_, err := s.store.ResolveReview(ctx, p.Project, it.ID, "closed", "catalog", reason, s.clock.Now())
			if err != nil && !errors.Is(err, core.ErrConflict) { // a conflict: someone resolved it first
				s.log.Warn("review item not closed after a move", "project", p.Project, "family", p.Name, "item", it.ID, "err", err)
			}
		}
	}
}

// carried reports whether any entry of the vendor in the spec's route bills at a carried price: its own, or the
// model's when it has none. A flex, batch or service-tier entry after the vendor's first can carry one.
func carried(spec core.ModelSpec, vendor string) bool {
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor && (rv.Price == nil && spec.Price.Source == "carried" || rv.Price != nil && rv.Price.Source == "carried") {
				return true
			}
		}
	}
	return false
}

// followReason is the reason of a move the planner writes: "follow latest: acme/swift-3 served by fake-a since
// 2026-11-23 14:05 UTC", one "<vendor> since <time>" per vendor, joined with ", ".
func followReason(identity string, by []core.VendorSince) string {
	parts := make([]string, 0, len(by))
	for _, v := range by {
		parts = append(parts, v.Vendor+" since "+v.Since.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if len(parts) == 0 {
		return "follow latest: " + identity
	}
	return "follow latest: " + identity + " served by " + strings.Join(parts, ", ")
}
