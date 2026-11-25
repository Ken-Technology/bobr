// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 17 replaces these stubs.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PutCacheCalibration is a stub: it answers ErrNotBuilt until cache task 17 merges.
func (s *PG) PutCacheCalibration(ctx context.Context, c core.CacheCalibration) (int64, error) {
	return 0, ErrNotBuilt
}

// ListCacheCalibrations is a stub: it answers ErrNotBuilt until cache task 17 merges.
func (s *PG) ListCacheCalibrations(ctx context.Context, project string) ([]core.CacheCalibration, error) {
	return nil, ErrNotBuilt
}
