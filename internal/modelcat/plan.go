// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The planner: after every catalog run, for each family that follows, it picks a candidate from the catalog
// family by the gates, builds a model for it when the project has none, and moves the family. Gates, passes and
// after-move hooks register from their own files with init(), so a later step adds to the lists below without
// editing this file.

// famPlan is one family's planning state: what the gates read, and what they leave for the move.
type famPlan struct {
	Project   string
	Name      string // the family object's name
	Family    core.FamilySpec
	Version   int64          // the family object's version as read; the move expects it
	Snap      *core.Snapshot // the project's snapshot; gate 60 replaces it after it writes a model
	From      string         // the current model's name
	FromSpec  core.ModelSpec
	Anchor    core.CatalogModel         // the current model's identity
	Members   []core.CatalogModel       // the catalog family's members, oldest release first
	Listed    map[string][]core.Listing // the project's matched listings that are not gone, by identity
	Moves     []core.Move               // the family's moves, newest first
	Opts      RunOptions
	Manual    bool // a move a person asked for: a gate from 20 to 50 that fails adds its reason to WouldHold and passes
	DryRun    bool // the model and family writes are dry runs; no refresh, hook, move row or notice
	WouldHold []string

	// Who writes the move. The planner's: actor catalog, kind system, no role, trigger catalog, reason from followReason.
	Actor, ActorKind, OnBehalfOf, Reason, Trigger string
	ActorRole                                     core.Role4Key // a person's move: the caller's role

	// Set for the candidate: Served and NotYet by gate 30's served(), To and ToSpec by gate 60.
	Served []core.VendorSince
	NotYet []string
	To     string
	ToSpec core.ModelSpec

	capabilityP99 *capabilityPercentile // gate 50's read of the ledger, once per plan
}

// verdict is a gate's answer for one member.
type verdict struct {
	Kind   string // pass, skip, wait, hold, tie or later
	Reason string // one plain sentence, such as "no vendor in swift-2's route serves it"
}

var passVerdict = verdict{Kind: "pass"}

// gateFrom is the first order of the gates that run on the chosen candidate only and may write.
const gateFrom = 60

type gate struct {
	order int
	name  string
	check func(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) verdict
}

