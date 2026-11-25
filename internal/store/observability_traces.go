// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Spans: storing and reading the spans apps send. Observability task 41 fills them.

// PutSpans stores spans, skipping one already stored, and answers how many it stored.
func (s *PG) PutSpans(ctx context.Context, spans []core.SpanRecord) (int, error) {
	return 0, ErrNotBuilt
}

// TraceSpans answers the stored spans of one trace.
func (s *PG) TraceSpans(ctx context.Context, project, traceID string) ([]core.SpanRecord, error) {
	return nil, ErrNotBuilt
}
