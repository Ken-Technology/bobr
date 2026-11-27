// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// TraceExtraStore is the trace store's second part: the search index, the settled reads and the
// Langfuse reads' lookup of a trace by observation id. *store.PG implements it in
// internal/store/observability_trace_search.go, observability_trace_settled.go and
// observability_langfuse_reads.go; each method answers store.ErrNotBuilt until its task lands.
type TraceExtraStore interface {
	// SyncTextSearch adds and removes trace_search_projects rows: on names each project with search on. Task 73.
	SyncTextSearch(ctx context.Context, on map[string]bool) error
	// MarkTextBackfill marks up to limit older captures of project for the index, and answers done when none is left. Task 73.
	MarkTextBackfill(ctx context.Context, project string, limit int) (done bool, err error)
	// ClaimTextDirty deletes up to limit marks and answers them with their owners joined (DELETE ... RETURNING). Task 73.
	ClaimTextDirty(ctx context.Context, limit int) ([]TextOwner, error)
	// RequeueTextDirty marks again the captures whose owners are not stored yet, keeping their first mark's time. Task 73.
	RequeueTextDirty(ctx context.Context, owners []TextOwner) error
	// PutTraceText stores index rows, each side as to_tsvector('simple', ...), and answers how many. Task 73.
	PutTraceText(ctx context.Context, rows []TraceTextRow) (int, error)
	// DeleteTraceText deletes up to limit index rows of project with these operations and tenants, and answers how
	// many; nil lists delete every row of the project. Task 73.
	DeleteTraceText(ctx context.Context, project string, operations, tenants []string, limit int) (int64, error)
	// TraceTextMatches answers, per trace id, the indexed texts the positive terms matched. Task 73.
	TraceTextMatches(ctx context.Context, project string, traceIDs []string, terms []TextTerm) (map[string][]TraceTextMatch, error)
	// SettledTraces answers up to limit traces f selects that ended in [after, before), by ended_at. Task 75.
	SettledTraces(ctx context.Context, project string, after, before time.Time, f TraceFilter, limit int) ([]TraceSummary, error)
	// SettledSessions answers up to limit sessions whose last trace ended in [after, before). Task 75.
	SettledSessions(ctx context.Context, project string, after, before time.Time, f TraceFilter, limit int) ([]SessionSummary, error)
	// ObservationTrace answers the trace of an observation id: a span id, else a call node id among the ledger rows
	// since callsSince. None wraps ErrNotFound. Task 77.
	ObservationTrace(ctx context.Context, project, observationID string, callsSince time.Time) (traceID string, err error)
}
