// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scores apps post on calls, built by evals task 22.

// UpsertCallScores is built by evals task 22.
func (s *PG) UpsertCallScores(ctx context.Context, k core.EvalKeys, scores []core.Score) (upserted int, err error) {
	return 0, ErrNotBuilt
}

// ListCallScores is built by evals task 22.
func (s *PG) ListCallScores(ctx context.Context, k core.EvalKeys, project, callID string) ([]core.Score, error) {
	return nil, ErrNotBuilt
}
