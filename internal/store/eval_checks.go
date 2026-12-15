// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// runCheckTotalsSQL sums a run's scores by candidate and check. per_case is one row per candidate, case and check:
// the mean of its scored values over the case's repeats (null when none scored) and whether any repeat was a grader
// error. The outer query counts, per candidate and check, the cases with a value, those at least $3, those with a
// grader error, and the mean of the case values.
const runCheckTotalsSQL = `
WITH per_case AS (
  SELECT r.candidate, r.case_id, s.name, s.criterion, s.source,
         avg(s.value) FILTER (WHERE s.state = 'scored' AND s.value IS NOT NULL) AS value,
         bool_or(s.state = 'grader_error') AS grader_error
  FROM eval_results r
  JOIN eval_scores s ON s.result_id = r.id AND s.project = r.project
  WHERE r.project = $1 AND r.run_id = $2
  GROUP BY r.candidate, r.case_id, s.name, s.criterion, s.source
)
SELECT candidate, name, criterion, source,
       count(value) AS cases,
       count(*) FILTER (WHERE value >= $3) AS passed,
       count(*) FILTER (WHERE grader_error) AS errors,
       avg(value) AS mean
FROM per_case
GROUP BY candidate, name, criterion, source
ORDER BY candidate COLLATE "C", name COLLATE "C", criterion COLLATE "C", source COLLATE "C"`

// RunCheckTotals answers the run's scores summed by candidate and check (see core.RunCheckReader).
func (s *PG) RunCheckTotals(ctx context.Context, project, runID string, itemPass float64) ([]core.RunCheckTotal, error) {
	if !core.ValidID(runID) {
		return nil, nil
	}
	rows, _ := s.pool.Query(ctx, runCheckTotalsSQL, project, runID, itemPass)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.RunCheckTotal, error) {
		var t core.RunCheckTotal
		err := row.Scan(&t.Candidate, &t.Name, &t.Criterion, &t.Source, &t.Cases, &t.Passed, &t.Errors, &t.Mean)
		return t, err
	})
}
