// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The batch recovery store: chunks left submitting found again or sent again, sync and flex rows a dead process
// left running queued again, and abandoned vendor batches polled again. Every move is a compare-and-set.

func (s *PG) StaleSubmitting(ctx context.Context, jobID string, before time.Time) ([]core.BatchChunk, error) {
	if !isUUID(jobID) {
		return []core.BatchChunk{}, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+chunkColumns+` FROM batch_chunks
		WHERE job_id = $1 AND state = 'submitting' AND coalesce(submitted_at, created_at) < $2
		ORDER BY created_at, id`, jobID, before)
	if err != nil {
		return nil, err
	}
	return collectChunks(rows)
}

func (s *PG) AdoptChunk(ctx context.Context, chunkID string, ref core.VendorBatchRef, now time.Time) (bool, error) {
	if !isUUID(chunkID) {
		return false, chunkNotFound(chunkID)
	}
	files := ref.Files
	if files == nil {
		files = []string{}
	}
	return s.chunkCAS(ctx, `UPDATE batch_chunks SET state = 'running', vendor_batch_id = $2, vendor_files = $3,
			submitted_at = coalesce(submitted_at, $4), next_poll_at = $4, poll_lease_until = NULL
		WHERE id = $1 AND state = 'submitting'`, chunkID, ref.ID, files, now)
}

func (s *PG) ResetChunk(ctx context.Context, chunkID string) (bool, error) {
	if !isUUID(chunkID) {
		return false, chunkNotFound(chunkID)
	}
	// created_at moves to now: 04 marks a submit's start only by the chunk's created_at, so without it the next
	// submit of this chunk would count as stale at once, and a lookup could miss a batch that submit is making.
	return s.chunkCAS(ctx, `UPDATE batch_chunks SET state = 'planned', created_at = now(), submitted_at = NULL
		WHERE id = $1 AND state = 'submitting'`, chunkID)
}

// chunkCAS runs one compare-and-set update of a chunk and reports whether it moved.
func (s *PG) chunkCAS(ctx context.Context, sql string, args ...any) (bool, error) {
	moved := false
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, args...)
		moved = tag.RowsAffected() == 1
		return err
	})
	return moved, err
}

func (s *PG) RequeueStaleRows(ctx context.Context, project, jobID string, before time.Time) (requeued, answered int, err error) {
	if !isUUID(jobID) {
		return 0, 0, jobNotFound(jobID)
	}
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		requeued, answered = 0, 0
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE batch_rows r SET state = 'queued', chunk_id = NULL,
				attempts = greatest(r.attempts, coalesce(s.top, 0)), updated_at = now()
			FROM (SELECT b.seq, b.chunk_id,
					(SELECT max(c.attempt) FROM calls c WHERE c.call_id = b.id AND c.project = $2) AS top,
					EXISTS (SELECT 1 FROM calls c WHERE c.call_id = b.id AND c.project = $2 AND c.status = 'ok') AS ok
				FROM batch_rows b
				WHERE b.job_id = $1 AND b.state = 'running' AND b.lane = ANY($4) AND b.updated_at < $3) s
			WHERE r.job_id = $1 AND r.seq = s.seq AND r.state = 'running'
			RETURNING s.ok, coalesce(s.chunk_id::text, '')`,
			jobID, project, before, []string{core.LaneSync, core.LaneFlex})
		if err != nil {
			return err
		}
		chunks := map[string]bool{}
		for rows.Next() {
			var ok bool
			var chunk string
			if err := rows.Scan(&ok, &chunk); err != nil {
				rows.Close()
				return err
			}
			requeued++
			if ok {
				answered++
			}
			if chunk != "" {
				chunks[chunk] = true
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil || requeued == 0 {
			return err
		}
		args := []any{jobID}
		n := int64(requeued)
		counts := jsonAddExpr("counts", []jsonAdd{{[]string{string(core.RowRunning)}, -n}, {[]string{string(core.RowQueued)}, n}}, &args)
		if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET counts = `+counts+` WHERE id = $1`, args...); err != nil {
			return err
		}
		// The chunks those rows left: one with no row running any more ends, so a cancel is not held by it.
		ids := make([]string, 0, len(chunks))
		for id := range chunks {
			ids = append(ids, id)
		}
		_, err = tx.Exec(ctx, `UPDATE batch_chunks c SET state = 'ended', ended_at = now()
			WHERE c.id = ANY($1::uuid[]) AND c.state = 'running' AND c.lane <> 'batch'
				AND NOT EXISTS (SELECT 1 FROM batch_rows r WHERE r.chunk_id = c.id AND r.state = 'running')`, ids)
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return requeued, answered, nil
}

func (s *PG) RepollChunk(ctx context.Context, project, chunkID string, now time.Time, dryRun bool) (core.BatchChunk, error) {
	if !isUUID(chunkID) {
		return core.BatchChunk{}, chunkNotFound(chunkID)
	}
	var out core.BatchChunk
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		c, err := scanChunk(tx.QueryRow(ctx, `SELECT `+chunkColumns+` FROM batch_chunks WHERE id = $1 AND project = $2 FOR UPDATE`,
			chunkID, project))
		if errors.Is(err, pgx.ErrNoRows) {
			return chunkNotFound(chunkID)
		}
		if err != nil {
			return err
		}
		if (c.State != core.ChunkAbandoned && c.State != core.ChunkCanceling) || c.VendorBatchID == "" {
			return core.Errorf(core.ErrConflict,
				"chunk %s is %s; only an abandoned or canceling chunk with a vendor batch can be polled again", chunkID, c.State)
		}
		out = c
		if dryRun {
			return nil
		}
		out, err = scanChunk(tx.QueryRow(ctx, `UPDATE batch_chunks SET state = 'canceling', next_poll_at = $3,
				poll_lease_until = NULL, ended_at = NULL
			WHERE id = $1 AND state = $2 RETURNING `+chunkColumns, chunkID, string(c.State), now))
		if err != nil {
			return err // the chunk is locked: its state cannot have moved
		}
		_, err = tx.Exec(ctx, `UPDATE batch_jobs SET next_tick_at = $2 WHERE id = $1 AND state IN ('running', 'canceling')`,
			c.JobID, now)
		return err
	})
	if err != nil {
		return core.BatchChunk{}, err
	}
	return out, nil
}
