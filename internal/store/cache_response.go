// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 02 replaces these stubs.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// GetCacheEntry is a stub: it answers ErrNotBuilt until cache task 02 merges.
func (s *PG) GetCacheEntry(ctx context.Context, project, scope string, key []byte) (*core.CacheEntry, error) {
	return nil, ErrNotBuilt
}

// PutCacheEntries is a stub: it answers ErrNotBuilt until cache task 02 merges.
func (s *PG) PutCacheEntries(ctx context.Context, entries []core.CacheEntry) error {
	return ErrNotBuilt
}

// DeleteCacheEntry is a stub: it answers ErrNotBuilt until cache task 02 merges.
func (s *PG) DeleteCacheEntry(ctx context.Context, project string, key []byte) error {
	return ErrNotBuilt
}

// AddCacheHits is a stub: it answers ErrNotBuilt until cache task 02 merges.
func (s *PG) AddCacheHits(ctx context.Context, hits []core.CacheHitCount) error {
	return ErrNotBuilt
}
