// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The sync and flex executor's store: one row of a chunk read and moved at a time, by compare-and-set on its state
// and its chunk (core.BatchExecStore).

func (s *PG) ExecRowRunning(ctx context.Context, jobID string, seq int64, chunkID string) (bool, error) {
	if !isUUID(jobID) || !isUUID(chunkID) {
		return false, nil
	}
	// The executor reads this as each call starts, so it stamps updated_at: RequeueStaleRows measures a row left
	// running from it, and a call (10 minutes at most) ends well inside that bound, so one in flight is never taken.
	var ok bool
	err := s.pool.QueryRow(ctx, `UPDATE batch_rows r SET updated_at = now() FROM batch_jobs j
		WHERE j.id = r.job_id AND r.job_id = $1 AND r.seq = $2 AND r.state = 'running' AND r.chunk_id = $3::uuid
			AND j.state = 'running'
		RETURNING true`, jobID, seq, chunkID).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

func (s *PG) ExecMoveRow(ctx context.Context, jobID, chunkID string, seq int64, moves []core.RowMove) (bool, error) {
	if !isUUID(jobID) {
		return false, jobNotFound(jobID)
	}
	if !isUUID(chunkID) || len(moves) == 0 {
		return false, nil
	}
	var moved bool
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		moved = false
		// The job's row first, as every row move locks it, so two writers of one job never deadlock.
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM batch_rows WHERE job_id = $1 AND seq = $2 AND state = 'running' AND chunk_id = $3::uuid
			FOR UPDATE`, jobID, seq, chunkID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, m := range moves {
			m.Seq = seq
			if _, err := moveRows(ctx, tx, jobID, []core.RowMove{m}, true); err != nil {
				return err
			}
		}
		moved = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return moved, nil
}
