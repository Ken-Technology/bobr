// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace text search index. Observability task 73 fills them.

// SyncTextSearch adds and removes trace_search_projects rows.
func (s *PG) SyncTextSearch(ctx context.Context, on map[string]bool) error {
	return ErrNotBuilt
}

// MarkTextBackfill marks up to limit older captures of project for the index.
func (s *PG) MarkTextBackfill(ctx context.Context, project string, limit int) (bool, error) {
	return false, ErrNotBuilt
}

// ClaimTextDirty deletes up to limit marks and answers them with their owners joined.
func (s *PG) ClaimTextDirty(ctx context.Context, limit int) ([]core.TextOwner, error) {
	return nil, ErrNotBuilt
}

// RequeueTextDirty marks again the captures whose owners are not stored yet.
func (s *PG) RequeueTextDirty(ctx context.Context, owners []core.TextOwner) error {
	return ErrNotBuilt
}

// PutTraceText stores index rows.
func (s *PG) PutTraceText(ctx context.Context, rows []core.TraceTextRow) (int, error) {
	return 0, ErrNotBuilt
}

// DeleteTraceText deletes up to limit index rows of project with these operations and tenants.
func (s *PG) DeleteTraceText(ctx context.Context, project string, operations, tenants []string, limit int) (int64, error) {
	return 0, ErrNotBuilt
}

// TraceTextMatches answers, per trace id, the indexed texts the positive terms matched.
func (s *PG) TraceTextMatches(ctx context.Context, project string, traceIDs []string, terms []core.TextTerm) (map[string][]core.TraceTextMatch, error) {
	return nil, ErrNotBuilt
}
