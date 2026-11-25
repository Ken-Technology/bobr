// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The label queue, built by evals task 14.

// EnqueueLabels is built by evals task 14.
func (s *PG) EnqueueLabels(ctx context.Context, items []core.LabelItem) (added int, err error) {
	return 0, ErrNotBuilt
}

// NextLabel is built by evals task 14.
func (s *PG) NextLabel(ctx context.Context, project, rubric, person string, lock time.Duration) (*core.LabelItem, error) {
	return nil, ErrNotBuilt
}

// SubmitLabel is built by evals task 14.
func (s *PG) SubmitLabel(ctx context.Context, k core.EvalKeys, project, itemID string, scores []core.Score, example *core.Case, a core.Audit) (*core.LabelItem, error) {
	return nil, ErrNotBuilt
}

// SkipLabel is built by evals task 14.
func (s *PG) SkipLabel(ctx context.Context, project, itemID, person string) error { return ErrNotBuilt }

// LabelQueues is built by evals task 14.
func (s *PG) LabelQueues(ctx context.Context, project string) ([]core.LabelQueue, error) {
	return nil, ErrNotBuilt
}
