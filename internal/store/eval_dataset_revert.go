// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RevertDataset is built by evals task 12.
func (s *PG) RevertDataset(ctx context.Context, project, dataset string, to time.Time, a core.Audit, dryRun bool) (core.CaseCounts, *core.Change, error) {
	return core.CaseCounts{}, nil, ErrNotBuilt
}
