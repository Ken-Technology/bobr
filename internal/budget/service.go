// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package budget caps what traffic spends: it counts the ledger's rows into budgets, and wraps the
// router, the resolver and the admitter to act on budgets that are spent. Until the budgets
// workstream builds each part, every part passes everything through and starts nothing.
package budget

import (
	"context"
	"errors"
	"log/slog"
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
	if s.store != nil {
		s.store.SetCountHook(s.counted)
	}
	return s
}

// counted is the count hook: the store calls it after each commit with the rows it stored. Task 02
// fills it.
func (s *Service) counted(rows []core.CallRow) {}

// Fire queues an alert for the alerts job. It never blocks.
func (s *Service) Fire(a core.BudgetAlert) { s.alerter.Queue(a) }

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
