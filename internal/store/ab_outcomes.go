// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's outcomes, the business results apps report per unit. Each method answers
// ErrNotBuilt until task 08 merges. Task 08 replaces each body; keep the exported signatures.

// InsertOutcomes writes outcomes, skipping repeats of an external id (task 08).
func (s *PG) InsertOutcomes(ctx context.Context, project string, outcomes []core.Outcome) (inserted, duplicates int64, err error) {
	return 0, 0, ErrNotBuilt
}

// ListOutcomes answers one page of outcomes and the next cursor (task 08).
func (s *PG) ListOutcomes(ctx context.Context, project string, f core.OutcomeFilter) ([]core.Outcome, string, error) {
	return nil, "", ErrNotBuilt
}
