// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Catalog history: the catalog store methods task 14 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) AddHistory(ctx context.Context, runID int64, changes []core.CatalogChange) error {
	return ErrNotBuilt
}

func (s *PG) History(ctx context.Context, q core.HistoryQuery) ([]core.CatalogChange, error) {
	return nil, ErrNotBuilt
}
