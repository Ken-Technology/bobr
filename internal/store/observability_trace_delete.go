// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Trace deletion, audited by a trace_deletion change. Observability task 52 fills them.

// DeleteTrace deletes one trace and everything of it.
func (s *PG) DeleteTrace(ctx context.Context, project, traceID string, dryRun bool, a core.Audit) (core.TraceDeletion, error) {
	return core.TraceDeletion{}, ErrNotBuilt
}

// DeleteTraces deletes the traces f selects and everything of them.
func (s *PG) DeleteTraces(ctx context.Context, project string, f core.TraceFilter, dryRun bool, a core.Audit) (core.TraceDeletion, error) {
	return core.TraceDeletion{}, ErrNotBuilt
}
