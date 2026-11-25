// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The reuse lookups and the output expiry, built by evals task 11.

// FindReusable is built by evals task 11.
func (s *PG) FindReusable(ctx context.Context, k core.EvalKeys, project string, key core.ReuseKey) (*core.EvalResult, error) {
	return nil, ErrNotBuilt
}

// FindVerdict is built by evals task 11.
func (s *PG) FindVerdict(ctx context.Context, k core.EvalKeys, project string, key core.VerdictKey) ([]core.Score, error) {
	return nil, ErrNotBuilt
}

// ExpireOutputs is built by evals task 11.
func (s *PG) ExpireOutputs(ctx context.Context, now time.Time) (deleted int64, err error) {
	return 0, ErrNotBuilt
}
