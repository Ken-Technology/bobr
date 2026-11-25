// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// postBuilt turns on the measures marked AfterAggregation. While it is false the builder answers a request for one
// of them "measure <name> is not built yet".
const postBuilt = true

// cacheMoneySums are the two cache money measures of one row or of the totals: savings, then premium.
type cacheMoneySums [2]float64

// post computes the measures marked AfterAggregation after the SQL and adds them to res: their columns are in
// res.Columns and their values start at 0 (measureIndex finds each). It also fills Previous of each row and of the
// totals from sc.Prev, the comparison window; the builder computes Delta after it. Run calls it after the main
// statements whenever a requested measure has AfterAggregation.
//
// The two measures are cache_savings_usd and cache_write_premium_usd. Per window, one statement sums the cache
// tokens per key (the keys outside the top N folded), model, model version, vendor, vendor model and lane;
// modelSpecs reads the price of each model version from the registry; each group is priced in Go (routePrice,
// cacheMoney) and added to its row and to the totals.
func post(ctx context.Context, sc Scope, run Runner, res *core.QueryResult) error {
	at := [2]int{measureIndex(res, MeasureCacheSavings), measureIndex(res, MeasureCacheWritePremium)}
	if at[0] < 0 && at[1] < 0 {
		return nil
	}
	// The specs read so far, and every version asked for: the comparison window reads only versions not yet asked.
	specs, asked := map[modelVersion]core.ModelSpec{}, map[modelVersion]bool{}
	rows, totals, err := cacheFill(ctx, sc, run, specs, asked)
	if err != nil {
		return err
	}
	for i := range res.Rows {
		setMoney(res.Rows[i].Values, at, rows[strings.Join(res.Rows[i].Keys, "\x00")])
	}
	setMoney(res.Totals.Values, at, totals)
	if sc.Prev == nil {
		return nil
	}
	// The comparison window's buckets come shifted from its Keys, so its rows match the answer's by their keys.
	rows, totals, err = cacheFill(ctx, *sc.Prev, run, specs, asked)
	if err != nil {
		return err
	}
	for i := range res.Rows {
		setMoney(res.Rows[i].Previous, at, rows[strings.Join(res.Rows[i].Keys, "\x00")])
	}
	setMoney(res.Totals.Previous, at, totals)
	return nil
}

