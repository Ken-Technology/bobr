// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The 7-day move measure: the moves whose measure is due.

// DueMeasures answers the moves of every project that are still moved, not measured yet and made at or before
// createdBefore, by id, at most limit (1 to 100). It claims nothing: the measure job runs in one process at a time,
// and a measured move has measured set.
func (s *PG) DueMeasures(ctx context.Context, createdBefore time.Time, limit int) ([]core.Move, error) {
	if limit < 1 || limit > 100 {
		return nil, core.Errorf(core.ErrInvalid, "DueMeasures needs a limit of 1 to 100, not %d", limit)
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+moveColumns+` FROM family_moves
		WHERE status = 'moved' AND measured IS NULL AND created_at <= $1
		ORDER BY id LIMIT $2`, createdBefore, limit)
	moves, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Move, error) { return scanMove(row) })
	if err != nil {
		return nil, err
	}
	if moves == nil {
		moves = []core.Move{}
	}
	return moves, nil
}
