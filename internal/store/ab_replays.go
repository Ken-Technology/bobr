// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's replays of a phase. Each method answers ErrNotBuilt until task 18 merges.
// Task 18 replaces each body; keep the exported signatures.

// SaveReplay records that run runID replayed a phase (task 18).
func (s *PG) SaveReplay(ctx context.Context, project, experiment string, phase int, runID, dataset string) error {
	return ErrNotBuilt
}

// LatestReplay answers the newest replay of a phase (task 18).
func (s *PG) LatestReplay(ctx context.Context, project, experiment string, phase int) (*core.ReplaySummary, error) {
	return nil, ErrNotBuilt
}
