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

// The A/B store's outcome sums of one phase: each unit of the phase with its outcomes of one name.

// outcomeKeys maps an experiment's unit to the ab_outcomes column an outcome of a keyed unit is matched on.
// Under unit "call" no unit is keyed, so its column is never read. Only these names ever reach the SQL.
var outcomeKeys = map[core.UnitKind]string{
	"":              "unit_key",
	core.UnitUnit:   "unit_key",
	core.UnitTenant: "tenant",
	core.UnitEntity: "entity",
	core.UnitCall:   "call_id",
}

// outcomeSumsSQL is the outcome query (spec section 8). %[1]s is the ledger column of the unit key (from
// unitKeys in ab_sums.go), %[2]s the ab_outcomes column of a keyed unit. The arguments are the project, the
// experiment, the phase's start and end, the window in seconds, the report's time and the outcome's name.
//
//   - r: the phase's rows that count, as ArmSums reads them. A call with no unit key is a unit of its own.
//   - f: each unit's calls by start, ties by variant as ArmSums ranks them: the first is the unit's first
//     call in the phase, and its variant the unit's arm.
//   - u: one line per unit, with its window [first, until).
//   - k and c: the outcomes of the name inside the unit's window, looked up once per unit: k matches a keyed
//     unit on the unit's column (through ab_outcomes_unit, ab_outcomes_tenant or ab_outcomes_entity), c a unit
//     that is a call on call_id (through ab_outcomes_call). Each lookup's test that its column is not empty
//     lets it use that partial index. The test on by_call reads only the outer row, so the lookup that does
//     not apply is skipped. A lookup per unit reads only that subject's outcomes, never every outcome of the
//     name inside the window.
const outcomeSumsSQL = `
WITH r AS (
	SELECT call_id::text AS call_id, variant, started_at,
		CASE WHEN %[1]s = '' THEN call_id::text ELSE %[1]s END AS unit, %[1]s = '' AS by_call
	FROM calls
	WHERE project = $1 AND experiment = $2 AND experiment <> '' AND started_at >= $3 AND started_at < $4
		AND source = 'gateway' AND trusted AND run = '' AND NOT variant_forced
), f AS (
	SELECT unit, by_call, variant AS arm, started_at AS first,
		row_number() OVER (PARTITION BY unit ORDER BY started_at, variant, call_id) AS n
	FROM r
), u AS (
	SELECT unit, by_call, arm, first, first + make_interval(secs => $5) AS until FROM f WHERE n = 1
)
SELECT u.unit, u.arm, k.n + c.n > 0, (coalesce(k.total, 0) + coalesce(c.total, 0))::float8, u.until <= $6
FROM u
CROSS JOIN LATERAL (
	SELECT count(*) AS n, sum(o.value) AS total FROM ab_outcomes o
	WHERE NOT u.by_call AND o.project = $1 AND o.name = $7 AND o.%[2]s = u.unit AND o.%[2]s <> ''
		AND o.occurred_at >= u.first AND o.occurred_at < u.until
) k
CROSS JOIN LATERAL (
	SELECT count(*) AS n, sum(o.value) AS total FROM ab_outcomes o
	WHERE u.by_call AND o.project = $1 AND o.name = $7 AND o.call_id = u.unit AND o.call_id <> ''
		AND o.occurred_at >= u.first AND o.occurred_at < u.until
) c
ORDER BY u.unit`

// OutcomeSums answers each unit of the phase q reads with outcome name, sorted by unit: the arm of its first
// call in the phase, whether it has the outcome inside [first call, first call + q.Window), the sum of those
// outcomes' values, and whether that window has passed at q.Now. Every unit is answered, matured or not, so a
// report can show both counts; q.Metrics is not read. It runs one statement in a read-only transaction under a
// 60-second statement timeout; running past it answers core.ErrReportTimeout. An unknown unit, or a window
// that is not above 0, answers core.ErrInvalid before any query.
func (s *PG) OutcomeSums(ctx context.Context, project string, q core.SumsQuery, name string) ([]core.UnitOutcome, error) {
	ukey, okUnit := unitKeys[q.Unit]
	okey, okOutcome := outcomeKeys[q.Unit]
	if !okUnit || !okOutcome {
		return nil, core.Errorf(core.ErrInvalid, "unit must be unit, tenant, entity or call, got %q", q.Unit)
	}
	if q.Window <= 0 {
		return nil, core.Errorf(core.ErrInvalid, "the outcome window must be above 0, got %s", q.Window)
	}
	query := fmt.Sprintf(outcomeSumsSQL, ukey, okey)

	var out []core.UnitOutcome
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+reportTimeout+"'"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, query, project, q.Experiment, q.Since, q.Until, q.Window.Seconds(), q.Now, name)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[core.UnitOutcome])
		return err
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "57014" && ctx.Err() == nil {
			return nil, fmt.Errorf("%w: experiment %s", core.ErrReportTimeout, q.Experiment)
		}
		return nil, fmt.Errorf("outcome sums of experiment %s: %w", q.Experiment, err)
	}
	if out == nil {
		out = []core.UnitOutcome{}
	}
	return out, nil
}
