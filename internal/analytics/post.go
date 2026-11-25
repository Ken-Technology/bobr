// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"fmt"
	"math"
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
// tokens per key, model, model version, vendor and vendor model; modelSpecs reads the price of each model version
// from the registry; each group is priced in Go (routePrice, cacheMoney) and added to its row and to the totals.
func post(ctx context.Context, sc Scope, run Runner, res *core.QueryResult) error {
	at := [2]int{measureIndex(res, MeasureCacheSavings), measureIndex(res, MeasureCacheWritePremium)}
	if at[0] < 0 && at[1] < 0 {
		return nil
	}
	rows, totals, err := cacheFill(ctx, sc, run)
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
	rows, totals, err = cacheFill(ctx, *sc.Prev, run)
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
// the whole window. A group of a key outside sc.Top goes to that key's _other row (its time bucket kept).
func cacheFill(ctx context.Context, sc Scope, run Runner) (map[string]cacheMoneySums, cacheMoneySums, error) {
	n := len(sc.Keys)
	group := make([]string, n+4)
	for i := range group {
		group[i] = strconv.Itoa(i + 1)
	}
	sql := "SELECT " + strings.Join(append(append([]string{}, sc.Keys...),
		"r.model", "r.model_version", "r.vendor", "r.vendor_model",
		"sum(r.cache_read_tokens)::bigint", "sum(r.cache_write_tokens)::bigint", "sum(r.cache_write_long_tokens)::bigint"), ", ") + "\n" +
		"FROM " + sc.Rows + " AS r\n" +
		"WHERE r.cache_read_tokens > 0 OR r.cache_write_tokens > 0 OR r.cache_write_long_tokens > 0\n" +
		"GROUP BY " + strings.Join(group, ", ")
	scanned, err := run(ctx, sql, sc.Args)
	if err != nil {
		return nil, cacheMoneySums{}, err
	}

	type cacheGroup struct {
		target              string
		mv                  modelVersion
		vendor, vendorModel string
		tokens              [3]int64 // cache read, cache write, cache write long
	}
	groups := make([]cacheGroup, 0, len(scanned))
	var want []modelVersion
	seen := map[modelVersion]bool{}
	for _, s := range scanned {
		if len(s) != n+7 {
			return nil, cacheMoneySums{}, fmt.Errorf("analytics: a cache group has %d columns, want %d", len(s), n+7)
		}
		keys := make([]string, n)
		for i := range keys {
			keys[i] = keyString(s[i])
		}
		target := strings.Join(keys, "\x00")
		if sc.Top != nil && !sc.Top[target] {
			for i := range sc.Spec.By {
				keys[i] = otherKey
			}
			target = strings.Join(keys, "\x00")
		}
		name, _ := s[n].(string)
		g := cacheGroup{target: target, mv: modelVersion{name, asInt64(s[n+1])}}
		g.vendor, _ = s[n+2].(string)
		g.vendorModel, _ = s[n+3].(string)
		for i := range g.tokens {
			g.tokens[i] = asInt64(s[n+4+i])
		}
		groups = append(groups, g)
		if !seen[g.mv] {
			seen[g.mv] = true
			want = append(want, g.mv)
		}
	}
	specs, err := modelSpecs(ctx, sc.Project, run, want)
	if err != nil {
		return nil, cacheMoneySums{}, err
	}

	rows := map[string]cacheMoneySums{}
	var totals cacheMoneySums
	for _, g := range groups {
		spec, ok := specs[g.mv]
		if !ok {
			continue // a model with no spec at that version prices at 0
		}
		savings, premium := cacheMoney(routePrice(spec, g.vendor, g.vendorModel), g.tokens[0], g.tokens[1], g.tokens[2])
		sums := rows[g.target]
		sums[0], sums[1] = sums[0]+savings, sums[1]+premium
		rows[g.target] = sums
		totals[0], totals[1] = totals[0]+savings, totals[1]+premium
	}
	return rows, totals, nil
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
