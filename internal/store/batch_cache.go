// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What the plan's cache estimate reads: the first rows of a job that still hold their request text.

// SampleRequests adds up the first limit rows' bytes in the query, so a row past maxBytes never leaves the
// database.
func (s *PG) SampleRequests(ctx context.Context, project, jobID string, limit int, maxBytes int64) ([]core.BatchRow, error) {
	out := []core.BatchRow{}
	if !isUUID(jobID) || limit <= 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT seq, id, request FROM (
			SELECT seq, id, request, sum(bytes) OVER (ORDER BY seq) AS upto FROM (
				SELECT r.seq, r.id::text AS id, r.request, r.bytes FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id
				WHERE j.project = $1 AND r.job_id = $2 AND r.request IS NOT NULL ORDER BY r.seq LIMIT $3) f) s
		WHERE upto <= $4 ORDER BY seq`, project, jobID, limit, maxBytes)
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
