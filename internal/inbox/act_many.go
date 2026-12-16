// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bulkActions are the actions ActMany takes: each writes one registry object from an open item.
var bulkActions = []string{core.InboxActApplyPrice, core.InboxActFollowPrice, core.InboxActAddModel, core.InboxActApplyLimits}

// ActPick is one item and the action to carry out on it.
type ActPick struct{ ID, Action string }

// ActManyInput is many picks, with the audit fields of the one change set they write. Reason "" lets each action
// write a sentence of its own.
type ActManyInput struct {
	Project, Reason, Actor, ActorKind, OnBehalfOf string
	ActorRole                                     core.Role4Key
	DryRun                                        bool
	Picks                                         []ActPick
}

// ActManyResult is the items after their actions, in Picks order, the changes, and the set they make.
type ActManyResult struct {
	Items     []core.InboxItem // in Picks order
	Changes   []core.Change    // never nil
	ChangeSet *core.ChangeSet  // nil when fewer than two objects changed; ID 0 on a dry run
}

// ActMany carries out each pick's action as one change set: every pick is checked and its write planned first,
// then the writes land together through core.PutSet, all or none, and each item moves to the action's state with
// its own change. A pick whose action changes nothing moves with no change. Two picks that write one object refuse
// the whole request (core.ErrInvalid), naming both. It holds the project's inbox lock throughout, so it never calls
// Act. A dry run writes nothing and moves nothing: it answers the set and the items as they would be.
//
// Each planned write stays pinned to the version its action read, so a write that lands between the plan and the
// set refuses the whole set (version conflict).
func (s *Service) ActMany(ctx context.Context, in ActManyInput) (ActManyResult, error) {
	if len(in.Picks) == 0 || len(in.Picks) > maxDismiss {
		return ActManyResult{}, core.Errorf(core.ErrInvalid, "acts must list 1 to %d items", maxDismiss)
	}
	seen := make(map[string]bool, len(in.Picks))
	for _, p := range in.Picks {
		if p.ID == "" {
			return ActManyResult{}, core.Errorf(core.ErrInvalid, "acts must not hold an empty id")
		}
		if seen[p.ID] {
			return ActManyResult{}, core.Errorf(core.ErrInvalid, "acts lists %q twice", p.ID)
		}
		seen[p.ID] = true
		if !slices.Contains(bulkActions, p.Action) {
			return ActManyResult{}, core.Errorf(core.ErrInvalid, "action must be one of %s", strings.Join(bulkActions, ", "))
		}
	}
	unlock, err := s.lock(ctx, in.Project)
	if err != nil {
		return ActManyResult{}, err
	}
	defer unlock()

	type planned struct {
		it   core.InboxItem
		act  action
		one  ActInput
		done ActDone
		puts []core.PutObject
	}
	plans := make([]planned, 0, len(in.Picks))
	var puts []core.PutObject
	owner := map[string]string{} // "<kind> <name>" -> the item that writes it
	for _, p := range in.Picks {
		act := actions[p.Action]
		it, err := s.check(ctx, in.Project, p.ID, p.Action, act)
		if err != nil {
			return ActManyResult{}, err
		}
		var mine []core.PutObject
		one := ActInput{Project: in.Project, ID: p.ID, Action: p.Action, Reason: in.Reason, Actor: in.Actor, ActorKind: in.ActorKind,
			OnBehalfOf: in.OnBehalfOf, ActorRole: in.ActorRole, DryRun: in.DryRun, plan: &mine}
		done, err := act.do(ctx, s.d, it, one)
		if err != nil {
			return ActManyResult{}, err
		}
		for _, put := range mine {
			key := objectKey(put.Kind, put.Name)
			if other, ok := owner[key]; ok {
				return ActManyResult{}, core.Errorf(core.ErrInvalid, "inbox items %q and %q both change %s; tick one of them", other, p.ID, key)
			}
			owner[key] = p.ID
		}
		puts = append(puts, mine...)
		plans = append(plans, planned{it: it, act: act, one: one, done: done, puts: mine})
	}

	res := ActManyResult{Changes: []core.Change{}}
	if len(puts) > 0 {
		set, _, changes, err := core.PutSet(ctx, s.d.Store, core.ChangeSetInput{Title: fmt.Sprintf("Apply %d inbox items", len(in.Picks)),
			Note: in.Reason, Actor: in.Actor, ActorKind: in.ActorKind, OnBehalfOf: in.OnBehalfOf}, puts)
		if err != nil {
			return ActManyResult{}, err
		}
		res.ChangeSet = set
		if changes != nil {
			res.Changes = changes
		}
	}
	byObject := make(map[string]core.Change, len(res.Changes))
	for _, c := range res.Changes {
		byObject[objectKey(c.Kind, c.Name)] = c
	}
	if !in.DryRun {
		// The registry writes have landed: the moves that record them finish even when the caller has gone.
		ctx = context.WithoutCancel(ctx)
		defer s.Forget(in.Project)
	}
	res.Items = make([]core.InboxItem, 0, len(plans))
	for _, pl := range plans {
		done := pl.done
		done.Changes = nil
		for _, put := range pl.puts {
			if c, ok := byObject[objectKey(put.Kind, put.Name)]; ok {
				done.Changes = append(done.Changes, c)
			}
		}
		item, err := s.finish(ctx, pl.it, pl.act, done, pl.one)
		if err != nil {
			return ActManyResult{}, err
		}
		res.Items = append(res.Items, item)
	}
	return res, nil
}

// objectKey names a registry object in a sentence: "model small-1".
func objectKey(kind core.Kind, name string) string { return string(kind) + " " + name }
