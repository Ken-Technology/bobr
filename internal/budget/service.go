// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package budget caps what traffic spends: it counts the ledger's rows into budgets, and wraps the
// router, the resolver and the admitter to act on budgets that are spent. The parts the budgets
// workstream has not built yet pass everything through.
package budget

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Options is what New builds a Service from.
type Options struct {
	Store     core.Store
	Registry  *registry.Memory
	Clock     core.Clock
	Log       *slog.Logger
	Node      string
	Estimator Estimator // nil: NewEstimator()
	Alerter   Alerter   // nil: NewAlerter()
}

// Service is the budget tracker of one process.
type Service struct {
	store   core.Store // nil: pass everything through
	reg     *registry.Memory
	clock   core.Clock
	log     *slog.Logger
	node    string
	est     Estimator
	alerter Alerter
	adm     *admitter

	exp     *exposure  // this process's money in flight and rows counted since the last refresh
	cache   stateCache // each project's counted spend at the last refresh
	hashes  hashCache  // each budget's count hash, per snapshot
	fired   firedSet   // the alerts Fire queued, so a repeat is skipped
	floor   floorCache // the quality floor's answers for the budget switch, from the budget.floor job
	logs    everyMinute
	started time.Time
}

// New fills the defaults, builds the admitter and, when the store is set, sets the store's count
// hook. It starts nothing.
func New(o Options) *Service {
	s := &Service{store: o.Store, reg: o.Registry, clock: o.Clock, log: o.Log, node: o.Node, est: o.Estimator, alerter: o.Alerter}
	if s.clock == nil {
		s.clock = utcClock{}
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.est == nil {
		s.est = NewEstimator()
	}
	if s.alerter == nil {
		s.alerter = NewAlerter()
	}
	s.adm = newAdmitter(s)
	s.exp = newExposure()
	s.cache.projects = map[string]*projectState{}
	s.hashes.by = map[string]snapHashes{}
	s.fired.seen = map[fireKey]time.Time{}
	s.logs.last = map[string]time.Time{}
	s.started = s.clock.Now()
	if s.store != nil {
		s.store.SetCountHook(s.counted)
	}
	return s
}

// counted is the count hook: the store calls it after each commit with the rows it stored. It runs on
// the ledger writer's goroutine, so it reads only memory: each row ends its money in flight and adds to
// its buckets until the next refresh reads it.
func (s *Service) counted(rows []core.CallRow) { s.exp.counted(rows, s.budgetsOf) }

// budgetsOf answers the project's live budgets, with defaults; nil when its snapshot does not load.
func (s *Service) budgetsOf(project string) map[string]core.BudgetSpec {
	if s.reg == nil {
		return nil
	}
	snap, err := s.reg.Snapshot(project)
	if err != nil {
		return nil
	}
	return snap.Budgets
}

// Fire queues an alert for the alerts job. It never blocks. An alert this process already queued for
// the same kind, project, budget, def hash, bucket, window and fraction is skipped: Fire may be called
// on every call of a spent bucket.
func (s *Service) Fire(a core.BudgetAlert) {
	end := a.WindowStart.AddDate(0, 0, 32) // past any day, week or month window that starts there
	if a.Budget != "" {
		if spec, ok := s.budgetsOf(a.Project)[a.Budget]; ok {
			_, end = spec.WindowAt(a.WindowStart)
		}
	}
	s.fire(a, end)
}

// fireKey is what makes two alerts the same for Fire.
type fireKey struct {
	kind                          core.BudgetAlertKind
	project, budget, hash, bucket string
	window                        time.Time
	fraction                      float64
}

// firedSet holds the alerts queued, each with the end of its window (zero for total).
type firedSet struct {
	mu   sync.Mutex
	seen map[fireKey]time.Time
}

// fire is Fire with the end of the alert's window known. Adding an alert drops the ones whose window ended.
func (s *Service) fire(a core.BudgetAlert, end time.Time) {
	now := s.clock.Now()
	if a.FiredAt.IsZero() {
		a.FiredAt = now
	}
	k := fireKey{a.Kind, a.Project, a.Budget, a.DefHash, a.Bucket, a.WindowStart.UTC(), a.Fraction}
	s.fired.mu.Lock()
	if _, ok := s.fired.seen[k]; ok {
		s.fired.mu.Unlock()
		return
	}
	for old, oldEnd := range s.fired.seen {
		if !oldEnd.IsZero() && !now.Before(oldEnd) {
			delete(s.fired.seen, old)
		}
	}
	s.fired.seen[k] = end
	s.fired.mu.Unlock()
	s.alerter.Queue(a)
}

// everyMinute lets a log line through once a minute per key.
type everyMinute struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (e *everyMinute) ok(key string, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if last, seen := e.last[key]; seen && now.Sub(last) < time.Minute && !now.Before(last) {
		return false
	}
	e.last[key] = now
	return true
}

// Close gives up this process's leases and its node row. An error other than store.ErrNotBuilt is
// logged at Warn. With no store it does nothing.
func (s *Service) Close(ctx context.Context) {
	if s.store == nil {
		return
	}
	if err := s.store.DropLeases(ctx, s.node); err != nil && !errors.Is(err, store.ErrNotBuilt) {
		s.log.Warn("budget: drop leases", "node", s.node, "err", err)
	}
	if err := s.store.LeaveNode(ctx, s.node); err != nil && !errors.Is(err, store.ErrNotBuilt) {
		s.log.Warn("budget: leave node", "node", s.node, "err", err)
	}
}

// utcClock is the wall clock in UTC, for a Service built with no clock.
type utcClock struct{}

func (utcClock) Now() time.Time { return time.Now().UTC() }
