// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 12 replaces these stubs.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ActiveCachePlans is a stub: it answers ErrNotBuilt until cache task 12 merges.
func (s *PG) ActiveCachePlans(ctx context.Context) ([]core.CachePlanRecord, error) {
	return nil, ErrNotBuilt
}
