// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The eval store: core.EvalStore on *PG, one file per area. Each method answers its zero values and
// ErrNotBuilt until the evals task its comment names builds it.
//
// Not yet asserted (var _ core.EvalStore = (*PG)(nil)): core.RunStore's GetRun, ListRuns and Heartbeat
// share their names with the catalog's GetRun and ListRuns and the budgets' Heartbeat, with other
// signatures, so *PG cannot hold both. eval_runs.go and eval_leases.go stub them as GetEvalRun,
// ListEvalRuns and HeartbeatRun until internal/core/eval.go settles their names.

// Datasets and their cases, built by evals task 03.

// CreateDataset is built by evals task 03.
func (s *PG) CreateDataset(ctx context.Context, project string, d core.Dataset, a core.Audit, dryRun bool) (*core.Dataset, *core.Change, error) {
	return nil, nil, ErrNotBuilt
}

// GetDataset is built by evals task 03.
func (s *PG) GetDataset(ctx context.Context, project, name string) (*core.Dataset, error) {
	return nil, ErrNotBuilt
}

// ListDatasets is built by evals task 03.
func (s *PG) ListDatasets(ctx context.Context, project string) ([]core.Dataset, error) {
	return nil, ErrNotBuilt
}

// DeleteDataset is built by evals task 03.
func (s *PG) DeleteDataset(ctx context.Context, project, name string, a core.Audit, dryRun bool) (*core.Change, error) {
	return nil, ErrNotBuilt
}

// PutCases is built by evals task 03.
func (s *PG) PutCases(ctx context.Context, k core.EvalKeys, project, dataset string, cases []core.Case, a core.Audit, dryRun bool) (core.CaseCounts, *core.Change, error) {
	return core.CaseCounts{}, nil, ErrNotBuilt
}

// ListCases is built by evals task 03.
func (s *PG) ListCases(ctx context.Context, k core.EvalKeys, project, dataset string, f core.CaseFilter) (cases []core.Case, nextCursor string, err error) {
	return nil, "", ErrNotBuilt
}

// DeleteCase is built by evals task 03.
func (s *PG) DeleteCase(ctx context.Context, project, dataset, id string, a core.Audit, dryRun bool) (*core.Change, error) {
	return nil, ErrNotBuilt
}
