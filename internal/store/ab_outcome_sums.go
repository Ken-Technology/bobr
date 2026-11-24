// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's outcome sums of one phase. The method answers ErrNotBuilt until task 09 merges.
// Task 09 replaces each body; keep the exported signatures.

// OutcomeSums answers each unit of the phase with outcome name (task 09).
func (s *PG) OutcomeSums(ctx context.Context, project string, q core.SumsQuery, name string) ([]core.UnitOutcome, error) {
	return nil, ErrNotBuilt
}
