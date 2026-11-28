// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Price drift: what the drift report reads from the ledger. Token sums and costs only, never call text.

// DriftSums sums the production rows of project with a vendor-reported cost of 0 or more, from since: status ok,
// trusted, through the gateway, no run tag, on the sync lane (a flex or batch lane has its own price) and paid by
// the operator, as a tenant's own key may have its own prices. A negative reported cost is one the pricer ignores
// too. One sum per vendor, model and model version, in that order. Operation is "" (the rows are summed across
// operations), Payer is operator, VendorCostUSD the summed reported cost and First the oldest row. Units leave out
// calls served through a bridge (the fact bridge), whose units the pricer never prices.
func (s *PG) DriftSums(ctx context.Context, project string, since time.Time) ([]core.UsageSum, error) {
	rows, _ := s.pool.Query(ctx, `SELECT vendor, model, model_version, count(*), sum(input_tokens)::bigint,
			sum(cache_read_tokens)::bigint, sum(cache_write_tokens)::bigint, sum(cache_write_long_tokens)::bigint,
			sum(reasoning_tokens)::bigint, sum(output_tokens)::bigint,
			COALESCE(sum(units) FILTER (WHERE NOT facts ? 'bridge'), 0), sum(vendor_cost_usd)::float8, min(started_at)
		FROM calls
		WHERE project = $1 AND started_at >= $2
			AND status = 'ok' AND trusted AND source = $3 AND run = '' AND payer = $4
			AND lane IN ('', 'sync') AND vendor_cost_usd >= 0 AND vendor <> ''
		GROUP BY vendor, model, model_version
		ORDER BY vendor, model, model_version`, project, since, core.SourceGateway, core.PayerOperator)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.UsageSum, error) {
		u := core.UsageSum{Payer: core.PayerOperator}
		err := row.Scan(&u.Vendor, &u.Model, &u.ModelVersion, &u.Calls, &u.InputTokens, &u.CacheReadTokens,
			&u.CacheWriteTokens, &u.CacheWriteLongTokens, &u.ReasoningTokens, &u.OutputTokens, &u.Units,
			&u.VendorCostUSD, &u.First)
		u.First = u.First.UTC()
		return u, err
	})
}
