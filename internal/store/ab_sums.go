// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's sums of one phase: the per-arm sums, the calls per model and the latency samples.

// reportTimeout is the statement timeout of a report query.
const reportTimeout = "60s"

// unitColumns maps each unit column a metric may read to its column in unitSumsSQL. Only these names ever
// reach the SQL: a caller's string never does.
var unitColumns = map[core.UnitColumn]string{
	core.UnitColCalls:           "calls",
	core.UnitColOKCalls:         "ok_calls",
	core.UnitColErrorCalls:      "error_calls",
	core.UnitColFallbackCalls:   "fallback_calls",
	core.UnitColCost:            "cost",
	core.UnitColLatencyMS:       "latency_ms",
	core.UnitColTTFTMS:          "ttft_ms",
	core.UnitColTTFTCalls:       "ttft_calls",
	core.UnitColInputTokens:     "input_tokens",
	core.UnitColOutputTokens:    "output_tokens",
	core.UnitColReasoningTokens: "reasoning_tokens",
	core.UnitColCacheReadTokens: "cache_read_tokens",
	core.UnitColPromptTokens:    "prompt_tokens",
	core.UnitColCacheHits:       "cache_hits",
	core.UnitColOne:             "one",
}

// unitKeys maps an experiment's unit to the ledger column that keys it; call keys on nothing.
var unitKeys = map[core.UnitKind]string{
	"":              "unit_key",
	core.UnitUnit:   "unit_key",
	core.UnitTenant: "tenant",
	core.UnitEntity: "entity",
	core.UnitCall:   "''",
}

// phaseRowsSQL picks one phase's rows of one experiment, for callsSQL. The arguments are the project, the
// experiment and the phase's start and end. Its test that experiment is not empty lets the planner use the
// partial index calls_experiment.
const phaseRowsSQL = `project = $1 AND experiment = $2 AND experiment <> '' AND started_at >= $3 AND started_at < $4`

// callsSQL is the start of every A/B query over the ledger: the CTEs r and c. ukey is the ledger column of the
// unit key, from unitKeys; rows picks the rows, such as phaseRowsSQL; extra adds columns to c, each after a
// comma. The report's queries, the score query and the planner all start here, so they count the same rows
// and give a call the same unit.
//
//   - r: of the rows picked, the ones that count: trusted gateway rows, with no run tag and no named variant.
//   - c: one line per call, over its attempts. Its unit is the unit key, or the call's id when it has none:
//     such a call is a unit of its own. prompt_tokens is every prompt token: input, cache read and both
//     cache writes (core.Usage counts input tokens without the cache).
func callsSQL(ukey, rows, extra string) string {
	return `
WITH r AS (
	SELECT call_id, attempt, variant, model, thinking_sent, prompt_name, prompt_version, started_at, status, stream, cost_usd, latency_ms, ttft_ms, cache_status,
		input_tokens, output_tokens, reasoning_tokens, cache_read_tokens, cache_write_tokens, cache_write_long_tokens,
		` + ukey + ` AS ukey
	FROM calls
	WHERE ` + rows + `
		AND source = 'gateway' AND trusted AND run = '' AND NOT variant_forced
), c AS (
	SELECT call_id, min(variant) AS variant, min(ukey) AS ukey,
		CASE WHEN min(ukey) = '' THEN call_id::text ELSE min(ukey) END AS unit, min(started_at) AS first_at,
		sum(cost_usd)::float8 AS cost, bool_or(status = 'ok') AS ok, count(*) AS attempts,
		extract(epoch FROM max(started_at + latency_ms * interval '1 millisecond') - min(started_at))::float8 * 1000 AS latency_ms,
		max(ttft_ms) FILTER (WHERE status = 'ok' AND stream) AS ttft_ms,
		bool_or(status = 'ok' AND stream) AS streamed_ok,
		sum(input_tokens) AS input_tokens, sum(output_tokens) AS output_tokens,
		sum(reasoning_tokens) AS reasoning_tokens, sum(cache_read_tokens) AS cache_read_tokens,
		sum(input_tokens + cache_read_tokens + cache_write_tokens + cache_write_long_tokens) AS prompt_tokens,
		bool_or(cache_status = 'hit') AS cache_hit` + extra + `
	FROM r GROUP BY call_id
)`
}

// phaseCallsSQL is the start of every report query over one phase: callsSQL over phaseRowsSQL.
func phaseCallsSQL(ukey, extra string) string { return callsSQL(ukey, phaseRowsSQL, extra) }

