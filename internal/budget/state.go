// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The state cache: every process reads every project's counted spend every 2 seconds, and adds the
// rows it counted itself since, and its own money in flight.

func init() {
	register("state", 2*time.Second, true, func(ctx context.Context, s *Service, a *api.API) error { return s.refresh(ctx) })
}

// staleAfter is how old a project's last good refresh may be before its state reads as unavailable.
const staleAfter = 10 * time.Second

// bucketView is one bucket of one budget in its current window, as this process sees it now.
type bucketView struct {
	Project, Budget, DefHash, Bucket string
	Spec                             core.BudgetSpec // with defaults
	WindowStart, WindowEnd           time.Time       // WindowEnd zero for total
	Limit                            float64         // Spec.LimitFor(Bucket)
	Counted                          float64         // budget_spend at the last refresh plus this process's rows counted since
	InFlight                         float64         // this process's money in flight
	Counting                         bool
}

// Spent is what the call path compares with Limit.
func (v bucketView) Spent() float64 { return v.Counted + v.InFlight }

// errUnreadable is the error view answers when the state cannot be trusted.
var errUnreadable = errors.New("budget state is unavailable")

// stateCache holds the last refresh of each project with budgets.
type stateCache struct {
	mu       sync.RWMutex
	projects map[string]*projectState
	listed   time.Time // when a refresh last listed the projects
}

// projectState is one project's last refresh.
type projectState struct {
	at      time.Time // the last refresh that succeeded; zero for none
	err     error     // the last refresh's error; nil when it succeeded
	budgets map[string]countedBudget
}

// countedBudget is one budget's counted spend at the last refresh.
type countedBudget struct {
	hash     string
	window   time.Time
	counting bool
	buckets  map[string]float64
}

// hashCache keeps the count hash of each budget of the latest snapshot of each project, so a call
// hashes no spec.
type hashCache struct {
	mu sync.Mutex
	by map[string]snapHashes
}

type snapHashes struct {
	snap   *core.Snapshot
	hashes map[string]string
}

// hashesOf answers the count hash of each budget of snap, by name. Never modify the map.
func (s *Service) hashesOf(snap *core.Snapshot) map[string]string {
	s.hashes.mu.Lock()
	defer s.hashes.mu.Unlock()
	if h, ok := s.hashes.by[snap.Project]; ok && h.snap == snap {
		return h.hashes
	}
	hashes := make(map[string]string, len(snap.Budgets))
	for name, spec := range snap.Budgets {
		hashes[name] = spec.CountHash()
	}
	s.hashes.by[snap.Project] = snapHashes{snap: snap, hashes: hashes}
	return hashes
}

// refresh reads every project's budget state. A project that fails keeps its old numbers with the
// error recorded, and the rest go on; the first error is returned, for the job's log.
func (s *Service) refresh(ctx context.Context) error {
	if s.store == nil || s.reg == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, staleAfter)
	defer cancel()
	now := s.clock.Now()
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		s.cache.mu.Lock()
		for _, ps := range s.cache.projects {
			ps.err = err
		}
		s.cache.mu.Unlock()
		return err
	}
	s.cache.mu.Lock()
	s.cache.listed = now
	for p := range s.cache.projects {
		if !slices.Contains(projects, p) {
			delete(s.cache.projects, p)
			s.exp.forget(p)
		}
	}
	s.cache.mu.Unlock()

	var first error
	for _, p := range projects {
		if err := s.refreshProject(ctx, p, now); err != nil {
			if first == nil {
				first = err
			}
			s.cache.mu.Lock()
			if ps := s.cache.projects[p]; ps != nil {
				ps.err = err
			} else {
				s.cache.projects[p] = &projectState{err: err}
			}
			s.cache.mu.Unlock()
		}
	}
	return first
}

// refreshProject reads one project's state and swaps it in, with this process's entries the read
// holds dropped in the same step.
func (s *Service) refreshProject(ctx context.Context, project string, now time.Time) error {
	snap, err := s.reg.Snapshot(project)
	if err != nil {
		return err
	}
	if len(snap.Budgets) == 0 {
		s.cache.mu.Lock()
		delete(s.cache.projects, project)
		s.exp.forget(project)
		s.cache.mu.Unlock()
		return nil
	}
	hashes := s.hashesOf(snap)
	names := slices.Sorted(maps.Keys(snap.Budgets))
	keys := make([]core.BudgetKey, len(names))
	for i, name := range names {
		start, _ := snap.Budgets[name].WindowAt(now)
		keys[i] = core.BudgetKey{Budget: name, DefHash: hashes[name], WindowStart: start}
	}
	counts, seq, err := s.store.BudgetState(ctx, project, keys)
	if err != nil {
		return err
	}
	ps := &projectState{at: now, budgets: make(map[string]countedBudget, len(counts))}
	for _, c := range counts {
		ps.budgets[c.Key.Budget] = countedBudget{hash: c.Key.DefHash, window: c.Key.WindowStart.UTC(), counting: c.Counting, buckets: c.Buckets}
	}
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	s.cache.projects[project] = ps
	s.exp.refreshed(project, seq)
	return nil
}

