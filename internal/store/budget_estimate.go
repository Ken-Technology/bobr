// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Hold estimates: the ledger's recent tries, which seed the budget hold estimator.

// RecentTryCosts answers, for every project, the newest perKey tries per (project, operation, model,
// vendor) started at since or later, oldest first. A try is a trusted row sent to a vendor: it names its
// vendor (a response-cache hit names none), with status ok, or error with an error kind other than budget,
// limited, circuit_open and privacy. Its Tokens is input + cache read + cache write + long cache write +
// reasoning + output tokens.
func (s *PG) RecentTryCosts(ctx context.Context, since time.Time, perKey int) ([]core.TryCost, error) {
	rows, _ := s.pool.Query(ctx, recentTryCostsSQL, since, perKey)
	defer rows.Close()
	var out []core.TryCost
	for rows.Next() {
		var c core.TryCost
		if err := rows.Scan(&c.Project, &c.Operation, &c.Model, &c.Vendor, &c.CostUSD, &c.Tokens, &c.StartedAt); err != nil {
			return nil, err
		}
		c.StartedAt = c.StartedAt.UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// recentTryCostsSQL is RecentTryCosts' query. It reads one project at a time, so each read is a range of
// calls_project_time (project, started_at) and the seed never scans the whole ledger; every row's project
// is in projects, whose rows are never deleted. error_kind is NOT NULL with an empty default, so an ok row
// passes the NOT IN.
const recentTryCostsSQL = `
	SELECT t.project, t.operation, t.model, t.vendor, t.cost_usd::float8, t.tokens, t.started_at
	FROM projects p CROSS JOIN LATERAL (
		SELECT project, operation, model, vendor, cost_usd,
			(input_tokens + cache_read_tokens + cache_write_tokens + cache_write_long_tokens + reasoning_tokens + output_tokens)::bigint AS tokens,
			started_at,
			row_number() OVER (PARTITION BY operation, model, vendor ORDER BY started_at DESC, id DESC) AS rn
		FROM calls
		WHERE project = p.name AND started_at >= $1 AND trusted AND vendor <> '' AND status IN ('ok', 'error')
			AND error_kind NOT IN ('budget', 'limited', 'circuit_open', 'privacy')
	) t
	WHERE t.rn <= $2
	ORDER BY t.started_at, t.project, t.operation, t.model, t.vendor`
