// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Trace summaries and retention. Observability task 45 fills them.

// RefreshTraces recomputes up to limit dirty trace summaries and answers how many.
func (s *PG) RefreshTraces(ctx context.Context, limit int) (int, error) {
	return 0, ErrNotBuilt
}

// GetTrace answers a trace's summary.
func (s *PG) GetTrace(ctx context.Context, project, traceID string) (*core.TraceSummary, error) {
	return nil, ErrNotBuilt
}

// DeleteTracesBefore deletes up to batch traces that started before before, with everything of them.
func (s *PG) DeleteTracesBefore(ctx context.Context, project string, before time.Time, batch int) (int64, error) {
	return 0, ErrNotBuilt
}

// DeleteCaptures deletes the captures of these ids.
func (s *PG) DeleteCaptures(ctx context.Context, project string, ids []string) (int64, error) {
	return 0, ErrNotBuilt
}

// DeleteExpiredMedia deletes the media rows that expired by now.
func (s *PG) DeleteExpiredMedia(ctx context.Context, now time.Time) (int64, error) {
	return 0, ErrNotBuilt
}
