// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The ledger. A later task replaces this file whole.

// InsertCalls is not built yet.
func (s *PG) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	return 0, ErrNotBuilt
}

// GetCall is not built yet.
func (s *PG) GetCall(ctx context.Context, project, id string) (*core.CallRow, error) {
	return nil, ErrNotBuilt
}

// ListCalls is not built yet.
func (s *PG) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	return nil, "", ErrNotBuilt
}