type planPass struct {
	order int
	name  string
	f     func(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error
}

type afterMoveHook struct {
	order int
	name  string
	f     func(ctx context.Context, s *Service, ms *moveState) error
}

// gates, passes and afterMoves are the registered steps, each by order.
var (
	gates      []gate
	passes     []planPass
	afterMoves []afterMoveHook
)

// register adds a step to a list kept sorted by order. A second step with one name or one order panics.
func register[T any](list []T, what string, order int, name string, item T, key func(T) (int, string)) []T {
	for _, it := range list {
		if o, n := key(it); o == order || n == name {
			panic(fmt.Sprintf("modelcat: %s %d %s: a %s with this order or name is registered already", what, order, name, what))
		}
	}
	list = append(list, item)
	slices.SortStableFunc(list, func(a, b T) int {
		oa, _ := key(a)
		ob, _ := key(b)
		return oa - ob
	})
	return list
}

// registerGate adds a gate. Gates run by order. A gate below 60 chooses: it runs on every member newer than
// the current one and has no side effect. A gate from 60 runs on the chosen candidate only and may write.
func registerGate(order int, name string, check func(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) verdict) {
	gates = register(gates, "gate", order, name, gate{order, name, check}, func(g gate) (int, string) { return g.order, g.name })
}

// registerPass adds a pass, run by order for each project after each run, before the families are planned.
// A pass that writes refreshes the project's snapshot itself.
func registerPass(order int, name string, f func(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error) {
	passes = register(passes, "pass", order, name, planPass{order, name, f}, func(p planPass) (int, string) { return p.order, p.name })
}

// moveState is what an after-move hook reads and adds to. Move is stored (its ID is set); a hook that adds
// eval runs appends to Move.Evals and Msg.Evals.
type moveState struct {
	Plan *famPlan
	Move *core.Move
	Msg  *core.MoveMessage
}

// registerAfterMove adds a hook, run by order after the move row is stored and before the notice is sent.
func registerAfterMove(order int, name string, f func(ctx context.Context, s *Service, ms *moveState) error) {
	afterMoves = register(afterMoves, "after-move hook", order, name, afterMoveHook{order, name, f},
		func(h afterMoveHook) (int, string) { return h.order, h.name })
}

var errNoAnchor = errors.New("the family's current model has no catalog identity with a release date")

func init() {
	// Order 10, so later after-run steps (a review summary) see what the planner opened.
	registerAfterRun(10, "plan", func(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error {
		return s.plan(ctx, project, rr, opts)
	})
}

// plan runs the passes for one project, then plans each family that follows, by name. An error on one family
// is logged, and the next family goes on.
func (s *Service) plan(ctx context.Context, project string, rr *RunResult, opts RunOptions) error {
	if err := s.registry.Refresh(ctx, project); err != nil {
		return err
	}
	for _, ps := range passes {
		err := ps.f(ctx, s, project, rr, opts)
		switch {
		case err == nil:
		case errors.Is(err, store.ErrNotBuilt):
			s.log.Debug("catalog pass skipped: not built yet", "pass", ps.name, "project", project, "err", err)
		default:
			s.log.Warn("catalog pass failed", "pass", ps.name, "project", project, "err", err)
		}
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(snap.Families)) {
		if snap.Families[name].Follow != "latest" {
			continue
		}
		p, err := s.loadPlan(ctx, project, name, opts)
		if err == nil {
			err = s.planFamily(ctx, p, rr)
		}
		switch {
		case err == nil:
		case errors.Is(err, errNoAnchor):
			s.log.Debug("family not planned: "+err.Error(), "project", project, "family", name)
		case errors.Is(err, core.ErrVersionConflict):
			s.log.Debug(fmt.Sprintf("family %s changed while planning; next run", name), "project", project, "family", name, "err", err)
		case errors.Is(err, store.ErrNotBuilt):
			s.log.Debug("family not planned: a store method is not built yet", "project", project, "family", name, "err", err)
		default:
			s.log.Warn("family not planned", "project", project, "family", name, "err", err)
		}
	}
	return nil
}

// loadPlan reads one family's planning state from the project's snapshot and the catalog, as the planner's: actor
// catalog, kind system, trigger catalog. A family the project does not have is ErrNotFound. When the current
// model has no catalog identity with a release date, it answers errNoAnchor with the plan so far: the family,
// its current model and its moves.
func (s *Service) loadPlan(ctx context.Context, project, name string, opts RunOptions) (*famPlan, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	fam, ok := snap.Families[name]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "family %s does not exist", name)
	}
	from, ok := snap.Models[fam.Current]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "family %s names model %s, which does not exist", name, fam.Current)
	}
	p := &famPlan{Project: project, Name: name, Family: fam, Version: snap.FamilyVersion[name], Snap: snap, From: fam.Current,
		FromSpec: from, Opts: opts, Actor: "catalog", ActorKind: "system", Trigger: "catalog"}
	if p.Moves, err = s.store.ListMoves(ctx, project, name); err != nil {
		return nil, err
	}
	if from.Catalog == "" {
		return p, errNoAnchor
	}
	anchor, err := s.store.GetCatalogModel(ctx, from.Catalog)
	switch {
	case errors.Is(err, core.ErrNotFound) && !errors.Is(err, store.ErrNotBuilt):
		return p, errNoAnchor
	case err != nil:
		return nil, err
	case anchor.ReleaseDate == "":
		return p, errNoAnchor
	}
	p.Anchor = anchor
	if p.Members, err = s.store.FamilyMembers(ctx, fam.CatalogFamily); err != nil {
		return nil, err
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return nil, err
	}
	p.Listed = map[string][]core.Listing{}
	for _, l := range listings {
		if l.ModelID != "" && l.GoneSince.IsZero() {
			p.Listed[l.ModelID] = append(p.Listed[l.ModelID], l)
		}
	}
	return p, nil
}

