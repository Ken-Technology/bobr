// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// The test spend counters, built by evals task 08.

// OpenTestRun is built by evals task 08.
func (s *PG) OpenTestRun(ctx context.Context, project, run string, capUSD float64) error {
	return ErrNotBuilt
}

// Reserve is built by evals task 08.
func (s *PG) Reserve(ctx context.Context, project, run string, day time.Time, estUSD, runCapUSD, dailyCapUSD, playgroundCapUSD float64) (refusedBy string, err error) {
	return "", ErrNotBuilt
}

// Settle is built by evals task 08.
func (s *PG) Settle(ctx context.Context, project, run string, day time.Time, estUSD, costUSD float64) error {
	return ErrNotBuilt
}

// CloseTestRun is built by evals task 08.
func (s *PG) CloseTestRun(ctx context.Context, project, run string) error { return ErrNotBuilt }

// DaySpent is built by evals task 08.
func (s *PG) DaySpent(ctx context.Context, project string, day time.Time) (spentUSD, reservedUSD float64, err error) {
	return 0, 0, ErrNotBuilt
}
