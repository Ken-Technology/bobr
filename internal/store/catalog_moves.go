// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Moves and notices: the catalog store methods task 03 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) AddMove(ctx context.Context, m core.Move) (core.Move, error) {
	return core.Move{}, ErrNotBuilt
}

func (s *PG) ListMoves(ctx context.Context, project, family string) ([]core.Move, error) {
	return nil, ErrNotBuilt
}

func (s *PG) UpdateMove(ctx context.Context, m core.Move) error {
	return ErrNotBuilt
}

func (s *PG) AddNotice(ctx context.Context, n core.Notice) (core.Notice, error) {
	return core.Notice{}, ErrNotBuilt
}

func (s *PG) HasNotice(ctx context.Context, project, typ, subject string) (bool, error) {
	return false, ErrNotBuilt
}