// readable reports whether a project's cached state may be trusted now; the caller holds cache.mu. A
// project not in the cache (never refreshed, or with no budgets at the last refresh) reads as zero
// while the refresh job listed the projects in the last 10 seconds, and in the first 10 seconds
// after New.
func (s *Service) readable(ps *projectState, now time.Time) bool {
	if ps == nil {
		return now.Sub(later(s.started, s.cache.listed)) < staleAfter
	}
	return ps.err == nil && now.Sub(ps.at) < staleAfter
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// view answers one bucket now. A bucket with no spend yet answers zeros. It answers errUnreadable when
// the project's last refresh failed or its last success is older than 10 seconds; for the first 10
// seconds after New, a project never refreshed reads as zero.
func (s *Service) view(project, budget string, spec core.BudgetSpec, bucket string, now time.Time) (bucketView, error) {
	spec = spec.Defaults()
	return s.viewOf(project, budget, spec, spec.CountHash(), bucket, now)
}

// viewOf is view with the spec's defaults filled and its count hash given.
func (s *Service) viewOf(project, budget string, spec core.BudgetSpec, hash, bucket string, now time.Time) (bucketView, error) {
	start, end := spec.WindowAt(now)
	v := bucketView{Project: project, Budget: budget, DefHash: hash, Bucket: bucket, Spec: spec,
		WindowStart: start, WindowEnd: end, Limit: spec.LimitFor(bucket)}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	ps := s.cache.projects[project]
	if !s.readable(ps, now) {
		return v, errUnreadable
	}
	// A new window, or a count definition the last refresh did not read, counts from 0.
	if b, ok := ps.budget(budget); ok && b.hash == hash && b.window.Equal(start) {
		v.Counted, v.Counting = b.buckets[bucket], b.counting
	}
	own, inFlight := s.exp.amount(project, bucketKey{budget: budget, hash: hash, bucket: bucket, window: start}, now)
	v.Counted += own
	v.InFlight = inFlight
	return v, nil
}

// budget answers the budget's counted state; none for a nil project state.
func (ps *projectState) budget(name string) (countedBudget, bool) {
	if ps == nil {
		return countedBudget{}, false
	}
	b, ok := ps.budgets[name]
	return b, ok
}

// views answers every bucket with counted spend of every budget of project, current window,
// with InFlight 0 (alerts and forecasts read counted spend only). It answers none while the project's
// state is unavailable, as view would.
func (s *Service) views(project string, now time.Time) []bucketView {
	if s.reg == nil {
		return nil
	}
	snap, err := s.reg.Snapshot(project)
	if err != nil {
		return nil
	}
	hashes := s.hashesOf(snap)
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	ps := s.cache.projects[project]
	if !s.readable(ps, now) {
		return nil
	}
	var out []bucketView
	for _, name := range slices.Sorted(maps.Keys(snap.Budgets)) {
		spec, hash := snap.Budgets[name], hashes[name]
		start, end := spec.WindowAt(now)
		counted, counting := map[string]float64{}, false
		if b, ok := ps.budget(name); ok && b.hash == hash && b.window.Equal(start) {
			maps.Copy(counted, b.buckets)
			counting = b.counting
		}
		for bucket, amount := range s.exp.ownOf(project, name, hash, start) {
			counted[bucket] += amount
		}
		for _, bucket := range slices.Sorted(maps.Keys(counted)) {
			out = append(out, bucketView{Project: project, Budget: name, DefHash: hash, Bucket: bucket, Spec: spec,
				WindowStart: start, WindowEnd: end, Limit: spec.LimitFor(bucket), Counted: counted[bucket], Counting: counting})
		}
	}
	return out
}

// projects answers the projects the cache holds.
func (s *Service) projects() []string {
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	return slices.Sorted(maps.Keys(s.cache.projects))
}