// selectMember runs the gates below 60 by order; the first verdict that is not pass is the answer. In a manual
// move, a gate from 20 to 50 that does not pass adds its reason to WouldHold, and the next gate runs; a later (a gate
// that could not decide) is still the answer.
func (s *Service) selectMember(ctx context.Context, p *famPlan, m core.CatalogModel) verdict {
	for _, g := range gates {
		if g.order >= gateFrom {
			break
		}
		v := g.check(ctx, s, p, m)
		if v.Kind == "pass" {
			continue
		}
		if p.Manual && v.Kind != "later" && g.order >= 20 && g.order <= 50 {
			p.WouldHold = append(p.WouldHold, v.Reason)
			continue
		}
		return v
	}
	return passVerdict
}

// prepare runs the gates from 60 by order on the chosen candidate; the first verdict that is not pass is the answer.
func (s *Service) prepare(ctx context.Context, p *famPlan, m core.CatalogModel) verdict {
	for _, g := range gates {
		if g.order < gateFrom {
			continue
		}
		if v := g.check(ctx, s, p, m); v.Kind != "pass" {
			return v
		}
	}
	return passVerdict
}

// planFamily walks the members from the newest release down to the anchor's release date and picks the newest
// that passes the selection gates. Each newer member that waits, is held or ties on the anchor's date is said
// once; two members that pass with one release date are a tie, and the family moves to neither. A member a gate
// could not decide on (later) leaves the family until the next run, so an older member never wins in its place.
// The candidate then goes through the gates from 60, and moves when they pass.
func (s *Service) planFamily(ctx context.Context, p *famPlan, rr *RunResult) error {
	var cand *core.CatalogModel
	var candServed []core.VendorSince
	var candNotYet []string
	for i := len(p.Members) - 1; i >= 0; i-- {
		m := p.Members[i]
		if m.ID == p.Anchor.ID {
			continue
		}
		if m.ReleaseDate != "" && m.ReleaseDate < p.Anchor.ReleaseDate {
			break
		}
		if cand != nil && m.ReleaseDate != cand.ReleaseDate {
			break
		}
		v := s.selectMember(ctx, p, m)
		if v.Kind == "later" {
			return nil
		}
		if cand != nil {
			// A member released the same day as the candidate: a second one that passes is a tie, never a guess.
			if v.Kind == "pass" {
				s.holdOrWait(ctx, p, *cand, verdict{Kind: "tie", Reason: fmt.Sprintf("%s and %s have the same release date, %s",
					cand.ID, m.ID, cand.ReleaseDate)}, rr)
				return nil
			}
			continue
		}
		switch v.Kind {
		case "pass":
			cand = &m
			candServed, candNotYet = p.Served, p.NotYet
		case "wait", "hold", "tie":
			s.holdOrWait(ctx, p, m, v, rr)
		}
	}
	if cand == nil {
		return nil
	}
	p.Served, p.NotYet = candServed, candNotYet
	v := s.prepare(ctx, p, *cand)
	switch v.Kind {
	case "pass":
		_, _, _, err := s.move(ctx, p, *cand, rr)
		return err
	case "later":
		return nil
	default:
		s.holdOrWait(ctx, p, *cand, v, rr)
		return nil
	}
}

// holdOrWait says a verdict once: a wait sends one family.waiting notice; a hold opens one hold review item and
// sends one family.held notice; a tie opens one tie review item. Each notice goes into rr when it is not nil. An
// error is logged, and the planner goes on. A dry run says nothing.
func (s *Service) holdOrWait(ctx context.Context, p *famPlan, m core.CatalogModel, v verdict, rr *RunResult) {
	if p.DryRun {
		return
	}
	if rr == nil {
		rr = &RunResult{}
	}
	subject := "family:" + p.Name + ":" + m.ID
	details := map[string]string{"family": p.Name, "current": p.From, "model": m.ID, "reason": v.Reason}
	switch v.Kind {
	case "wait":
		s.noticeOnce(ctx, p, rr, "family.waiting", subject, details)
	case "hold":
		s.openReview(ctx, p, "hold", subject, details)
		s.noticeOnce(ctx, p, rr, "family.held", subject, details)
	case "tie":
		details["release_date"] = m.ReleaseDate
		s.openReview(ctx, p, "tie", subject, details)
	}
}

