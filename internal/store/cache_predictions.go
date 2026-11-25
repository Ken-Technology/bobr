// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 16 replaces these stubs.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PutCachePredictions is a stub: it answers ErrNotBuilt until cache task 16 merges.
func (s *PG) PutCachePredictions(ctx context.Context, rows []core.CachePrediction) error {
	return ErrNotBuilt
}

// ListCachePredictions is a stub: it answers ErrNotBuilt until cache task 16 merges.
func (s *PG) ListCachePredictions(ctx context.Context, q core.CachePredictionQuery) ([]core.CachePrediction, error) {
	return nil, ErrNotBuilt
}

// DailyCacheUsage is a stub: it answers ErrNotBuilt until cache task 16 merges.
func (s *PG) DailyCacheUsage(ctx context.Context, q core.CachePredictionQuery) ([]core.DailyCacheUsage, error) {
	return nil, ErrNotBuilt
}
