// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The settled reads of trace evals. Observability task 75 fills them.

// SettledTraces answers up to limit traces f selects that ended in [after, before).
func (s *PG) SettledTraces(ctx context.Context, project string, after, before time.Time, f core.TraceFilter, limit int) ([]core.TraceSummary, error) {
	return nil, ErrNotBuilt
}

// SettledSessions answers up to limit sessions whose last trace ended in [after, before).
func (s *PG) SettledSessions(ctx context.Context, project string, after, before time.Time, f core.TraceFilter, limit int) ([]core.SessionSummary, error) {
	return nil, ErrNotBuilt
}
