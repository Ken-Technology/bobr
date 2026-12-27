// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// ObservabilityStore is the observability workstream's part of core.Store. *store.PG implements it in
// internal/store/observability_*.go; each method answers store.ErrNotBuilt until its task lands.
// Locks are core.Store.TryLock, not a method here.
type ObservabilityStore interface {
	// Query reads at now, the caller's clock: the end of a window with no until, and the planner's current hour.
	Query(ctx context.Context, project string, q QuerySpec, now time.Time) (*QueryResult, error)
	ListViews(ctx context.Context, project, owner string) ([]View, error) // the shared views and owner's own
	// PutView never puts a dashboard in the place of a view of one query, nor the reverse: ErrConflict.
	PutView(ctx context.Context, v View) error
	// PutViewIfUnchanged is PutView for a writer that read the view first: it writes only while the stored view's
	// UpdatedAt is readAt. A view written or deleted since is ErrConflict.
	PutViewIfUnchanged(ctx context.Context, v View, readAt time.Time) error
	DeleteView(ctx context.Context, project, owner, name string) error
	AlertStates(ctx context.Context, project, alert string) ([]AlertState, error)       // alert "" means every alert
	PutAlertStates(ctx context.Context, states []AlertState, events []AlertEvent) error // one transaction
	ListAlertEvents(ctx context.Context, project, alert string, beforeID int64, limit int) ([]AlertEvent, error)
	AddIngestStats(ctx context.Context, project string, day time.Time, counts map[string]int64) error
	IngestStats(ctx context.Context, project string, day time.Time) (map[string]int64, error)
	PutExportHealth(ctx context.Context, h []ExportHealth) error
	ExportHealth(ctx context.Context, project string) ([]ExportHealth, error)
	MarkRollupsDirty(ctx context.Context, project string, since, until time.Time) error
	RefreshRollups(ctx context.Context, limit int) (hours int, err error) // the oldest dirty hours first
}
