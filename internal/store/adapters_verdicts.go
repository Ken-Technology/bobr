// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// InsertVerdicts, ListVerdicts and SweepVerdicts are task 06's. Until it merges they answer ErrNotBuilt.

// InsertVerdicts writes verdict rows and adds them to verdict_daily. Task 06 builds it.
func (s *PG) InsertVerdicts(ctx context.Context, rows []core.VerdictRow) error { return ErrNotBuilt }

// ListVerdicts returns a call's verdict rows. Task 06 builds it.
func (s *PG) ListVerdicts(ctx context.Context, project, callID string) ([]core.VerdictRow, error) {
	return nil, ErrNotBuilt
}

// SweepVerdicts deletes expired verdict rows and old rollup rows. Task 06 builds it.
func (s *PG) SweepVerdicts(ctx context.Context, now time.Time) (int64, error) { return 0, ErrNotBuilt }
