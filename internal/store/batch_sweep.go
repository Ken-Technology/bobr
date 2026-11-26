// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Batch retention (task 19): the deletes the Cleaner step runs. None of them moves a job, chunk or row to another
// state, and none touches calls.

func (s *PG) SetBatchResultsExpiry(ctx context.Context, project string, days int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE batch_jobs SET results_expire_at = ended_at + make_interval(days => $2)
		WHERE project = $1 AND ended_at IS NOT NULL AND results_expire_at IS NULL`, project, days)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// DeleteExpiredBatchRows also sets bytes to 0 on the jobs it deleted rows of: their stored text is going, and
// BatchUsage sums that counter. An ended job with no results_expire_at (its project had no snapshot when the
// sweep set expiries) expires 30 days after it ended, the most results_days allows.
func (s *PG) DeleteExpiredBatchRows(ctx context.Context, now time.Time, limit int) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `WITH gone AS (
			DELETE FROM batch_rows WHERE (job_id, seq) IN (
				SELECT r.job_id, r.seq FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id
				WHERE j.ended_at IS NOT NULL AND coalesce(j.results_expire_at, j.ended_at + interval '30 days') <= $1
				LIMIT $2)
			RETURNING job_id),
		emptied AS (
			UPDATE batch_jobs SET bytes = 0 WHERE id IN (SELECT job_id FROM gone) AND bytes <> 0)
		SELECT count(*) FROM gone`, now, limit).Scan(&n)
	return n, err
}

func (s *PG) DeleteOldBatchJobs(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	var n int64
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text FROM batch_jobs WHERE ended_at < $1 ORDER BY ended_at LIMIT $2
			FOR UPDATE SKIP LOCKED`, cutoff, limit)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(ids) == 0 {
			return err
		}
		// Every table here references batch_jobs ON DELETE CASCADE and none references another, so any order
		// works; the explicit deletes keep this right if a cascade is ever dropped.
		for _, table := range []string{"batch_events", "batch_rows", "batch_chunks"} {
			if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE job_id = ANY($1::uuid[])`, ids); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM batch_jobs WHERE id = ANY($1::uuid[])`, ids); err != nil {
			return err
		}
		n = int64(len(ids))
		return nil
	})
	return n, err
}

func (s *PG) SweepableBatchChunks(ctx context.Context, project, vendor string, cutoff time.Time, limit int) ([]core.BatchChunk, error) {
	states := []string{string(core.ChunkEnded), string(core.ChunkFailed), string(core.ChunkAbandoned)}
	rows, err := s.pool.Query(ctx, `SELECT `+chunkColumns+` FROM batch_chunks
		WHERE project = $1 AND vendor = $2 AND state = ANY($3) AND cardinality(vendor_files) > 0
			AND coalesce(submitted_at, created_at) < $4
		ORDER BY coalesce(submitted_at, created_at), id LIMIT $5`, project, vendor, states, cutoff, limit)
	if err != nil {
		return nil, err
	}
	return collectChunks(rows)
}

func (s *PG) ClearBatchChunkFiles(ctx context.Context, chunkID string, files []string) (bool, error) {
	if !isUUID(chunkID) {
		return false, nil
	}
	if files == nil {
		files = []string{} // NULL would match nothing
	}
	tag, err := s.pool.Exec(ctx, `UPDATE batch_chunks SET vendor_files = '{}' WHERE id = $1 AND vendor_files = $2`, chunkID, files)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
