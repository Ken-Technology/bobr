// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// recordHistory keeps a written run's changes as catalog history, field by field. The runner calls it only for
// a run that wrote its batch, and logs an error it answers at warning: a history write never fails the run.
func (s *Service) recordHistory(ctx context.Context, run core.CatalogRun, diff core.CatalogDiff) error {
	if len(diff.Changes) == 0 {
		return nil
	}
	return s.store.AddHistory(ctx, run.ID, diff.Changes)
}
