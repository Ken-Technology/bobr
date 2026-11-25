// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListVerdictDaily returns the verdict_daily rows of f.Project from f.FirstDay to f.LastDay, both included, of
// f.Operation and f.Question when they are set, ordered by operation, question, kind, vendor, vendor model, day
// and choice. The days are the UTC dates of f's times, compared as dates: no SQL date function runs, so the
// session's time zone never moves a day. No row is an empty slice, never nil.
func (s *PG) ListVerdictDaily(ctx context.Context, f core.VerdictFilter) ([]core.VerdictDaily, error) {
	where, args := []string{"project = $1", "day >= $2", "day <= $3"}, []any{f.Project, verdictDay(f.FirstDay), verdictDay(f.LastDay)}
	cond := func(sql string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	if f.Operation != "" {
		cond("operation = $%d", f.Operation)
	}
	if f.Question != "" {
		cond("question_id = $%d", f.Question)
	}
	rows, _ := s.pool.Query(ctx, `SELECT project, operation, question_id, kind, vendor, vendor_model, day, choice, n, abstained,
		sum_num, sum_num_sq
		FROM verdict_daily
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY operation COLLATE "C", question_id COLLATE "C", kind COLLATE "C", vendor COLLATE "C",
			vendor_model COLLATE "C", day, choice COLLATE "C"`, args...)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.VerdictDaily, error) {
		var d core.VerdictDaily
		err := row.Scan(&d.Project, &d.Operation, &d.QuestionID, &d.Kind, &d.Vendor, &d.VendorModel, &d.Day, &d.Choice,
			&d.N, &d.Abstained, &d.SumNum, &d.SumNumSq)
		d.Day = verdictDay(d.Day)
		return d, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.VerdictDaily{}
	}
	return out, nil
}
