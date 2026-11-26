// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What explain reads that no other batch method does: one row of a job by its custom_id.

func (s *PG) BatchRowRef(ctx context.Context, project, jobID, customID string) (string, string, bool, error) {
	notStored := core.Errorf(core.ErrNotFound, "row %s is not in batch job %s", customID, jobID)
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
