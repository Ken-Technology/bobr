// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// The ingest funnel's counts: one row per project, UTC day and outcome of POST /otlp/v1/traces.

// AddIngestStats adds counts to the project's funnel for the UTC day of day, in one statement. An empty
// map writes nothing.
func (s *PG) AddIngestStats(ctx context.Context, project string, day time.Time, counts map[string]int64) error {
	if len(counts) == 0 {
		return nil
	}
	outcomes := make([]string, 0, len(counts))
	ns := make([]int64, 0, len(counts))
	for o, n := range counts {
		outcomes = append(outcomes, o)
		ns = append(ns, n)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ingest_stats (project, day, outcome, count)
		SELECT $1, $2::date, o.outcome, o.n FROM unnest($3::text[], $4::bigint[]) AS o(outcome, n)
		ON CONFLICT (project, day, outcome) DO UPDATE SET count = ingest_stats.count + EXCLUDED.count`,
		project, utcDay(day), outcomes, ns)
	return err
}

// IngestStats returns the project's funnel for the UTC day of day: a count per outcome, and an empty map
// for a day with no rows.
func (s *PG) IngestStats(ctx context.Context, project string, day time.Time) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT outcome, count FROM ingest_stats WHERE project = $1 AND day = $2::date`,
		project, utcDay(day))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var outcome string
		var n int64
		if err := rows.Scan(&outcome, &n); err != nil {
			return nil, err
		}
		out[outcome] = n
	}
	return out, rows.Err()
}

// utcDay is the UTC date of t as YYYY-MM-DD, which Postgres reads as a date whatever the session's time zone.
func utcDay(t time.Time) string { return t.UTC().Format(time.DateOnly) }