// unitSumsSQL is the per-unit sums over c, one column for each name in unitColumns. armSumsSQL's u and the
// planner's u both select it, so a unit column added here is in both.
const unitSumsSQL = `count(*)::float8 AS calls,
		count(*) FILTER (WHERE ok)::float8 AS ok_calls,
		count(*) FILTER (WHERE NOT ok)::float8 AS error_calls,
		count(*) FILTER (WHERE attempts > 1)::float8 AS fallback_calls,
		sum(cost)::float8 AS cost,
		sum(latency_ms)::float8 AS latency_ms,
		coalesce(sum(ttft_ms) FILTER (WHERE streamed_ok), 0)::float8 AS ttft_ms,
		count(*) FILTER (WHERE streamed_ok)::float8 AS ttft_calls,
		sum(input_tokens)::float8 AS input_tokens, sum(output_tokens)::float8 AS output_tokens,
		sum(reasoning_tokens)::float8 AS reasoning_tokens, sum(cache_read_tokens)::float8 AS cache_read_tokens,
		sum(prompt_tokens)::float8 AS prompt_tokens,
		count(*) FILTER (WHERE cache_hit)::float8 AS cache_hits,
		1::float8 AS one`

// armSumsSQL is the rest of the sums query (spec section 6), after phaseCallsSQL. %[1]s is the per-metric
// select list over u, six columns per metric, and %[2]s the outer one.
//
//   - u: one line per (arm, unit).
//   - f: each unit's arm of first call; x: the units seen in more than one arm.
const armSumsSQL = `, u AS (
	SELECT variant, unit,
		` + unitSumsSQL + `,
		min(first_at) AS first_at
	FROM c GROUP BY 1, 2
), f AS (
	SELECT unit, variant FROM (
		SELECT unit, variant, row_number() OVER (PARTITION BY unit ORDER BY first_at, variant) AS rn FROM u
	) ranked WHERE rn = 1
), x AS (
	SELECT unit FROM u GROUP BY unit HAVING count(*) > 1
)
SELECT cc.variant, coalesce(fu.units, 0), coalesce(fu.crossovers, 0), cc.calls, cc.spend, cc.no_unit_calls%[2]s
FROM (
	SELECT variant, count(*) AS calls, coalesce(sum(cost), 0)::float8 AS spend, count(*) FILTER (WHERE ukey = '') AS no_unit_calls
	FROM c GROUP BY variant
) cc
LEFT JOIN (
	SELECT f.variant, count(*) AS units, count(x.unit) AS crossovers FROM f LEFT JOIN x ON x.unit = f.unit GROUP BY f.variant
) fu ON fu.variant = cc.variant
LEFT JOIN (
	SELECT variant%[1]s FROM u GROUP BY variant
) um ON um.variant = cc.variant`

// reportRead runs read in a read-only transaction under the report statement timeout. Running past it answers
// core.ErrReportTimeout; any other error is wrapped with what the read was, such as "arm sums".
func (s *PG) reportRead(ctx context.Context, experiment, what string, read func(tx pgx.Tx) error) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+reportTimeout+"'"); err != nil {
			return err
		}
		return read(tx)
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
			return fmt.Errorf("%w: experiment %s", core.ErrReportTimeout, experiment)
		}
		return fmt.Errorf("%s of experiment %s: %w", what, experiment, err)
	}
	return nil
}

// unitKey is the ledger column of q's unit, or core.ErrInvalid.
func unitKey(q core.SumsQuery) (string, error) {
	ukey, ok := unitKeys[q.Unit]
	if !ok {
		return "", core.Errorf(core.ErrInvalid, "unit must be unit, tenant, entity or call, got %q", q.Unit)
	}
	return ukey, nil
}

