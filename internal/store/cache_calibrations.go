// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 17 owns this file: the cache_calibrations table, each vendor model's fitted replicas and stickiness.

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PutCacheCalibration inserts a fit and returns its id. c.ID is ignored.
func (s *PG) PutCacheCalibration(ctx context.Context, c core.CacheCalibration) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO cache_calibrations (project, vendor, vendor_model, replicas, stickiness, error, calls,
			window_start, window_end, computed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		c.Project, c.Vendor, c.VendorModel, c.Replicas, c.Stickiness, c.Error, c.Calls,
		c.WindowStart.UTC(), c.WindowEnd.UTC(), c.ComputedAt.UTC()).Scan(&id)
	if err != nil {
		return 0, pgError(err, "", "")
	}
	return id, nil
}

// ListCacheCalibrations reads the newest fit per vendor and vendor model of a project (by computed_at, then
// the higher id), sorted by vendor and vendor model, with times in UTC. No fits gives an empty slice.
func (s *PG) ListCacheCalibrations(ctx context.Context, project string) ([]core.CacheCalibration, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (vendor, vendor_model) id, project, vendor, vendor_model, replicas, stickiness, error, calls,
			window_start, window_end, computed_at
		FROM cache_calibrations WHERE project = $1
		ORDER BY vendor, vendor_model, computed_at DESC, id DESC`, project)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.CacheCalibration{}
	for rows.Next() {
		var c core.CacheCalibration
		if err := rows.Scan(&c.ID, &c.Project, &c.Vendor, &c.VendorModel, &c.Replicas, &c.Stickiness, &c.Error, &c.Calls,
			&c.WindowStart, &c.WindowEnd, &c.ComputedAt); err != nil {
			return nil, pgError(err, "", "")
		}
		c.WindowStart, c.WindowEnd, c.ComputedAt = c.WindowStart.UTC(), c.WindowEnd.UTC(), c.ComputedAt.UTC()
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}
