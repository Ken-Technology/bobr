// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 16: the cache_predictions table and the ledger's daily sums it is scored on.

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// predictUsageTimeout bounds the ledger sum of DailyCacheUsage.
const predictUsageTimeout = "10s"

// predictUpsertSQL writes one prediction row. The conflict target is the seven columns of the unique key
// cache_predictions_row. A share already written stays when the new row's is NULL; calls, tier, calibration
// and computed_at are the new row's.
const predictUpsertSQL = `
INSERT INTO cache_predictions (project, operation, variant, vendor, vendor_model, day, calls, predicted_read,
	predicted_write, modeled_read, achieved_read, achieved_write, tier, plan_id, calibration_id, computed_at)
VALUES ($1, $2, $3, $4, $5, $6::date, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (project, operation, variant, vendor, vendor_model, day, plan_id) DO UPDATE SET
	calls = EXCLUDED.calls,
	predicted_read = COALESCE(EXCLUDED.predicted_read, cache_predictions.predicted_read),
	predicted_write = COALESCE(EXCLUDED.predicted_write, cache_predictions.predicted_write),
	modeled_read = COALESCE(EXCLUDED.modeled_read, cache_predictions.modeled_read),
	achieved_read = COALESCE(EXCLUDED.achieved_read, cache_predictions.achieved_read),
	achieved_write = COALESCE(EXCLUDED.achieved_write, cache_predictions.achieved_write),
	tier = EXCLUDED.tier,
	calibration_id = EXCLUDED.calibration_id,
	computed_at = EXCLUDED.computed_at`

// PutCachePredictions upserts rows on (project, operation, variant, vendor, vendor_model, day, plan_id) in one
// round trip, keeping a share already written when the new row's is nil. An empty slice does nothing.
func (s *PG) PutCachePredictions(ctx context.Context, rows []core.CachePrediction) error {
	if len(rows) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(predictUpsertSQL, r.Project, r.Operation, r.Variant, r.Vendor, r.VendorModel, r.Day.UTC().Format(time.DateOnly),
			r.Calls, r.PredictedRead, r.PredictedWrite, r.ModeledRead, r.AchievedRead, r.AchievedWrite, string(r.Tier), r.PlanID,
			r.CalibrationID, r.ComputedAt)
	}
	if err := s.pool.SendBatch(ctx, b).Close(); err != nil {
		return pgError(err, "", "")
	}
	return nil
}

// predictDays is the UTC dates of [since, until) by day: since's date, and until's date, plus one when until
// is not a midnight, so a window that ends inside a day keeps that day.
func predictDays(since, until time.Time) (from, to string) {
	u := until.UTC()
	end := u.Truncate(24 * time.Hour)
	if !u.Equal(end) {
		end = end.Add(24 * time.Hour)
	}
	return since.UTC().Format(time.DateOnly), end.Format(time.DateOnly)
}

// ListCachePredictions reads a project's rows whose day is in [Since, Until) by UTC date (a Since inside a day
// keeps that day, and so does an Until inside one), filtered by operation and variant when set, oldest day
// first, then by operation, variant, vendor, vendor model and plan. No row is an empty slice.
func (s *PG) ListCachePredictions(ctx context.Context, q core.CachePredictionQuery) ([]core.CachePrediction, error) {
	from, to := predictDays(q.Since, q.Until)
	args := []any{q.Project, from, to}
	where := ""
	if q.Operation != "" {
		args = append(args, q.Operation)
		where += fmt.Sprintf(" AND operation = $%d", len(args))
	}
	if q.Variant != "" {
		args = append(args, q.Variant)
		where += fmt.Sprintf(" AND variant = $%d", len(args))
	}
	rows, err := s.pool.Query(ctx, `
		SELECT project, operation, variant, vendor, vendor_model, to_char(day, 'YYYY-MM-DD'), calls, predicted_read,
			predicted_write, modeled_read, achieved_read, achieved_write, tier, plan_id, calibration_id, computed_at
		FROM cache_predictions
		WHERE project = $1 AND day >= $2::date AND day < $3::date`+where+`
		ORDER BY day, operation, variant, vendor, vendor_model, plan_id`, args...)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.CachePrediction{}
	for rows.Next() {
		var r core.CachePrediction
		var day, tier string
		if err := rows.Scan(&r.Project, &r.Operation, &r.Variant, &r.Vendor, &r.VendorModel, &day, &r.Calls, &r.PredictedRead,
			&r.PredictedWrite, &r.ModeledRead, &r.AchievedRead, &r.AchievedWrite, &tier, &r.PlanID, &r.CalibrationID,
			&r.ComputedAt); err != nil {
			return nil, pgError(err, "", "")
		}
		if r.Day, err = time.Parse(time.DateOnly, day); err != nil {
			return nil, fmt.Errorf("cache predictions: day %q: %w", day, err)
		}
		r.Tier, r.ComputedAt = core.CacheTier(tier), r.ComputedAt.UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}

// DailyCacheUsage sums the ledger's successful attempts that reached a vendor, started in [Since, Until), per
// UTC day, operation, variant, vendor, vendor model, lane and plan, in that order. It runs in a read-only
// transaction under a 10-second statement timeout. No attempt is an empty slice.
func (s *PG) DailyCacheUsage(ctx context.Context, q core.CachePredictionQuery) ([]core.DailyCacheUsage, error) {
	args := []any{q.Project, q.Since, q.Until}
	where := ""
	if q.Operation != "" {
		args = append(args, q.Operation)
		where += fmt.Sprintf(" AND operation = $%d", len(args))
	}
	if q.Variant != "" {
		args = append(args, q.Variant)
		where += fmt.Sprintf(" AND variant = $%d", len(args))
	}
	out := []core.DailyCacheUsage{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+predictUsageTimeout+"'"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT `+spendDate+` AS d, operation, variant, vendor, vendor_model, lane, cache_plan_id, count(*),
				coalesce(sum(input_tokens), 0)::bigint, coalesce(sum(cache_read_tokens), 0)::bigint,
				coalesce(sum(cache_write_tokens), 0)::bigint, coalesce(sum(cache_write_long_tokens), 0)::bigint
			FROM calls
			WHERE project = $1 AND started_at >= $2 AND started_at < $3 AND status = 'ok' AND vendor <> ''`+where+`
			GROUP BY d, operation, variant, vendor, vendor_model, lane, cache_plan_id
			ORDER BY d, operation, variant, vendor, vendor_model, lane, cache_plan_id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u core.DailyCacheUsage
			var day string
			if err := rows.Scan(&day, &u.Operation, &u.Variant, &u.Vendor, &u.VendorModel, &u.Lane, &u.PlanID, &u.Calls,
				&u.InputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.CacheWriteLongTokens); err != nil {
				return err
			}
			if u.Day, err = time.Parse(time.DateOnly, day); err != nil {
				return fmt.Errorf("day %q: %w", day, err)
			}
			out = append(out, u)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}