// cacheFill computes the cache money of one window: per row of the answer, by its keys joined with "\x00", and over
// the whole window.
//
// With a breakdown the statement folds the keys outside sc.Top into _other itself, as the builder's top-N statement
// does: the top keys come as one array parameter per by key (topKeys), and a row whose keys are not among them gets
// null keys. So it returns at most (limit + 1) keys per time bucket, model version, vendor, vendor model and lane,
// however many distinct keys the window holds. A group with null keys, or (a safety net) with keys sc.Top lacks, goes
// to its _other row, its time bucket kept.
//
// specs holds the model specs read so far and asked every version already asked for; cacheFill reads the rest
// (modelSpecs) and adds them to both, so a second window reads the registry only for versions the first lacked.
func cacheFill(ctx context.Context, sc Scope, run Runner, specs map[modelVersion]core.ModelSpec, asked map[modelVersion]bool) (
	map[string]cacheMoneySums, cacheMoneySums, error) {
	n, by := len(sc.Keys), len(sc.Spec.By)
	exprs, args := slices.Clone(sc.Keys), slices.Clone(sc.Args)
	from := "FROM " + sc.Rows + " AS r"
	if sc.Top != nil {
		arrays, cols, join := make([]string, by), make([]string, by), make([]string, by)
		for k, values := range topKeys(sc.Top, by) {
			args = append(args, values)
			arrays[k], cols[k] = placeholder(len(args))+"::text[]", "k"+strconv.Itoa(k+1)
			join[k] = sc.Keys[k] + " = t." + cols[k]
			exprs[k] = "CASE WHEN t.k1 IS NOT NULL THEN " + sc.Keys[k] + " END"
		}
		from += " LEFT JOIN unnest(" + strings.Join(arrays, ", ") + ") AS t(" + strings.Join(cols, ", ") + ") ON " +
			strings.Join(join, " AND ")
	}
	group := make([]string, n+5)
	for i := range group {
		group[i] = strconv.Itoa(i + 1)
	}
	sql := "SELECT " + strings.Join(append(exprs,
		"r.model", "r.model_version", "r.vendor", "r.vendor_model", "r.lane",
		"sum(r.cache_read_tokens)::bigint", "sum(r.cache_write_tokens)::bigint", "sum(r.cache_write_long_tokens)::bigint"), ", ") + "\n" +
		from + "\n" +
		"WHERE r.cache_read_tokens > 0 OR r.cache_write_tokens > 0 OR r.cache_write_long_tokens > 0\n" +
		"GROUP BY " + strings.Join(group, ", ")
	scanned, err := run(ctx, sql, args)
	if err != nil {
		return nil, cacheMoneySums{}, err
	}

	type cacheGroup struct {
		target                    string
		mv                        modelVersion
		vendor, vendorModel, lane string
		tokens                    [3]int64 // cache read, cache write, cache write long
	}
	groups := make([]cacheGroup, 0, len(scanned))
	var want []modelVersion
	for _, s := range scanned {
		if len(s) != n+8 {
			return nil, cacheMoneySums{}, fmt.Errorf("analytics: a cache group has %d columns, want %d", len(s), n+8)
		}
		keys := make([]string, n)
		for i := range keys {
			keys[i] = keyString(s[i])
		}
		target := strings.Join(keys, "\x00")
		// Null keys are the fold; the check of sc.Top only guards it, since a top key may be "" as a null scans.
		if sc.Top != nil && (s[0] == nil || !sc.Top[target]) {
			for i := range by {
				keys[i] = otherKey
			}
			target = strings.Join(keys, "\x00")
		}
		name, _ := s[n].(string)
		g := cacheGroup{target: target, mv: modelVersion{name, asInt64(s[n+1])}}
		g.vendor, _ = s[n+2].(string)
		g.vendorModel, _ = s[n+3].(string)
		g.lane, _ = s[n+4].(string)
		for i := range g.tokens {
			g.tokens[i] = asInt64(s[n+5+i])
		}
		groups = append(groups, g)
		if !asked[g.mv] {
			asked[g.mv] = true
			want = append(want, g.mv)
		}
	}
	read, err := modelSpecs(ctx, sc.Project, run, want)
	if err != nil {
		return nil, cacheMoneySums{}, err
	}
	maps.Copy(specs, read)

	rows := map[string]cacheMoneySums{}
	var totals cacheMoneySums
	for _, g := range groups {
		spec, ok := specs[g.mv]
		if !ok {
			continue // a model with no spec at that version prices at 0
		}
		savings, premium := cacheMoney(routePrice(spec, g.vendor, g.vendorModel, g.lane), g.tokens[0], g.tokens[1], g.tokens[2])
		sums := rows[g.target]
		sums[0], sums[1] = sums[0]+savings, sums[1]+premium
		rows[g.target] = sums
		totals[0], totals[1] = totals[0]+savings, totals[1]+premium
	}
	return rows, totals, nil
}

// topKeys are the distinct by keys of top (its joined keys without the time bucket), sorted, as one column of values
// per by key: the arrays the cache statement unnests. Postgres text holds no NUL byte, so "\x00" splits them.
func topKeys(top map[string]bool, by int) [][]string {
	seen := map[string]bool{}
	var tuples []string
	for joined := range top {
		if parts := strings.SplitN(joined, "\x00", by+1); len(parts) >= by {
			if t := strings.Join(parts[:by], "\x00"); !seen[t] {
				seen[t] = true
				tuples = append(tuples, t)
			}
		}
	}
	slices.Sort(tuples)
	cols := make([][]string, by)
	for k := range cols {
		cols[k] = make([]string, 0, len(tuples))
	}
	for _, t := range tuples {
		for k, v := range strings.SplitN(t, "\x00", by) {
			cols[k] = append(cols[k], v)
		}
	}
	return cols
}

// setMoney puts sums into values at the measures' indexes (at; -1 is a measure the query does not ask for), each
// rounded to 9 decimals as costs are. A nil values (no comparison window) is left as it is.
func setMoney(values []*float64, at [2]int, sums cacheMoneySums) {
	for k, i := range at {
		if i >= 0 && i < len(values) {
			v := round9(sums[k])
			values[i] = &v
		}
	}
}

// round9 rounds an amount in USD to 9 decimals; -0 becomes 0.
func round9(usd float64) float64 {
	if r := math.Round(usd*1e9) / 1e9; r != 0 {
		return r
	}
	return 0
}
