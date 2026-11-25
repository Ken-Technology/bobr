// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "context"

// The span rules' reads: spans per trace and which spans are sensitive. Observability task 43 fills them.

// SpanCounts answers the spans stored per trace id.
func (s *PG) SpanCounts(ctx context.Context, project string, traceIDs []string) (map[string]int, error) {
	return nil, ErrNotBuilt
}

// SensitiveSpans answers which stored spans, by (trace id, span id), are sensitive.
func (s *PG) SensitiveSpans(ctx context.Context, project string, keys [][2]string) (map[[2]string]bool, error) {
	return nil, ErrNotBuilt
}
