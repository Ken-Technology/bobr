// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The test spend counters: one row per run tag (test_spend_runs) and one per project and UTC day
// (test_spend_days). A reservation is a conditional update, so the check and the write are one
// statement and two calls in flight cannot both pass a cap. Amounts are passed as floats and
// compared in SQL. A day is passed as its date (YYYY-MM-DD in the time's own location).

// errSpendRefused rolls back a reservation that a cap refused.
var errSpendRefused = errors.New("refused")

// isPlayground reports whether run is a playground tag, which the playground's daily cap also counts.
func isPlayground(run string) bool { return strings.HasPrefix(run, core.PlaygroundRunPrefix) }

// maxStoredCap is the largest cap a counter's cap_usd, numeric(18,9), holds. A larger cap is stored as
// this one, so a cap set before core.MaxCapUSD bounded the settings still opens its counter.
const maxStoredCap = `999999999`

// OpenTestRun creates the run's counter with capUSD, or sets the cap of the one there and opens it again
// when it was closed (a resumed client run).
func (s *PG) OpenTestRun(ctx context.Context, project, run string, capUSD float64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO test_spend_runs (project, run, cap_usd) VALUES ($1, $2, least($3::numeric, `+maxStoredCap+`))
		ON CONFLICT (project, run) DO UPDATE SET cap_usd = EXCLUDED.cap_usd, closed = false, updated_at = now()`, project, run, capUSD)
	if err != nil {
		return fmt.Errorf("test spend: open run %s: %w", run, err)
	}
	return nil
}

// Reserve adds estUSD to the run's counter, the day's row and, for a playground tag, the day's
// playground columns, in one transaction, each only when its cap holds it. The run's counter is
// created with runCapUSD on first use. It answers "" when admitted, else the name of the first cap
// that refused (run, then day, then playground), and then nothing was written.
func (s *PG) Reserve(ctx context.Context, project, run string, day time.Time, estUSD, runCapUSD, dailyCapUSD, playgroundCapUSD float64) (refusedBy string, err error) {
	date := day.Format(time.DateOnly)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO test_spend_runs (project, run, cap_usd) VALUES ($1, $2, least($3::numeric, `+maxStoredCap+`))
			ON CONFLICT (project, run) DO NOTHING`, project, run, runCapUSD); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE test_spend_runs SET reserved_usd = reserved_usd + $3::numeric, updated_at = now()
			WHERE project = $1 AND run = $2 AND NOT closed AND spent_usd + reserved_usd + $3::numeric <= cap_usd`, project, run, estUSD)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			refusedBy = core.TestRunBudgetPrefix + run
			return errSpendRefused
		}
		if _, err := tx.Exec(ctx, `INSERT INTO test_spend_days (project, day) VALUES ($1, $2::date)
			ON CONFLICT (project, day) DO NOTHING`, project, date); err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, `UPDATE test_spend_days SET reserved_usd = reserved_usd + $3::numeric
			WHERE project = $1 AND day = $2::date AND spent_usd + reserved_usd + $3::numeric <= $4::numeric`, project, date, estUSD, dailyCapUSD)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			refusedBy = core.TestDailyBudget
			return errSpendRefused
		}
		if !isPlayground(run) {
			return nil
		}
		tag, err = tx.Exec(ctx, `UPDATE test_spend_days SET playground_reserved_usd = playground_reserved_usd + $3::numeric
			WHERE project = $1 AND day = $2::date AND playground_spent_usd + playground_reserved_usd + $3::numeric <= $4::numeric`,
			project, date, estUSD, playgroundCapUSD)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			refusedBy = core.TestPlaygroundBudget
			return errSpendRefused
		}
		return nil
	})
	switch {
	case errors.Is(err, errSpendRefused):
		return refusedBy, nil
	case err != nil:
		return "", fmt.Errorf("test spend: reserve for run %s: %w", run, err)
	}
	return "", nil
}

// Settle moves a reservation of estUSD to the priced costUSD on the run's counter and the day's row
// (and its playground columns for a playground tag). A reservation already cleared floors at 0.
func (s *PG) Settle(ctx context.Context, project, run string, day time.Time, estUSD, costUSD float64) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE test_spend_runs SET reserved_usd = greatest(reserved_usd - $3::numeric, 0),
			spent_usd = spent_usd + $4::numeric, updated_at = now() WHERE project = $1 AND run = $2`, project, run, estUSD, costUSD); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE test_spend_days SET reserved_usd = greatest(reserved_usd - $3::numeric, 0),
			spent_usd = spent_usd + $4::numeric,
			playground_reserved_usd = CASE WHEN $5::boolean THEN greatest(playground_reserved_usd - $3::numeric, 0) ELSE playground_reserved_usd END,
			playground_spent_usd = CASE WHEN $5::boolean THEN playground_spent_usd + $4::numeric ELSE playground_spent_usd END
			WHERE project = $1 AND day = $2::date`, project, day.Format(time.DateOnly), estUSD, costUSD, isPlayground(run))
		return err
	})
	if err != nil {
		return fmt.Errorf("test spend: settle for run %s: %w", run, err)
	}
	return nil
}

// CloseTestRun closes the run's counter and drops its reservations, so every later reserve with the
// tag is refused. A tag with no counter gets a closed one with cap 0.
func (s *PG) CloseTestRun(ctx context.Context, project, run string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO test_spend_runs (project, run, cap_usd, closed) VALUES ($1, $2, 0, true)
		ON CONFLICT (project, run) DO UPDATE SET closed = true, reserved_usd = 0, updated_at = now()`, project, run)
	if err != nil {
		return fmt.Errorf("test spend: close run %s: %w", run, err)
	}
	return nil
}

