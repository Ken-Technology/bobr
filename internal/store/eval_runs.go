// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Runs, results and scores, built by evals task 04.

// CreateRun is built by evals task 04.
func (s *PG) CreateRun(ctx context.Context, r *core.EvalRun) error { return ErrNotBuilt }

// GetEvalRun is built by evals task 04.
func (s *PG) GetEvalRun(ctx context.Context, project, id string) (*core.EvalRun, error) {
	return nil, ErrNotBuilt
}

// ListEvalRuns is built by evals task 04.
func (s *PG) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) (runs []core.EvalRun, nextCursor string, err error) {
	return nil, "", ErrNotBuilt
}

// UpdateRun is built by evals task 04.
func (s *PG) UpdateRun(ctx context.Context, r *core.EvalRun, ifStatus ...string) error {
	return ErrNotBuilt
}

// PutResults is built by evals task 04.
func (s *PG) PutResults(ctx context.Context, k core.EvalKeys, results []core.EvalResult) (inserted int, err error) {
	return 0, ErrNotBuilt
}

// ListResults is built by evals task 04.
func (s *PG) ListResults(ctx context.Context, project string, f core.EvalResultFilter) (results []core.EvalResult, nextCursor string, err error) {
	return nil, "", ErrNotBuilt
}

// GetResult is built by evals task 04.
func (s *PG) GetResult(ctx context.Context, k core.EvalKeys, project, id string) (*core.EvalResult, error) {
	return nil, ErrNotBuilt
}

// PutScores is built by evals task 04.
func (s *PG) PutScores(ctx context.Context, k core.EvalKeys, scores []core.Score) error {
	return ErrNotBuilt
}

// ListScores is built by evals task 04.
func (s *PG) ListScores(ctx context.Context, k core.EvalKeys, project string, f core.ScoreFilter) ([]core.Score, error) {
	return nil, ErrNotBuilt
}