// ArmSums answers the sums of q's metrics per arm for one phase, sorted by variant name. It runs one statement
// in a read-only transaction under a 60-second statement timeout; running past it answers core.ErrReportTimeout.
// A metric naming an unknown unit column, or an unknown unit, answers core.ErrInvalid before any query.
func (s *PG) ArmSums(ctx context.Context, project string, q core.SumsQuery) ([]core.ArmSums, error) {
	ukey, err := unitKey(q)
	if err != nil {
		return nil, err
	}
	var outer, inner strings.Builder
	for i, m := range q.Metrics {
		num, okNum := unitColumns[m.Num]
		den, okDen := unitColumns[m.Den]
		if !okNum || !okDen {
			return nil, core.Errorf(core.ErrInvalid, "metric %s reads a unit column that does not exist: %q / %q", m.Name, m.Num, m.Den)
		}
		// Six sums per metric, named m<i>_*, so no metric name reaches the SQL.
		fmt.Fprintf(&inner, ",\n\t\tcount(*)::float8 AS m%[1]d_n, sum(%[2]s)::float8 AS m%[1]d_x, sum(%[3]s)::float8 AS m%[1]d_y, "+
			"sum(%[2]s * %[2]s)::float8 AS m%[1]d_xx, sum(%[3]s * %[3]s)::float8 AS m%[1]d_yy, sum(%[2]s * %[3]s)::float8 AS m%[1]d_xy",
			i, num, den)
		fmt.Fprintf(&outer, ", um.m%[1]d_n, um.m%[1]d_x, um.m%[1]d_y, um.m%[1]d_xx, um.m%[1]d_yy, um.m%[1]d_xy", i)
	}
	query := phaseCallsSQL(ukey, "") + fmt.Sprintf(armSumsSQL, inner.String(), outer.String())

	var out []core.ArmSums
	err = s.reportRead(ctx, q.Experiment, "arm sums", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, project, q.Experiment, q.Since, q.Until)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a core.ArmSums
			sums := make([]float64, 6*len(q.Metrics))
			dest := []any{&a.Variant, &a.Units, &a.Crossovers, &a.Calls, &a.SpendUSD, &a.NoUnitCalls}
			for i := range sums {
				dest = append(dest, &sums[i])
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			if q.Unit == core.UnitCall {
				a.NoUnitCalls = 0 // every call is its own unit: none lacks a key
			}
			a.Metrics = make(map[string]core.MetricSums, len(q.Metrics))
			for i, m := range q.Metrics {
				v := sums[6*i:]
				a.Metrics[m.Name] = core.MetricSums{N: int64(v[0]), SumX: v[1], SumY: v[2], SumXX: v[3], SumYY: v[4], SumXY: v[5]}
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b core.ArmSums) int { return cmp.Compare(a.Variant, b.Variant) })
	return out, nil
}

// armSentColumns are the columns ArmSent adds to c: the model, thinking level sent and prompt version of each
// call's last attempt.
const armSentColumns = `,
		(array_agg(model ORDER BY attempt DESC))[1] AS model,
		(array_agg(thinking_sent ORDER BY attempt DESC))[1] AS thinking_sent,
		(array_agg(prompt_name ORDER BY attempt DESC))[1] AS prompt_name,
		(array_agg(prompt_version ORDER BY attempt DESC))[1] AS prompt_version`

