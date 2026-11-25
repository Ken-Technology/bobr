// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Alerts: each alert is claimed once in budget_alerts before it is sent, and its delivery is recorded on the row.

// ClaimAlert inserts the alert unless one with the same project, budget, def hash, bucket, window start, kind and
// fraction exists. claimed is false when another process or round claimed it first.
func (s *PG) ClaimAlert(ctx context.Context, a core.BudgetAlert) (id int64, claimed bool, err error) {
	if a.FiredAt.IsZero() {
		a.FiredAt = time.Now().UTC()
	}
	a.ID, a.DeliveredAt, a.DeliveryError = 0, nil, ""
	payload, err := json.Marshal(a)
	if err != nil {
		return 0, false, err
	}
	err = s.pool.QueryRow(ctx, `
		INSERT INTO budget_alerts (project, budget, def_hash, bucket, window_start, kind, threshold, payload, fired_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (project, budget, def_hash, bucket, window_start, kind, threshold) DO NOTHING
		RETURNING id`,
		a.Project, a.Budget, a.DefHash, a.Bucket, a.WindowStart.UTC(), string(a.Kind), a.Fraction, payload, a.FiredAt.UTC()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// MarkAlertDelivered records how the alert's delivery ended. A missing id answers an error wrapping core.ErrNotFound.
func (s *PG) MarkAlertDelivered(ctx context.Context, id int64, deliveredAt *time.Time, deliveryError string) error {
	var at any
	if deliveredAt != nil {
		at = deliveredAt.UTC()
	}
	tag, err := s.pool.Exec(ctx, `UPDATE budget_alerts SET delivered_at = $2, delivery_error = $3 WHERE id = $1`, id, at, deliveryError)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.Errorf(core.ErrNotFound, "budget alert %d does not exist", id)
	}
	return nil
}

// ListBudgetAlerts returns one page of the project's alerts, newest first.
func (s *PG) ListBudgetAlerts(ctx context.Context, f core.BudgetAlertFilter) ([]core.BudgetAlert, error) {
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = 100
	case limit > 1000:
		limit = 1000
	}
	q := `SELECT id, payload, delivered_at, delivery_error FROM budget_alerts WHERE project = $1`
	args := []any{f.Project}
	if f.Budget != "" {
		args = append(args, f.Budget)
		q += fmt.Sprintf(" AND budget = $%d", len(args))
	}
	if f.Kind != "" {
		args = append(args, string(f.Kind))
		q += fmt.Sprintf(" AND kind = $%d", len(args))
	}
	if f.Before > 0 {
		args = append(args, f.Before)
		q += fmt.Sprintf(" AND id < $%d", len(args))
	}
	q += fmt.Sprintf(" ORDER BY id DESC LIMIT %d", limit)
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.BudgetAlert
	for rows.Next() {
		var (
			id          int64
			payload     []byte
			deliveredAt *time.Time
			deliveryErr string
		)
		if err := rows.Scan(&id, &payload, &deliveredAt, &deliveryErr); err != nil {
			return nil, err
		}
		var a core.BudgetAlert
		if err := json.Unmarshal(payload, &a); err != nil {
			return nil, fmt.Errorf("budget alert %d: payload: %w", id, err)
		}
		a.ID, a.DeliveryError = id, deliveryErr
		a.DeliveredAt = nil
		if deliveredAt != nil {
			t := deliveredAt.UTC()
			a.DeliveredAt = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
