// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B planner's baseline: one call metric's per-unit sums over an operation's recent rows.

// planRowsSQL picks the planner's rows for callsSQL: any experiment's or none, of one operation, since a time,
// of one variant or all. The arguments are the project, the operation, the start of the window and the variant
// ("" for every variant).
const planRowsSQL = `project = $1 AND operation = $2 AND started_at >= $3 AND ($4::text = '' OR variant = $4::text)`

// planSQL is the rest of the planner's query (spec section 11), after callsSQL over planRowsSQL: the rows
// armSumsSQL reads, with any experiment, one operation and a time range instead of one phase, and the same
// per-unit sums. %[1]s and %[2]s are the metric's numerator and denominator columns in u.
// TestPlanBaselineMatchesArmSums holds the two queries to the same sums.
//
//   - u: one line per unit, with no variant: with every variant read, a unit seen in two variants is still one
//     unit.
//
// The answer is one line: the units, the five sums of the metric, and the UTC days with a row.
const planSQL = `, u AS (
	SELECT unit,
		` + unitSumsSQL + `
	FROM c GROUP BY 1
)
SELECT count(*), coalesce(sum(%[1]s), 0)::float8, coalesce(sum(%[2]s), 0)::float8,
	coalesce(sum(%[1]s * %[1]s), 0)::float8, coalesce(sum(%[2]s * %[2]s), 0)::float8, coalesce(sum(%[1]s * %[2]s), 0)::float8,
	(SELECT count(DISTINCT date_trunc('day', started_at AT TIME ZONE 'UTC')) FROM r)
FROM u`

// PlanBaseline answers the per-unit sums of metric m over the operation's rows since in.Since (only
// in.Variant's when set), and the UTC calendar days with a row. It runs one statement in a read-only
// transaction under the reports' 60-second statement timeout; running past it answers core.ErrReportTimeout.
// An unknown unit, or a metric naming an unknown unit column, answers core.ErrInvalid before any query.
func (s *PG) PlanBaseline(ctx context.Context, project string, in core.ABPlanInput, m core.MetricPair) (core.MetricSums, int, error) {
	ukey, ok := unitKeys[in.Unit]
	if !ok {
		return core.MetricSums{}, 0, core.Errorf(core.ErrInvalid, "unit must be unit, tenant, entity or call, got %q", in.Unit)
	}
	num, okNum := unitColumns[m.Num]
	den, okDen := unitColumns[m.Den]
	if !okNum || !okDen {
		return core.MetricSums{}, 0, core.Errorf(core.ErrInvalid, "metric %s reads a unit column that does not exist: %q / %q", m.Name, m.Num, m.Den)
	}
	query := callsSQL(ukey, planRowsSQL, "") + fmt.Sprintf(planSQL, num, den)

	var sums core.MetricSums
	var days int
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+reportTimeout+"'"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, query, project, in.Operation, in.Since, in.Variant).
			Scan(&sums.N, &sums.SumX, &sums.SumY, &sums.SumXX, &sums.SumYY, &sums.SumXY, &days)
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
			return core.MetricSums{}, 0, fmt.Errorf("%w: plan of operation %s", core.ErrReportTimeout, in.Operation)
		}
		return core.MetricSums{}, 0, fmt.Errorf("plan baseline of operation %s: %w", in.Operation, err)
	}
	return sums, days, nil
}
