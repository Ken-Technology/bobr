// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package modelcat is bobr's model catalog: sources, listings, families that move, estimates and notices. It never
// imports internal/api: what a run needs from the API comes in as core interfaces.
package modelcat

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Options is what the catalog service is built from.
type Options struct {
	Store    core.Store       // the server's store; its catalog methods are core.CatalogStore
	Registry *registry.Memory // project snapshots
	Box      core.SecretBox   // opens a vendor key for a listing
	Client   *http.Client     // the foundation's outbound client; every fetch goes through it
	Clock    core.Clock       // nil: the system clock
	Log      *slog.Logger     // nil: discard
	Config   config.Config    // BOBR_CATALOG_DIR, BOBR_CATALOG_ADMIN_PROJECT, BOBR_CATALOG_OFFLINE, BOBR_PUBLIC_URL
}

// Service is the model catalog. One per server.
type Service struct {
	store    core.Store
	registry *registry.Memory
	box      core.SecretBox
	client   *http.Client
	clock    core.Clock
	log      *slog.Logger
	cfg      config.Config

	// Estimator answers the expected monthly change of a move. New sets it from the estimator a file registered
	// with registerEstimator, else to one that answers Unknown "monthly change unknown".
	Estimator core.Estimator
	// Evaluator compares the old and the new model on an operation's test set. nil: no operation has one.
	Evaluator core.MoveEvaluator
}

// New builds the service. Store, Registry and Client are required: New panics with a message naming a missing one.
func New(o Options) *Service {
	switch {
	case o.Store == nil:
		panic("modelcat.New: Options.Store is required")
	case o.Registry == nil:
		panic("modelcat.New: Options.Registry is required")
	case o.Client == nil:
		panic("modelcat.New: Options.Client is required")
	}
	s := &Service{store: o.Store, registry: o.Registry, box: o.Box, client: o.Client, clock: o.Clock, log: o.Log, cfg: o.Config}
	if s.clock == nil {
		s.clock = systemClock{}
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	s.Estimator = unknownEstimator{}
	if newEstimator != nil {
		s.Estimator = newEstimator(s)
	}
	return s
}

// newEstimator builds the service's estimator; nil: unknownEstimator.
var newEstimator func(s *Service) core.Estimator

// registerEstimator sets the estimator New builds. Call it from init(); a second call panics.
func registerEstimator(f func(s *Service) core.Estimator) {
	if newEstimator != nil {
		panic("modelcat: registerEstimator called twice")
	}
	newEstimator = f
}

// unknownEstimator answers every estimate as unknown.
type unknownEstimator struct{}

func (unknownEstimator) Estimate(_ context.Context, q core.EstimateQuery) (core.Estimate, error) {
	return core.Estimate{From: q.From, To: q.To, Unknown: "monthly change unknown"}, nil
}

// texts holds the text of each notice type, by type. Files fill it from init() with addText.
var texts = map[string]func(core.Notice) string{}

// addText registers the text of a notice type. Call it from init(); a second call for one type panics.
func addText(typ string, f func(core.Notice) string) {
	if _, ok := texts[typ]; ok {
		panic("modelcat: addText called twice for notice type " + typ)
	}
	texts[typ] = f
}

// Notify stores a notice for n.Project: it renders n.Text when it is empty (the type's text, else
// "<type>: <subject>"), sets CreatedAt to the clock's time when it is zero, and sets the delivery from the
// project's snapshot: one pending delivery per channel its settings.catalog.notify names, Delivery pending and
// NextAttemptAt the creation time, or Delivery off and no deliveries when it names none. It returns the stored notice.
func (s *Service) Notify(ctx context.Context, n core.Notice) (core.Notice, error) {
	snap, err := s.registry.Snapshot(n.Project)
	if err != nil {
		return core.Notice{}, err
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = s.clock.Now()
	}
	n.Delivery, n.Deliveries, n.NextAttemptAt = "off", nil, time.Time{}
	if channels := snap.Settings.Catalog.Notify; len(channels) > 0 {
		n.Delivery, n.NextAttemptAt = "pending", n.CreatedAt
		n.Deliveries = make(map[string]core.NoticeDelivery, len(channels))
		for _, ch := range channels {
			n.Deliveries[ch] = core.NoticeDelivery{State: "pending"}
		}
	}
	if n.Text == "" {
		if text := texts[n.Type]; text != nil {
			n.Text = text(n)
		} else {
			n.Text = n.Type + ": " + n.Subject
		}
	}
	return s.store.AddNotice(ctx, n)
}

// systemClock is the clock when Options.Clock is nil.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }
