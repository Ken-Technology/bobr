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

// planSQL is the planner's query (spec section 11). %[1]s is the ledger column of the unit key; %[2]s and %[3]s
// the metric's numerator and denominator columns in u. The arguments are the project, the operation, the start
// of the window and the variant ("" for every variant).
//
// It reads the rows armSumsSQL reads, with any experiment, one operation and a time range instead of one
// phase, and its c and u build the same per-call and per-unit columns. u has no variant: with every variant
// read, a unit seen in two variants is still one unit. TestPlanBaselineMatchesArmSums holds the two queries to
// the same sums.
//
//   - r: the rows that count: trusted gateway rows of the operation, with no run tag and no named variant.
//   - c: one line per call, over its attempts.
//   - u: one line per unit. A call with no unit key is a unit of its own.
//
// The answer is one line: the units, the five sums of the metric, and the UTC days with a row.
const planSQL = `
WITH r AS (
	SELECT call_id, started_at, status, stream, cost_usd, latency_ms, ttft_ms, cache_status,
		input_tokens, output_tokens, reasoning_tokens, cache_read_tokens, %[1]s AS ukey
	FROM calls
	WHERE project = $1 AND operation = $2 AND started_at >= $3 AND ($4::text = '' OR variant = $4::text)
		AND source = 'gateway' AND trusted AND run = '' AND NOT variant_forced
), c AS (
	SELECT call_id, min(ukey) AS ukey,
		sum(cost_usd)::float8 AS cost, bool_or(status = 'ok') AS ok, count(*) AS attempts,
		extract(epoch FROM max(started_at + latency_ms * interval '1 millisecond') - min(started_at))::float8 * 1000 AS latency_ms,
		max(ttft_ms) FILTER (WHERE status = 'ok' AND stream) AS ttft_ms,
		bool_or(status = 'ok' AND stream) AS streamed_ok,
		sum(input_tokens) AS input_tokens, sum(output_tokens) AS output_tokens,
		sum(reasoning_tokens) AS reasoning_tokens, sum(cache_read_tokens) AS cache_read_tokens,
		bool_or(cache_status = 'hit') AS cache_hit
	FROM r GROUP BY call_id
), u AS (
	SELECT CASE WHEN ukey = '' THEN call_id::text ELSE ukey END AS unit,
		count(*)::float8 AS calls,
		count(*) FILTER (WHERE ok)::float8 AS ok_calls,
		count(*) FILTER (WHERE NOT ok)::float8 AS error_calls,
		count(*) FILTER (WHERE attempts > 1)::float8 AS fallback_calls,
		sum(cost)::float8 AS cost,
		sum(latency_ms)::float8 AS latency_ms,
		coalesce(sum(ttft_ms) FILTER (WHERE streamed_ok), 0)::float8 AS ttft_ms,
		count(*) FILTER (WHERE streamed_ok)::float8 AS ttft_calls,
		sum(input_tokens)::float8 AS input_tokens, sum(output_tokens)::float8 AS output_tokens,
		sum(reasoning_tokens)::float8 AS reasoning_tokens, sum(cache_read_tokens)::float8 AS cache_read_tokens,
		count(*) FILTER (WHERE cache_hit)::float8 AS cache_hits,
		1::float8 AS one
	FROM c GROUP BY 1
)
SELECT count(*), coalesce(sum(%[2]s), 0)::float8, coalesce(sum(%[3]s), 0)::float8,
	coalesce(sum(%[2]s * %[2]s), 0)::float8, coalesce(sum(%[3]s * %[3]s), 0)::float8, coalesce(sum(%[2]s * %[3]s), 0)::float8,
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
	query := fmt.Sprintf(planSQL, ukey, num, den)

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
