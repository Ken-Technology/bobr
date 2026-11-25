// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 21 replaces these stubs.

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// CachePlanHistory is a stub: it answers ErrNotBuilt until cache task 21 merges.
func (s *PG) CachePlanHistory(ctx context.Context, project, operation, variant string, limit int) ([]core.CachePlanRecord, error) {
	return nil, ErrNotBuilt
}

// ActivateCachePlan is a stub: it answers ErrNotBuilt until cache task 21 merges.
func (s *PG) ActivateCachePlan(ctx context.Context, rec core.CachePlanRecord, endReason string) (int64, error) {
	return 0, ErrNotBuilt
}

// EndCachePlan is a stub: it answers ErrNotBuilt until cache task 21 merges.
func (s *PG) EndCachePlan(ctx context.Context, project, operation, variant, reason string, at time.Time) error {
	return ErrNotBuilt
}
