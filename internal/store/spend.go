// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The spend report: sums of the ledger, run on the calls table each time.

// spendDate is the UTC date of a ledger row as YYYY-MM-DD.
const spendDate = `to_char(started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')`

// spendUnpriced is the SQL test for a row that ran but has no cost: cost source none, and either usage
// that no price covers or a successful call that reported no usage. A cache hit costs nothing on purpose.
const spendUnpriced = `r.cost_source = 'none' AND (r.units > 0
         OR r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.cache_write_long_tokens
            + r.reasoning_tokens + r.output_tokens > 0
         OR (r.status = 'ok' AND r.cache_status <> 'hit'))`

// spendSums are the sums of one spend row, in the order Spend scans them.
const spendSums = `count(DISTINCT r.call_id),
       coalesce(sum(r.cost_usd), 0)::float8,
       coalesce(sum(r.cost_usd) FILTER (WHERE r.status <> 'ok'), 0)::float8,
       count(DISTINCT r.call_id) FILTER (WHERE ` + spendUnpriced + `),
       coalesce(sum(r.input_tokens), 0)::bigint, coalesce(sum(r.cache_read_tokens), 0)::bigint,
       coalesce(sum(r.cache_write_tokens), 0)::bigint, coalesce(sum(r.cache_write_long_tokens), 0)::bigint,
       coalesce(sum(r.reasoning_tokens), 0)::bigint, coalesce(sum(r.output_tokens), 0)::bigint,
       count(*) FILTER (WHERE r.status <> 'ok')`

// Spend sums the ledger rows of project by f.By, and by UTC day with f.Interval "day". Every row counts,
// whatever its source, unless f.Source, f.Run, f.Tagged, f.Trusted, f.Payer, f.Tenant or f.Caller narrows it. The
// f.Limit keys that cost the most over the whole range keep their rows; the rest is summed into one Others
// row per day, in the database, so a call whose attempts fall on two folded keys counts once. Rows come
// ordered by Day, then by Key (by number for By "tier"), the Others row last of its day.
//
// One more row always comes last, even when no row matches: the total, with Total true and no Key, Day or
// Others. It sums every row the filter keeps with no key and no day, so its Calls and UnpricedCalls count
// each call once: a call that fell back from one vendor to another is one call in the total and one in
// each vendor's row. The rows and the total are read in one statement, so they always agree.
func (s *PG) Spend(ctx context.Context, project string, f core.SpendFilter) ([]core.SpendRow, error) {
	// The key is picked from a fixed list, so no caller text reaches the SQL.
	var key string
	switch f.By {
	case "", "group":
		key = "grp"
	case "operation", "model", "vendor", "status", "run", "lane", "experiment", "source", "payer", "tenant", "variant", "caller":
		key = f.By
	case "tier":
		key = "tier::text"
	case "day":
		key = spendDate
	default:
		return nil, core.Errorf(core.ErrInvalid, "by must be group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller, not %q", f.By)
	}
	day := "''"
	switch f.Interval {
	case "":
	case "day":
		if f.By == "day" {
			return nil, core.Errorf(core.ErrInvalid, "interval day does not go with by day: each row is already one day")
		}
		day = spendDate
	default:
		return nil, core.Errorf(core.ErrInvalid, "interval must be day or empty, not %q", f.Interval)
	}
	var limit any = f.Limit
	switch {
	case f.Limit == 0:
		limit = 10
	case f.Limit < 0 || f.Limit > 1000:
		return nil, core.Errorf(core.ErrInvalid, "limit must be from 1 to 1000, not %d", f.Limit)
	}
	if f.By == "day" {
		limit = nil // LIMIT NULL is no limit: every day keeps its row
	}

	where, args := []string{"project = $1"}, []any{project}
	cond := func(sql string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	if !f.Since.IsZero() {
		cond("started_at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		cond("started_at < $%d", f.Until)
	}
	if f.Group != "" {
		cond("grp = $%d", f.Group)
	}
	if f.Operation != "" {
		cond("operation = $%d", f.Operation)
	}
	if f.Payer != "" {
		cond("payer = $%d", f.Payer)
	}
	if f.Tenant != "" {
		cond(eqSQL("tenant"), f.Tenant)
	}
	if f.Caller != "" {
		cond("caller = $%d", f.Caller)
	}
	if f.Run != "" {
		cond(eqSQL("run"), f.Run)
	}
	if f.Source != "" {
		cond("source = $%d", f.Source)
	}
	if f.Tagged != nil {
		where = append(where, taggedSQL(*f.Tagged))
	}
	if f.Trusted != nil {
		cond("trusted = $%d", *f.Trusted)
	}
	args = append(args, limit)

	// The second SELECT is the total: the same rows r, with no key and no day.
	sql := `WITH r AS (
  SELECT ` + key + ` AS key, ` + day + `::text AS day, call_id, status, cost_usd, cost_source, cache_status, units,
         input_tokens, cache_read_tokens, cache_write_tokens, cache_write_long_tokens, reasoning_tokens, output_tokens
  FROM calls
  WHERE ` + strings.Join(where, " AND ") + `),
top AS (
  SELECT key FROM r GROUP BY key ORDER BY sum(cost_usd) DESC, key COLLATE "C" LIMIT $` + strconv.Itoa(len(args)) + `)
SELECT coalesce(top.key, ''), top.key IS NULL, r.day, false,
       ` + spendSums + `
FROM r LEFT JOIN top ON top.key = r.key
GROUP BY 1, 2, 3
UNION ALL
SELECT '', false, '', true,
       ` + spendSums + `
FROM r`

	rows, _ := s.pool.Query(ctx, sql, args...)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.SpendRow, error) {
		var x core.SpendRow
		err := row.Scan(&x.Key, &x.Others, &x.Day, &x.Total, &x.Calls, &x.CostUSD, &x.WastedCostUSD, &x.UnpricedCalls,
			&x.InputTokens, &x.CacheReadTokens, &x.CacheWriteTokens, &x.CacheWriteLongTokens, &x.ReasoningTokens,
			&x.OutputTokens, &x.Errors)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	// Sorted here, not by the database's collation: keys compare as bytes, tiers as numbers.
	byKey := strings.Compare
	if f.By == "tier" {
		byKey = func(a, b string) int {
			x, _ := strconv.Atoi(a)
			y, _ := strconv.Atoi(b)
			return cmp.Compare(x, y)
		}
	}
	slices.SortFunc(out, func(a, b core.SpendRow) int {
		if a.Total != b.Total { // the total last
			if a.Total {
				return 1
			}
			return -1
		}
		if c := strings.Compare(a.Day, b.Day); c != 0 {
			return c
		}
		if a.Others != b.Others {
			if a.Others {
				return 1
			}
			return -1
		}
		return byKey(a.Key, b.Key)
	})
	return out, nil
}
