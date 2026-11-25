// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 04 replaces these stubs.

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PurgeCacheEntries is a stub: it answers ErrNotBuilt until cache task 04 merges.
func (s *PG) PurgeCacheEntries(ctx context.Context, project string, f core.CachePurgeFilter, dryRun bool, a core.Audit) (deleted int64, change *core.Change, err error) {
	return 0, nil, ErrNotBuilt
}

// DeleteExpiredCacheEntries is a stub: it answers ErrNotBuilt until cache task 04 merges.
func (s *PG) DeleteExpiredCacheEntries(ctx context.Context, now time.Time) (int64, error) {
	return 0, ErrNotBuilt
}

// CacheBytesByProject is a stub: it answers ErrNotBuilt until cache task 04 merges.
func (s *PG) CacheBytesByProject(ctx context.Context) (map[string]int64, error) {
	return nil, ErrNotBuilt
}

// EvictCacheEntries is a stub: it answers ErrNotBuilt until cache task 04 merges.
func (s *PG) EvictCacheEntries(ctx context.Context, project string, target int64) (int64, error) {
	return 0, ErrNotBuilt
}

// CacheEntryStats is a stub: it answers ErrNotBuilt until cache task 04 merges.
func (s *PG) CacheEntryStats(ctx context.Context, project, operation string) ([]core.CacheEntryStat, error) {
	return nil, ErrNotBuilt
}

// CacheCallStats is a stub: it answers ErrNotBuilt until cache task 04 merges.
func (s *PG) CacheCallStats(ctx context.Context, project, operation string, since, until time.Time) ([]core.CacheCallStat, error) {
	return nil, ErrNotBuilt
}