// DaySpent answers the day's spent and reserved amounts, 0 and 0 when the day has no row.
func (s *PG) DaySpent(ctx context.Context, project string, day time.Time) (spentUSD, reservedUSD float64, err error) {
	date := day.Format(time.DateOnly)
	err = s.pool.QueryRow(ctx, `SELECT spent_usd::float8, reserved_usd::float8 FROM test_spend_days WHERE project = $1 AND day = $2::date`,
		project, date).Scan(&spentUSD, &reservedUSD)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, 0, nil
	case err != nil:
		return 0, 0, fmt.Errorf("test spend: the day %s: %w", date, err)
	}
	return spentUSD, reservedUSD, nil
}

// ClearStale clears what a process that died between reserve and settle left behind, in one
// transaction: each run counter with a reservation that nothing touched since now-staleAfter drops it,
// and the day row of the UTC date of its last touch loses the same amount (its playground columns too
// for a playground tag), floored at 0. Every day row before now's UTC date drops its reservations. It
// answers the number of run counters cleared.
func (s *PG) ClearStale(ctx context.Context, now time.Time, staleAfter time.Duration) (cleared int64, err error) {
	type stale struct{ project, run, day string }
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT project, run, to_char((updated_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD')
			FROM test_spend_runs WHERE reserved_usd > 0 AND updated_at < $1 ORDER BY project, run FOR UPDATE`, now.Add(-staleAfter))
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (stale, error) {
			var st stale
			err := r.Scan(&st.project, &st.run, &st.day)
			return st, err
		})
		if err != nil {
			return err
		}
		for _, st := range list {
			// The day row loses the amount the run's row holds, read in SQL so no float rounds it.
			if _, err := tx.Exec(ctx, `UPDATE test_spend_days d SET reserved_usd = greatest(d.reserved_usd - r.reserved_usd, 0),
				playground_reserved_usd = CASE WHEN $4::boolean THEN greatest(d.playground_reserved_usd - r.reserved_usd, 0)
					ELSE d.playground_reserved_usd END
				FROM test_spend_runs r WHERE r.project = $1 AND r.run = $2 AND d.project = $1 AND d.day = $3::date`,
				st.project, st.run, st.day, isPlayground(st.run)); err != nil {
				return fmt.Errorf("run %s: %w", st.run, err)
			}
			if _, err := tx.Exec(ctx, `UPDATE test_spend_runs SET reserved_usd = 0 WHERE project = $1 AND run = $2`, st.project, st.run); err != nil {
				return fmt.Errorf("run %s: %w", st.run, err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE test_spend_days SET reserved_usd = 0, playground_reserved_usd = 0
			WHERE day < $1::date AND (reserved_usd > 0 OR playground_reserved_usd > 0)`, now.UTC().Format(time.DateOnly)); err != nil {
			return err
		}
		cleared = int64(len(list))
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("test spend: clear stale reservations: %w", err)
	}
	return cleared, nil
}
