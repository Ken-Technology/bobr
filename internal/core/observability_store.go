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
	// UpdatedAt is readAt. A view written or deleted since is ErrConflict. So is an owner's view that is not there
	// while the project has a shared one of the name: the error says which the caller read, when readAt tells.
	PutViewIfUnchanged(ctx context.Context, v View, readAt time.Time) error
	// PutViewIfAbsent is PutView for a writer that makes a new view: it only creates. A view of v's project, owner
	// and name that is stored is ErrConflict, and stays as it is.
	PutViewIfAbsent(ctx context.Context, v View) error
	// DeleteView deletes one view; owner "" is the shared one. No such view is ErrNotFound. An owner who has no
	// view of the name while the project has a shared one gets ErrConflict: GET at the owner's address answers that
	// shared view, so the error says it is the project's and needs shared=true, and nothing is deleted.
	DeleteView(ctx context.Context, project, owner, name string) error
	// TakeView is DeleteView that answers the view as it was stored. With readAt it deletes only while the stored
	// view's UpdatedAt is readAt: a view written since is ErrConflict. No such view is ErrNotFound. An owner who has
	// no view of the name while the project has a shared one gets ErrConflict with any readAt, as a write does.
	TakeView(ctx context.Context, project, owner, name string, readAt *time.Time) (View, error)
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