// ArmSent answers per arm what its calls sent, as map[variant][]ArmSent, over the rows ArmSums reads: one group
// per model, thinking level sent, prompt and prompt version of a call's last attempt, most calls first, then by
// model, thinking level, prompt and version. It runs in its own read-only transaction under the report statement
// timeout; running past it answers core.ErrReportTimeout. An unknown unit answers core.ErrInvalid before any query.
func (s *PG) ArmSent(ctx context.Context, project string, q core.SumsQuery) (map[string][]core.ArmSent, error) {
	ukey, err := unitKey(q)
	if err != nil {
		return nil, err
	}
	query := phaseCallsSQL(ukey, armSentColumns) + `
SELECT variant, model, thinking_sent, prompt_name, prompt_version, count(*) FROM c
GROUP BY 1, 2, 3, 4, 5
ORDER BY 1, 6 DESC, 2, 3, 4, 5`

	out := map[string][]core.ArmSent{}
	err = s.reportRead(ctx, q.Experiment, "arm sent", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, project, q.Experiment, q.Since, q.Until)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var variant, thinking string
			var version int64
			var g core.ArmSent
			if err := rows.Scan(&variant, &g.Model, &thinking, &g.Prompt, &version, &g.Calls); err != nil {
				return err
			}
			g.Thinking = core.ThinkingLevel(thinking)
			if g.Prompt != "" {
				g.PromptVersion = &version // 0 is a draft; with no prompt the row's 0 means nothing
			}
			out[variant] = append(out[variant], g)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ArmModels answers calls per model per arm, as map[variant]map[model]calls: the sums of ArmSent's groups by
// model, so the two never disagree. A call's model is the model of its last attempt.
func (s *PG) ArmModels(ctx context.Context, project string, q core.SumsQuery) (map[string]map[string]int64, error) {
	sent, err := s.ArmSent(ctx, project, q)
	if err != nil {
		return nil, err
	}
	out := make(map[string]map[string]int64, len(sent))
	for variant, groups := range sent {
		out[variant] = modelCalls(groups)
	}
	return out, nil
}

// modelCalls is the calls per model of an arm's groups.
func modelCalls(groups []core.ArmSent) map[string]int64 {
	m := make(map[string]int64, len(groups))
	for _, g := range groups {
		m[g.Model] += g.Calls
	}
	return m
}

// latencySampleCalls is the call budget per arm of LatencySample, so a few units with many calls each (unit
// tenant or entity) cannot make the sample, and the bootstrap over it, unbounded. A var so a test can lower it.
var latencySampleCalls = 100000

// latencySampleSQL is the rest of the sample query, after phaseCallsSQL. $5 is the most units per arm and $6
// the call budget per arm.
//
//   - d: each unit's calls.
//   - k: the units kept per arm, in order of the SHA-256 of the unit, so a read keeps the same ones: at most $5,
//     and only while the calls of the units before stay under $6.
//   - s: the kept units' calls, each numbered within its unit in order of the SHA-256 of its call id. A unit
//     keeps at most $6 calls, the same ones on every read.
//   - then each kept unit's call latencies and the ttft of its streamed ok calls, oldest call first.
const latencySampleSQL = `, d AS (
	SELECT variant, unit, count(*) AS calls FROM c GROUP BY 1, 2
), k AS (
	SELECT variant, unit FROM (
		SELECT variant, unit, row_number() OVER w AS rn, sum(calls) OVER w - calls AS before FROM d
		WINDOW w AS (PARTITION BY variant ORDER BY sha256(convert_to(unit, 'UTF8')), unit ROWS UNBOUNDED PRECEDING)
	) ranked WHERE rn <= $5 AND before < $6::bigint
), s AS (
	SELECT c.variant, c.unit, c.call_id, c.first_at, c.latency_ms, c.ttft_ms, c.streamed_ok,
		row_number() OVER (PARTITION BY c.variant, c.unit ORDER BY sha256(convert_to(c.call_id::text, 'UTF8')), c.call_id) AS cn
	FROM c JOIN k ON k.variant = c.variant AND k.unit = c.unit
)
SELECT variant, unit, array_agg(latency_ms ORDER BY first_at, call_id),
	coalesce(array_agg(ttft_ms::float8 ORDER BY first_at, call_id) FILTER (WHERE streamed_ok), '{}')
FROM s WHERE cn <= $6::bigint
GROUP BY 1, 2`

// LatencySample answers per arm, per unit (the unit rule of ArmSums), the unit's call latencies and the time to
// first token of its streamed ok calls, over the rows ArmSums reads: map[variant][]UnitSample, units sorted by
// name. It keeps at most maxUnits units per arm, the ones with the smallest SHA-256 of the unit, and stops adding
// units once the arm's kept calls reach latencySampleCalls; a unit keeps at most that many calls, the ones with
// the smallest SHA-256 of the call id. It runs in its own read-only transaction under the report statement
// timeout; running past it answers core.ErrReportTimeout.
func (s *PG) LatencySample(ctx context.Context, project string, q core.SumsQuery, maxUnits int) (map[string][]core.UnitSample, error) {
	ukey, err := unitKey(q)
	if err != nil {
		return nil, err
	}
	if maxUnits < 1 {
		return nil, core.Errorf(core.ErrInvalid, "the most units per arm must be at least 1, got %d", maxUnits)
	}
	query := phaseCallsSQL(ukey, "") + latencySampleSQL

	out := map[string][]core.UnitSample{}
	err = s.reportRead(ctx, q.Experiment, "latency sample", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, project, q.Experiment, q.Since, q.Until, maxUnits, latencySampleCalls)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var variant string
			var u core.UnitSample
			if err := rows.Scan(&variant, &u.Unit, &u.LatencyMS, &u.TTFTMS); err != nil {
				return err
			}
			out[variant] = append(out[variant], u)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	for _, units := range out {
		slices.SortFunc(units, func(a, b core.UnitSample) int { return cmp.Compare(a.Unit, b.Unit) })
	}
	return out, nil
}
