// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 05 replaces these stubs.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListCacheSlots is a stub: it answers ErrNotBuilt until cache task 05 merges.
func (s *PG) ListCacheSlots(ctx context.Context, project, scope string, baseKey []byte) ([]core.CacheEntry, error) {
	return nil, ErrNotBuilt
}