// noticeOnce sends a notice of that type and subject unless the project has one. Two planners of one project
// (a server source's run and a vendors run) can run at once: the one that holds the notice's lock sends it.
func (s *Service) noticeOnce(ctx context.Context, p *famPlan, rr *RunResult, typ, subject string, data map[string]string) {
	unlock, ok, err := s.store.TryLock(ctx, "catalog.notice:"+p.Project+":"+typ+":"+subject)
	if err != nil {
		s.log.Warn("family notice not sent", "project", p.Project, "family", p.Name, "type", typ, "subject", subject, "err", err)
		return
	}
	if !ok {
		return // another planner is sending it now
	}
	defer unlock()
	had, err := s.store.HasNotice(ctx, p.Project, typ, subject)
	if err != nil {
		s.log.Warn("family notice not sent", "project", p.Project, "family", p.Name, "type", typ, "subject", subject, "err", err)
		return
	}
	if had {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		s.log.Warn("family notice not sent", "project", p.Project, "family", p.Name, "type", typ, "err", err)
		return
	}
	s.notify(ctx, rr, core.Notice{Project: p.Project, Type: typ, Subject: subject, Data: raw})
}

// openReview opens a review item of the project, unless an open one with that kind and subject exists.
func (s *Service) openReview(ctx context.Context, p *famPlan, kind, subject string, details map[string]string) {
	raw, err := json.Marshal(details)
	if err == nil {
		_, _, err = s.store.AddReview(ctx, core.ReviewItem{Project: p.Project, Kind: kind, Subject: subject, Details: raw,
			OpenedAt: s.clock.Now()})
	}
	if err != nil {
		s.log.Warn("family review item not opened", "project", p.Project, "family", p.Name, "kind", kind, "subject", subject, "err", err)
	}
}

// firstListings is each vendor's first listing of a list, by vendor.
func firstListings(listings []core.Listing) map[string]core.Listing {
	out := map[string]core.Listing{}
	for _, l := range listings {
		if _, ok := out[l.Vendor]; !ok {
			out[l.Vendor] = l
		}
	}
	return out
}

// served splits the distinct vendors of the current model's route, in route order, into those that list the
// identity, with the time they first listed it, and those that do not yet.
func served(p *famPlan, identity string) (by []core.VendorSince, notYet []string) {
	listed := firstListings(p.Listed[identity])
	seen := map[string]bool{}
	for _, tier := range p.FromSpec.Route {
		for _, rv := range tier.Vendors {
			if seen[rv.Vendor] {
				continue
			}
			seen[rv.Vendor] = true
			if l, ok := listed[rv.Vendor]; ok {
				by = append(by, core.VendorSince{Vendor: rv.Vendor, Since: l.FirstSeen})
			} else {
				notYet = append(notYet, rv.Vendor)
			}
		}
	}
	return by, notYet
}

// familyUsers sorts the operations that run a family. Each settings chain an operation runs (its own block when
// it has no variants, else each variant's block, then the operation's, the group's and the project defaults,
// nearest first) gives the nearest model set. An operation one of whose chains gives the family's name follows
// it (moved). Otherwise the first chain whose model belongs to the family (its family is the family's name, or
// its catalog identity is one of members) pins it: pinned[operation] is that model. Overrides are not counted.
func familyUsers(snap *core.Snapshot, family string, members map[string]bool) (moved []string, pinned map[string]string) {
	moved, pinned = []string{}, map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(snap.Operations)) {
		op := snap.Operations[name]
		group := snap.Groups[op.Group].Settings
		var chains [][]core.Settings
		if len(op.Variants) == 0 {
			chains = append(chains, []core.Settings{op.Settings, group, snap.Settings.Defaults})
		}
		for _, v := range op.Variants {
			chains = append(chains, []core.Settings{v.Settings, op.Settings, group, snap.Settings.Defaults})
		}
		var models []string
		for _, chain := range chains {
			for _, set := range chain {
				if set.Model != "" {
					models = append(models, set.Model)
					break
				}
			}
		}
		if slices.Contains(models, family) {
			moved = append(moved, name)
			continue
		}
		for _, model := range models {
			if spec, ok := snap.Models[model]; ok && (spec.Family == family || members[spec.Catalog]) {
				pinned[name] = model
				break
			}
		}
	}
	return moved, pinned
}
