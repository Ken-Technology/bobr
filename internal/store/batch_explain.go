// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What explain reads that no other batch method does: a job's oldest events and chunks up to a limit, so a job
// with very many is never read whole, and one row of a job by its custom_id.

// FirstBatchEvents answers the job's oldest events in id order, at most limit (every one when limit is 0); a job of
// another project has none.
func (s *PG) FirstBatchEvents(ctx context.Context, project, jobID string, limit int) ([]core.BatchEvent, error) {
	return s.batchEvents(ctx, project, jobID, limit)
}

// FirstChunks answers the job's oldest chunks, by created_at then id as ListChunks orders them, at most limit
// (every one when limit is 0); a job of another project has none.
func (s *PG) FirstChunks(ctx context.Context, project, jobID string, limit int) ([]core.BatchChunk, error) {
	if !isUUID(jobID) {
		return []core.BatchChunk{}, nil
	}
	q := `SELECT ` + chunkColumns + ` FROM batch_chunks WHERE project = $1 AND job_id = $2 ORDER BY created_at, id`
	args := []any{project, jobID}
	if limit > 0 {
		q += ` LIMIT $3`
		args = append(args, limit)
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return collectChunks(rows)
}

// BatchRowRef answers the id (its call id) and state of the job's row with customID. A row that is not stored
// answers an error wrapping core.ErrNotFound, "row <custom_id> is not in job <id>" as explain words it, with
// expired true when the job's results have expired (results_expire_at at or before now), so its rows were
// deleted. Another project's job, or a job id that is no UUID, is not found and never expired.
func (s *PG) BatchRowRef(ctx context.Context, project, jobID, customID string) (string, string, bool, error) {
	notStored := core.Errorf(core.ErrNotFound, "row %s is not in job %s", customID, jobID)
	if !isUUID(jobID) {
		return "", "", false, notStored
	}
	var rowID, state string
	err := s.pool.QueryRow(ctx, `SELECT r.id::text, r.state FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id
		WHERE j.project = $1 AND r.job_id = $2 AND r.custom_id = $3`, project, jobID, customID).Scan(&rowID, &state)
	if err == nil {
		return rowID, state, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, err
	}
	var expired bool
	err = s.pool.QueryRow(ctx, `SELECT results_expire_at IS NOT NULL AND results_expire_at <= now() FROM batch_jobs
		WHERE project = $1 AND id = $2`, project, jobID).Scan(&expired)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, err
	}
	return "", "", expired, notStored
}
