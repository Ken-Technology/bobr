// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ActiveCachePlans reads every active plan of every project, ordered by project, operation and variant,
// for the planner's in-memory plan source. A row whose plan or levers do not decode is skipped, so one bad
// row hides no other plan; the error says so only when rows were read and none decoded. An empty table
// gives an empty slice and no error.
func (s *PG) ActiveCachePlans(ctx context.Context) ([]core.CachePlanRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, project, operation, variant, plan, expected_read_share, saving_usd_day, levers, reason,
			active, created_at, ended_at, end_reason
		FROM cache_plans WHERE active ORDER BY project, operation, variant`)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.CachePlanRecord{}
	bad := 0
	for rows.Next() {
		var r core.CachePlanRecord
		var plan, levers []byte
		if err := rows.Scan(&r.ID, &r.Project, &r.Operation, &r.Variant, &plan, &r.ExpectedReadShare, &r.SavingUSDDay,
			&levers, &r.Reason, &r.Active, &r.CreatedAt, &r.EndedAt, &r.EndReason); err != nil {
			return nil, pgError(err, "", "")
		}
		if json.Unmarshal(plan, &r.Plan) != nil || json.Unmarshal(levers, &r.Levers) != nil {
			bad++
			continue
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
	if bad > 0 && len(out) == 0 {
		return nil, fmt.Errorf("cache plans: %d active plans do not decode", bad)
	}
	return out, nil
}
