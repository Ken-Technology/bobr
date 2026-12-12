// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The plans the planner writes (cache task 21). A plan is derived state: no write here has a change row.

const (
	cachePlanDefaultLimit = 100
	cachePlanMaxLimit     = 10000
)

// cachePlanEndReason checks how a plan ends: replaced, reverted, off or no_model.
func cachePlanEndReason(reason string) error {
	switch reason {
	case "replaced", "reverted", "off", "no_model":
		return nil
	}
	return core.Errorf(core.ErrInvalid, "a plan ends replaced, reverted, off or no_model, not %q", reason)
}

// CachePlanHistory reads a project's plans, newest first: one operation's when operation is set (every
// operation's when it is ""), and one variant's when variant is set. A limit of 0 or less reads 100, and at
// most 10,000 are read. Levers stored as null read as [].
func (s *PG) CachePlanHistory(ctx context.Context, project, operation, variant string, limit int) ([]core.CachePlanRecord, error) {
	switch {
	case limit <= 0:
		limit = cachePlanDefaultLimit
	case limit > cachePlanMaxLimit:
		limit = cachePlanMaxLimit
	}
	q := `SELECT id, project, operation, variant, plan, expected_read_share, saving_usd_day, levers, reason,
			active, created_at, ended_at, end_reason
		FROM cache_plans WHERE project = $1`
	args := []any{project}
	if operation != "" {
		args = append(args, operation)
		q += fmt.Sprintf(" AND operation = $%d", len(args))
	}
	if variant != "" {
		args = append(args, variant)
		q += fmt.Sprintf(" AND variant = $%d", len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.CachePlanRecord{}
	for rows.Next() {
		var r core.CachePlanRecord
		var plan, levers []byte
		if err := rows.Scan(&r.ID, &r.Project, &r.Operation, &r.Variant, &plan, &r.ExpectedReadShare, &r.SavingUSDDay,
			&levers, &r.Reason, &r.Active, &r.CreatedAt, &r.EndedAt, &r.EndReason); err != nil {
			return nil, pgError(err, "", "")
		}
		if err := json.Unmarshal(plan, &r.Plan); err != nil {
			return nil, fmt.Errorf("cache plan %d: the plan does not decode: %w", r.ID, err)
		}
		if err := json.Unmarshal(levers, &r.Levers); err != nil {
			return nil, fmt.Errorf("cache plan %d: the levers do not decode: %w", r.ID, err)
		}
		if r.Levers == nil {
			r.Levers = []core.CacheLeverResult{}
		}
		r.CreatedAt = r.CreatedAt.UTC()
		if r.EndedAt != nil {
			at := r.EndedAt.UTC()
			r.EndedAt = &at
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}

// ActivateCachePlan ends the variant's active plan with endReason, at rec.CreatedAt (now when it is zero), and
// inserts rec as the active plan created at that same instant, in one transaction, and returns the new id. A
// plan that fails Validate or an end reason other than replaced, reverted, off or no_model is ErrInvalid and writes
// nothing. Two processes activating one variant at once meet the one-active index: the second is ErrExists.
func (s *PG) ActivateCachePlan(ctx context.Context, rec core.CachePlanRecord, endReason string) (int64, error) {
	if err := rec.Plan.Validate(); err != nil {
		return 0, err
	}
	if err := cachePlanEndReason(endReason); err != nil {
		return 0, err
	}
	plan, err := json.Marshal(rec.Plan)
	if err != nil {
		return 0, err
	}
	levers := rec.Levers
	if levers == nil {
		levers = []core.CacheLeverResult{}
	}
	leversJSON, err := json.Marshal(levers)
	if err != nil {
		return 0, err
	}
	at := rec.CreatedAt
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	var id int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE cache_plans SET active = false, ended_at = $4, end_reason = $5
			WHERE project = $1 AND operation = $2 AND variant = $3 AND active`,
			rec.Project, rec.Operation, rec.Variant, at, endReason); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share,
				saving_usd_day, levers, reason, active, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true, $9) RETURNING id`,
			rec.Project, rec.Operation, rec.Variant, plan, rec.ExpectedReadShare, rec.SavingUSDDay, leversJSON,
			rec.Reason, at).Scan(&id)
	})
	if err != nil {
		return 0, pgError(err, "", fmt.Sprintf("operation %s variant %s already has an active plan", rec.Operation, rec.Variant))
	}
	return id, nil
}

// EndCachePlan ends the variant's active plan with reason (replaced, reverted, off or no_model) at t. With no active
// plan it changes nothing and answers nil.
func (s *PG) EndCachePlan(ctx context.Context, project, operation, variant, reason string, at time.Time) error {
	if err := cachePlanEndReason(reason); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE cache_plans SET active = false, ended_at = $5, end_reason = $4
		WHERE project = $1 AND operation = $2 AND variant = $3 AND active`,
		project, operation, variant, reason, at.UTC())
	if err != nil {
		return pgError(err, "", "")
	}
	return nil
}
