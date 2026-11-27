// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The quality floor cache: the budget switch never waits on the evals. The budget.floor job asks the
// QualityFloor about every pair of an operation and a model a budget switch can move it to, every 60
// seconds in every process, and the resolver reads only its answers. Between those rounds, the
// budget.floor-new job asks about the pairs not asked yet every 2 seconds, as often as the state
// refreshes, so a new budget, operation or switch model switches within seconds rather than a minute.

func init() {
	register("floor", 60*time.Second, true, func(ctx context.Context, s *Service, a *api.API) error {
		return s.floorRound(ctx, a.Parts().QualityFloor)
	})
	register("floor-new", 2*time.Second, true, func(ctx context.Context, s *Service, a *api.API) error {
		return s.floorNew(ctx, a.Parts().QualityFloor)
	})
}

// floorAskWait is how long one Clears call may take.
const floorAskWait = 2 * time.Second

// maxFloorPairs is the most pairs one round asks; tests lower it.
var maxFloorPairs = 10_000

// floorKey is one pair the floor is asked about, in its project.
type floorKey struct{ project, operation, model string }

// floorCache holds the last round's answers.
type floorCache struct {
	ask     sync.Mutex // held by a round while it asks, so the two jobs never ask at once
	mu      sync.RWMutex
	ran     bool              // a round ended
	noFloor bool              // the last round found no QualityFloor: every pair clears
	clears  map[floorKey]bool // the last round's answers; never modified, only replaced
	start   int               // where the next round starts asking, when the pairs pass the cap
}

// floorClears answers from the floor cache: true when the last round found no QualityFloor or the
// floor cleared (project, operation, model); false before the first round, for a pair not asked yet,
// and after an error.
func (s *Service) floorClears(project, operation, model string) bool {
	s.floor.mu.RLock()
	defer s.floor.mu.RUnlock()
	switch {
	case !s.floor.ran:
		return false
	case s.floor.noFloor:
		return true
	}
	return s.floor.clears[floorKey{project, operation, model}]
}

// floorRound is one round of budget.floor. With no QualityFloor every pair clears. Otherwise it asks qf
// about each pair of floorPairs, at most maxFloorPairs of them (the rest keep their old answers; the
// next round starts where this one stopped, so every pair is asked within a few rounds), and replaces
// the cache when the round ends. An error or a panic from qf answers false for its pair, and
// the round answers an error naming how many pairs failed, for the job's log. A round whose ctx ends
// stops and keeps the old answers.
func (s *Service) floorRound(ctx context.Context, qf core.QualityFloor) error {
	s.floor.ask.Lock()
	defer s.floor.ask.Unlock()
	if qf == nil {
		s.floor.mu.Lock()
		s.floor.ran, s.floor.noFloor, s.floor.clears = true, true, nil
		s.floor.mu.Unlock()
		return nil
	}
	pairs := s.floorPairs(ctx)
	next := make(map[floorKey]bool, len(pairs))
	nextStart := 0
	if n := len(pairs); n > maxFloorPairs {
		if s.logs.ok("floor-cap", s.clock.Now()) {
			s.log.Warn(fmt.Sprintf("budget: quality floor pairs past the cap: %d pairs, %d asked; the rest keep their last answers",
				n, maxFloorPairs))
		}
		s.floor.mu.RLock()
		start, old := s.floor.start%n, s.floor.clears
		s.floor.mu.RUnlock()
		pairs = slices.Concat(pairs[start:], pairs[:start])
		for _, k := range pairs[maxFloorPairs:] {
			if v, ok := old[k]; ok {
				next[k] = v
			}
		}
		pairs, nextStart = pairs[:maxFloorPairs], (start+maxFloorPairs)%n
	}
	err := askPairs(ctx, qf, pairs, next)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.floor.mu.Lock()
	s.floor.ran, s.floor.noFloor, s.floor.clears, s.floor.start = true, false, next, nextStart
	s.floor.mu.Unlock()
	return err
}

