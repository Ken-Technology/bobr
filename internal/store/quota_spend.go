// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// quotaColumns is the calls column of each field a quota names. The column comes from this fixed list, so no
// caller text reaches the SQL.
var quotaColumns = map[string]string{"caller": "caller", "tenant": "tenant"}

// QuotaSpend sums what a quota on each value would have counted since since: the trusted rows the operator paid
// for, as newBudgetQuery counts a budget with no payer in its match.
func (s *PG) QuotaSpend(ctx context.Context, project, field string, values []string, since time.Time) (map[string]float64, error) {
	col, ok := quotaColumns[field]
	if !ok {
		return nil, core.Errorf(core.ErrInvalid, "a quota names a caller or a tenant, not %q", field)
	}
	out := map[string]float64{}
	if len(values) == 0 {
		return out, nil
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+col+`, sum(cost_usd)::float8 FROM calls
		WHERE project = $1 AND trusted AND `+budgetPayer+` = 'operator' AND started_at >= $2 AND `+col+` = ANY($3)
		GROUP BY 1`, project, since.UTC(), values)
	var name string
	var sum float64
	_, err := pgx.ForEachRow(rows, []any{&name, &sum}, func() error {
		out[name] = sum
		return nil
	})
	return out, err
}
