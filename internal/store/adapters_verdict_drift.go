// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListVerdictDaily returns the verdict_daily rows f picks. Task 21 builds it; until it merges it answers ErrNotBuilt.
func (s *PG) ListVerdictDaily(ctx context.Context, f core.VerdictFilter) ([]core.VerdictDaily, error) {
	return nil, ErrNotBuilt
}
