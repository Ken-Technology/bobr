// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// promptStatsSQL is PromptStats' query on $1 project, $2 prompt name and $3 since. It repeats the condition of the
// partial index calls_prompt (a prompt name that is not empty), so a generic plan of the prepared statement can
// still use that index: a plan for any $2 cannot prove from prompt_name = $2 alone that the name is not empty.
const promptStatsSQL = `SELECT prompt_version,
	count(DISTINCT call_id),
	count(DISTINCT call_id) FILTER (WHERE status = 'refused'),
	count(*) FILTER (WHERE status = 'error'),
	COALESCE(sum(cost_usd), 0)::float8,
	COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms) FILTER (WHERE status = 'ok'), 0)::bigint,
	COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms) FILTER (WHERE status = 'ok'), 0)::bigint,
	COALESCE(avg(input_tokens) FILTER (WHERE status = 'ok'), 0)::float8,
	COALESCE(avg(output_tokens) FILTER (WHERE status = 'ok'), 0)::float8
	FROM calls
	WHERE project = $1 AND prompt_name = $2 AND prompt_name <> '' AND started_at >= $3 AND run = ''
	GROUP BY prompt_version
	ORDER BY prompt_version DESC`

// PromptStats returns what the calls of each version of a prompt did since since: one row per version that a
// ledger row names, newest version first, and an empty slice when there is none. It reads only counts, costs,
// latencies and tokens, and makes no model call. The definitions:
//
//   - Calls: distinct calls (call_id), whatever their status.
//   - Refused: distinct calls with a refused row (refused before any vendor attempt).
//   - Errors: failed attempts (error rows), counting each attempt that failed, a fallback's first attempt included.
//   - Cost: the sum of cost_usd over every row.
//   - P50 and P95: percentile_cont (linear interpolation) over the latency of ok attempts, rounded to a whole
//     millisecond by the cast; 0 when there are none.
//   - Mean input and output tokens: over ok attempts; 0 when there are none.
//   - Test spend is left out: rows with a run tag (a run that is not empty: playground and eval runs) are not
//     counted, so the stats show what real traffic did with each version.
func (s *PG) PromptStats(ctx context.Context, project, name string, since time.Time) ([]core.PromptVersionStats, error) {
	rows, _ := s.pool.Query(ctx, promptStatsSQL, project, name, since)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.PromptVersionStats, error) {
		var v core.PromptVersionStats
		err := row.Scan(&v.Version, &v.Calls, &v.Refused, &v.Errors, &v.CostUSD, &v.P50MS, &v.P95MS,
			&v.MeanInputTokens, &v.MeanOutputTokens)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.PromptVersionStats{}
	}
	return out, nil
}
