// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// historyWriteTimeout is the longest a run's history write may take once the caller has gone.
const historyWriteTimeout = 30 * time.Second

// recordHistory keeps a written run's changes as catalog history, field by field. The runner calls it only for
// a run that wrote its batch, and logs an error it answers at warning: a history write never fails the run.
// The batch is already written, so the history is written even when the caller has gone, as the run's end is.
func (s *Service) recordHistory(ctx context.Context, run core.CatalogRun, diff core.CatalogDiff) error {
	if len(diff.Changes) == 0 {
		return nil
	}
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyWriteTimeout)
	defer cancel()
	return s.store.AddHistory(hctx, run.ID, diff.Changes)
}
