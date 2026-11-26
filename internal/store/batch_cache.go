// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What the plan's cache estimate reads: the first rows of a job that still hold their request text.

func (s *PG) SampleRequests(ctx context.Context, project, jobID string, limit int) ([]core.BatchRow, error) {
	out := []core.BatchRow{}
	if !isUUID(jobID) || limit <= 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT r.seq, r.id::text, r.request FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id
		WHERE j.project = $1 AND r.job_id = $2 AND r.request IS NOT NULL ORDER BY r.seq LIMIT $3`, project, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r := core.BatchRow{JobID: jobID}
		if err := rows.Scan(&r.Seq, &r.ID, &r.Request); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