// floorNew is one round of budget.floor-new: it asks qf about each pair of floorPairs the cache holds
// no answer for, a budget, operation or switch model written since the last round of budget.floor,
// and adds the answers to the cache. It asks nothing before that job's first round, after one that
// found no QualityFloor (every pair clears then), while a round of either job asks, and past
// maxFloorPairs, where budget.floor's rotation asks the pairs. A pair it asked is asked again by
// budget.floor's next round. An error or a panic from qf answers false for its pair, as in floorRound.
func (s *Service) floorNew(ctx context.Context, qf core.QualityFloor) error {
	if qf == nil || !s.floor.ask.TryLock() {
		return nil
	}
	defer s.floor.ask.Unlock()
	s.floor.mu.RLock()
	ran, noFloor, old := s.floor.ran, s.floor.noFloor, s.floor.clears
	s.floor.mu.RUnlock()
	if !ran || noFloor {
		return nil
	}
	pairs := s.floorPairs(ctx)
	if len(pairs) > maxFloorPairs {
		return nil
	}
	pairs = slices.DeleteFunc(pairs, func(k floorKey) bool {
		_, asked := old[k]
		return asked
	})
	if len(pairs) == 0 {
		return nil
	}
	next := make(map[floorKey]bool, len(old)+len(pairs))
	maps.Copy(next, old) // the cache's map is never modified, only replaced
	err := askPairs(ctx, qf, pairs, next)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.floor.mu.Lock()
	s.floor.clears = next
	s.floor.mu.Unlock()
	return err
}

// askPairs asks qf about each pair, into answers: an error or a panic answers false. It stops when ctx
// ends, and answers an error naming how many pairs failed, for the job's log.
func askPairs(ctx context.Context, qf core.QualityFloor, pairs []floorKey, answers map[floorKey]bool) error {
	failed := 0
	var firstErr error
	for _, k := range pairs {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := askFloor(ctx, qf, k)
		answers[k] = ok && err == nil
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("%s %s %s: %w", k.project, k.operation, k.model, err)
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("the quality floor failed for %d of %d pairs, which count as not cleared; the first: %w", failed, len(pairs), firstErr)
	}
	return nil
}

// askFloor asks qf about one pair within floorAskWait; a panic answers an error.
func askFloor(ctx context.Context, qf core.QualityFloor, k floorKey) (ok bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			ok, err = false, errors.New("the quality floor panicked")
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, floorAskWait)
	defer cancel()
	return qf.Clears(ctx, k.project, k.operation, k.model)
}

// floorPairs answers every pair a budget switch can need, sorted: for each project with budgets (those
// of the state cache, or of the store before the cache's first listing), each operation with its own
// budget_model, and with the switch_to of every budget whose match and exclude on operation and group
// admit it. A switch model that names a family is asked about as the family's current model, the
// model the call runs.
func (s *Service) floorPairs(ctx context.Context) []floorKey {
	if s.reg == nil {
		return nil
	}
	seen := map[floorKey]bool{}
	for _, project := range s.floorProjects(ctx) {
		snap, err := s.reg.Snapshot(project)
		if err != nil || len(snap.Budgets) == 0 {
			continue
		}
		for name, op := range snap.Operations {
			if op.BudgetModel != "" {
				seen[floorKey{project, name, runsOn(snap, op.BudgetModel)}] = true
			}
			for _, spec := range snap.Budgets {
				if spec.SwitchTo != "" && admitsOperation(spec, name, op.Group) {
					seen[floorKey{project, name, runsOn(snap, spec.SwitchTo)}] = true
				}
			}
		}
	}
	out := make([]floorKey, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b floorKey) int {
		return cmp.Or(cmp.Compare(a.project, b.project), cmp.Compare(a.operation, b.operation), cmp.Compare(a.model, b.model))
	})
	return out
}

// floorProjects answers the projects of the state cache, or every project of the store before the
// cache's first listing: the floor's first round runs with the state's first refresh, and would
// otherwise ask nothing, so no call could switch until the next round. It lists the projects itself
// rather than refreshing the state, which only the state job does.
func (s *Service) floorProjects(ctx context.Context) []string {
	s.cache.mu.RLock()
	listed := !s.cache.listed.IsZero()
	s.cache.mu.RUnlock()
	if listed || s.store == nil {
		return s.projects()
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil
	}
	return projects
}

// admitsOperation reports whether the budget's match and exclude on operation and group admit the
// operation of the group.
func admitsOperation(spec core.BudgetSpec, operation, group string) bool {
	return (len(spec.Match.Operation) == 0 || slices.Contains(spec.Match.Operation, operation)) &&
		(len(spec.Match.Group) == 0 || slices.Contains(spec.Match.Group, group)) &&
		!slices.Contains(spec.Exclude.Operation, operation) && !slices.Contains(spec.Exclude.Group, group)
}
