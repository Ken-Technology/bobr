// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's score sums of one phase. The method answers ErrNotBuilt until task 17 merges.
// Task 17 replaces each body; keep the exported signatures.

// ScoreSums answers each unit's scores of name on the phase's calls (task 17).
func (s *PG) ScoreSums(ctx context.Context, project string, q core.SumsQuery, name string) ([]core.UnitScore, error) {
	return nil, ErrNotBuilt
}
