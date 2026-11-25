// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 19 replaces these stubs.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// NearestCacheEntries is a stub: it answers ErrNotBuilt until cache task 19 merges.
func (s *PG) NearestCacheEntries(ctx context.Context, project, scope, operation, variant string, limit int) ([]core.CacheEntry, error) {
	return nil, ErrNotBuilt
}
