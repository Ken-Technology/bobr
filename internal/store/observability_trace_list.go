// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace list. Observability task 46 fills it.

// ListTraces answers one page of trace summaries and the next page's cursor.
func (s *PG) ListTraces(ctx context.Context, project string, f core.TraceFilter) ([]core.TraceSummary, string, error) {
	return nil, "", ErrNotBuilt
}
