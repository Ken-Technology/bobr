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
		WHERE id = $1 AND state = 'submitting'
			AND NOT EXISTS (SELECT 1 FROM batch_chunks o WHERE o.vendor_batch_id = $2 AND o.id <> $1)`, chunkID, ref.ID, files, now)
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

// msgOutOfAttempts is the error of a row left running that has had core.BatchMaxAttempts attempts: the planner
// never takes it again, so it fails instead of going back to the queue. A limited refusal in its attempt log is
// not one, as the planner counts (internal/batch/attempts.go): bobr's own limiter refused it with nothing sent.
const msgOutOfAttempts = "the row's last attempt never finished, and the row has had every attempt it may take"

// requeueStaleRows is the statement of RequeueStaleRows, with its arguments. It reads the rows through the job's
// live sync and flex chunks, by the batch_chunks_job and batch_rows_chunk indexes: a running row is always in a
// chunk (CreateChunk puts it there), and a job's batch-lane rows stay running for a whole vendor window, so a
// read by job and state would read every one of them each round. Each moved row answers its new state, whether
// its call has an ok ledger row, and the chunk it was in. A row's placed attempts are its attempts less the limited
// refusals of its attempt log, the planner's count, so a row put back in the queue is one the planner places.
func requeueStaleRows(project, jobID string, before time.Time) (string, []any) {
	return `UPDATE batch_rows r SET
			state = CASE WHEN s.placed >= $5 THEN 'failed' ELSE 'queued' END,
			chunk_id = CASE WHEN s.placed >= $5 THEN r.chunk_id END,
			attempts = s.attempts,
			error_kind = CASE WHEN s.placed >= $5 THEN $6 ELSE r.error_kind END,
			error_message = CASE WHEN s.placed >= $5 THEN $7 ELSE r.error_message END,
			updated_at = now()
		FROM (SELECT a.*, a.attempts - a.refusals AS placed FROM (SELECT b.seq, b.chunk_id,
				greatest(b.attempts, coalesce((SELECT max(c.attempt) FROM calls c WHERE c.call_id = b.id AND c.project = $2), 0)) AS attempts,
				(SELECT count(*) FROM jsonb_array_elements(b.attempt_log) l
					WHERE l->>'error_kind' = $8 AND coalesce(l->>'http_status', '0') = '0') AS refusals,
				EXISTS (SELECT 1 FROM calls c WHERE c.call_id = b.id AND c.project = $2 AND c.status = 'ok') AS ok
			FROM batch_rows b
			WHERE b.chunk_id IN (SELECT id FROM batch_chunks WHERE job_id = $1 AND lane <> 'batch' AND state IN ('planned', 'running'))
				AND b.job_id = $1 AND b.state = 'running' AND b.lane = ANY($4) AND b.updated_at < $3) a) s
		WHERE r.job_id = $1 AND r.seq = s.seq AND r.state = 'running'
		RETURNING r.state, s.ok, s.chunk_id::text`,
		[]any{jobID, project, before, []string{core.LaneSync, core.LaneFlex}, core.BatchMaxAttempts, string(core.ErrTimeout), msgOutOfAttempts,
			string(core.ErrLimited)}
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
		sql, args := requeueStaleRows(project, jobID, before)
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		failed := 0
		chunks := map[string]bool{}
		for rows.Next() {
			var state, chunk string
			var ok bool
			if err := rows.Scan(&state, &ok, &chunk); err != nil {
				rows.Close()
				return err
			}
			chunks[chunk] = true
			if state == string(core.RowFailed) {
				failed++
				continue
			}
			requeued++
			if ok {
				answered++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if n := int64(requeued + failed); n > 0 {
			args := []any{jobID}
			adds := []jsonAdd{{[]string{string(core.RowRunning)}, -n}}
			if requeued > 0 {
				adds = append(adds, jsonAdd{[]string{string(core.RowQueued)}, int64(requeued)})
			}
			if failed > 0 {
				adds = append(adds, jsonAdd{[]string{string(core.RowFailed)}, int64(failed)})
			}
			if _, err := tx.Exec(ctx, `UPDATE batch_jobs SET counts = `+jsonAddExpr("counts", adds, &args)+` WHERE id = $1`, args...); err != nil {
				return err
			}
		}
		// A sync or flex chunk left running with no row running in it ends, so it holds no cancel: one whose rows
		// this pass moved, and one sent before the bound whose rows a dead process finished but never ended.
		ids := make([]string, 0, len(chunks))
		for id := range chunks {
			ids = append(ids, id)
		}
		_, err = tx.Exec(ctx, `UPDATE batch_chunks c SET state = 'ended', ended_at = now()
			WHERE c.job_id = $1 AND c.state = 'running' AND c.lane <> 'batch'
				AND (c.id = ANY($2::uuid[]) OR coalesce(c.submitted_at, c.created_at) < $3)
				AND NOT EXISTS (SELECT 1 FROM batch_rows r WHERE r.chunk_id = c.id AND r.state = 'running')`, jobID, ids, before)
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
		// The job's row lock first, then the chunk's: the store's order, so no other writer of the job deadlocks.
		var jobID string
		err := tx.QueryRow(ctx, `SELECT job_id::text FROM batch_chunks WHERE id = $1 AND project = $2`, chunkID, project).Scan(&jobID)
		if errors.Is(err, pgx.ErrNoRows) {
			return chunkNotFound(chunkID)
		}
		if err != nil {
			return err
		}
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		c, err := scanChunk(tx.QueryRow(ctx, `SELECT `+chunkColumns+` FROM batch_chunks WHERE id = $1 FOR UPDATE`, chunkID))
		if err != nil {
			return err // a chunk is deleted only with its job, whose row this transaction holds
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
