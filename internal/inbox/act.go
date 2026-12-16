// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ActInput is one action on one item, with the audit fields of the write it makes. Reason "" lets the action
// write a sentence of its own.
type ActInput struct {
	Project, ID, Action, Reason, Actor, ActorKind, OnBehalfOf string
	ActorRole                                                 core.Role4Key
	DryRun                                                    bool

	// plan, when set, collects the action's registry write instead of making it: write appends the finished put
	// (audit fields, pinned version, role checked) and answers no change. ActMany writes them all as one set.
	plan *[]core.PutObject
}

// ActResult is the item after the action, and the changes the action wrote.
type ActResult struct {
	Item    core.InboxItem
	Changes []core.Change // never nil
}

// ActDone is what an action wrote; Act then moves the item to the action's state with these change ids (and
// new_model).
type ActDone struct {
	Changes        []core.Change
	NewModel       string
	PriceConfirmed *bool    // set by add_model: copied onto the answered item
	Also           []string // other stored items that move to the action's state with this one, keeping their change ids
}

// ActionFunc carries out one action on it. It must honor in.DryRun: write nothing, answer what it would write.
type ActionFunc func(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error)

type action struct {
	from []string
	to   string
	do   ActionFunc
}

var actions = map[string]action{}

// addAction registers an action from init(): the states it takes an item from and the state it moves it to.
// Act refuses (core.ErrConflict) an action the item does not list or an item in another state.
func addAction(name string, from []string, to string, do ActionFunc) {
	actions[name] = action{from: from, to: to, do: do}
}

// Act carries out in.Action on item in.ID, then moves the item to the action's state with the change ids it wrote:
// a stored row moves; a derived item is stored in that state, a frozen copy. The stored items the action names in
// ActDone.Also move to the same state too, keeping their change ids. A dry run writes nothing and moves nothing: it
// answers the item as it would be.
//
// Act holds the project's inbox lock from its read to its last move, so no other inbox write moves the item in
// between, and the catalog leaves its stale price items alone meanwhile. The action writes the registry before the
// item moves.
func (s *Service) Act(ctx context.Context, in ActInput) (ActResult, error) {
	act, ok := actions[in.Action]
	if !ok {
		names := make([]string, 0, len(actions))
		for name := range actions {
			names = append(names, name)
		}
		sort.Strings(names)
		return ActResult{}, core.Errorf(core.ErrInvalid, "action must be one of %s", strings.Join(names, ", "))
	}
	unlock, err := s.lock(ctx, in.Project)
	if err != nil {
		return ActResult{}, err
	}
	defer unlock()
	it, err := s.check(ctx, in.Project, in.ID, in.Action, act)
	if err != nil {
		return ActResult{}, err
	}
	done, err := act.do(ctx, s.d, it, in)
	if err != nil {
		return ActResult{}, err
	}
	if !in.DryRun {
		// The registry write has landed: the moves that record it finish even when the caller has gone.
		ctx = context.WithoutCancel(ctx)
		defer s.Forget(in.Project)
	}
	item, err := s.finish(ctx, it, act, done, in)
	if err != nil {
		return ActResult{}, err
	}
	changes := done.Changes
	if changes == nil {
		changes = []core.Change{}
	}
	return ActResult{Item: item, Changes: changes}, nil
}

// check reads item id and refuses it unless it is in a state act takes and offers name.
func (s *Service) check(ctx context.Context, project, id, name string, act action) (core.InboxItem, error) {
	it, err := s.Get(ctx, project, id)
	if err != nil {
		return core.InboxItem{}, err
	}
	if !slices.Contains(act.from, it.State) {
		return core.InboxItem{}, core.Errorf(core.ErrConflict, "inbox item %q is %s: %s takes an item that is %s",
			id, it.State, name, strings.Join(act.from, " or "))
	}
	if !slices.Contains(it.Actions, name) {
		offers := "nothing"
		if len(it.Actions) > 0 {
			offers = strings.Join(it.Actions, ", ")
		}
		return core.InboxItem{}, core.Errorf(core.ErrConflict, "inbox item %q does not offer %s; it offers %s", id, name, offers)
	}
	return it, nil
}

// finish moves it to act's state with the changes done wrote (and done.Also with it), and answers it presented.
// A dry run moves nothing. The caller holds the inbox lock.
func (s *Service) finish(ctx context.Context, it core.InboxItem, act action, done ActDone, in ActInput) (core.InboxItem, error) {
	ids := slices.Clone(it.ChangeIDs)
	for _, c := range done.Changes {
		if c.ID != 0 { // a dry run's changes are unsaved
			ids = append(ids, c.ID)
		}
	}
	next := it
	next.State, next.ChangeIDs, next.NewModel = act.to, ids, cmp.Or(done.NewModel, it.NewModel)
	next.UpdatedAt, next.ResolvedBy = s.d.Clock.Now(), in.Actor
	if done.PriceConfirmed != nil {
		next.PriceConfirmed = done.PriceConfirmed
	}
	if in.DryRun {
		return present(next), nil
	}
	rows, err := s.d.Store.ListInboxItems(ctx, core.InboxQuery{Project: in.Project, Keys: []string{it.ID}})
	if err != nil {
		return core.InboxItem{}, err
	}
	move := core.InboxMove{Project: in.Project, Keys: []string{it.ID}, From: act.from, To: act.to, By: in.Actor, ChangeIDs: ids,
		NewModel: done.NewModel, At: next.UpdatedAt}
	if len(rows) == 0 {
		// A derived item: store its frozen copy, then stamp it with this action as a move does, since the store
		// dates a new row at its created_at. A row another request stored meanwhile in another state is a conflict.
		if _, _, err := s.d.Store.AddInboxItem(ctx, in.Project, next); err != nil {
			return core.InboxItem{}, err
		}
		move.From = []string{act.to}
	}
	moved, err := s.d.Store.MoveInboxItems(ctx, move)
	if err != nil {
		return core.InboxItem{}, err
	}
	item := moved[0]
	if len(done.Also) > 0 {
		if _, err := s.d.Store.MoveInboxItems(ctx, core.InboxMove{Project: in.Project, Keys: done.Also, From: act.from, To: act.to,
			By: in.Actor, At: next.UpdatedAt}); err != nil {
			return core.InboxItem{}, err
		}
	}
	if done.PriceConfirmed != nil {
		item.PriceConfirmed = done.PriceConfirmed
	}
	return present(item), nil
}
