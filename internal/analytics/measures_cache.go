// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The cache money measures: what cache reads saved against the input price and what cache writes cost above it.
// Both need each row's price, which lives in the registry's change history rather than in the calls table, so
// post computes them after the SQL: it sums the cache tokens per model version and prices each sum here.

// The measures computed here.
const (
	MeasureCacheSavings      = "cache_savings_usd"
	MeasureCacheWritePremium = "cache_write_premium_usd"
)

// cacheMoney is what one group's cache tokens saved and what its cache writes cost above the input price, with the
// rates and fallbacks of pricing.Pricer: a cache read or cache write rate of 0 bills at the input rate, a long cache
// write rate of 0 at the cache write rate. savings is net of premium, as LiteLLM reports realized savings, so a
// cache that is written and never read shows as a loss. A price with no input rate saves and costs nothing.
func cacheMoney(p core.Price, cacheRead, cacheWrite, cacheWriteLong int64) (savings, premium float64) {
	in := p.Input
	if in == 0 {
		return 0, 0
	}
	or := func(rate, fallback float64) float64 {
		if rate == 0 {
			return fallback
		}
		return rate
	}
	cr := or(p.CacheRead, in)
	cw := or(p.CacheWrite, in)
	cwl := or(p.CacheWriteLong, cw)
	premium = (cw-in)*float64(cacheWrite)/1e6 + (cwl-in)*float64(cacheWriteLong)/1e6
	savings = (in-cr)*float64(cacheRead)/1e6 - premium
	return savings, premium
}

// routePrice is the price a row of model spec m on vendor, vendorModel and lane is billed at: the route entry's
// price when the entry it ran on has one, else m.Price. That entry is the first for that vendor (and that vendor
// model, when set) in the row's lane ("" is sync), since each lane's entry carries that lane's price as the gateway
// bills it; with none in that lane, the first for that vendor and vendor model in any lane. An entry's price
// replaces the model's whole, as pricing.Pricer reads it.
func routePrice(m core.ModelSpec, vendor, vendorModel, lane string) core.Price {
	if lane == "" {
		lane = core.LaneSync
	}
	var entry *core.RouteVendor
	for _, tier := range m.Route {
		for i := range tier.Vendors {
			rv := &tier.Vendors[i]
			if rv.Vendor != vendor || (vendorModel != "" && rv.VendorModel != vendorModel) {
				continue
			}
			if entry == nil || rv.LaneOf() == lane && entry.LaneOf() != lane {
				entry = rv
			}
		}
	}
	if entry != nil && entry.Price != nil {
		return *entry.Price
	}
	return m.Price
}

// modelVersion is one version of one model.
type modelVersion struct {
	name    string
	version int64
}

// modelSpecs reads the spec of every model version asked for. A version above 0 is read from registry_changes
// (kind model, that name and version, after not null); a version of 0, or one with no change row, is read from
// registry_objects when it is not deleted. A model found in neither has no entry, and neither has a spec that
// does not decode: its rows price at 0, never an error. One statement per table, each run only when needed.
func modelSpecs(ctx context.Context, project string, run Runner, want []modelVersion) (map[modelVersion]core.ModelSpec, error) {
	out := map[modelVersion]core.ModelSpec{}
	var names []string
	var versions []int64
	for _, w := range want {
		if w.version > 0 {
			names, versions = append(names, w.name), append(versions, w.version)
		}
	}
	if len(names) > 0 {
		rows, err := run(ctx, "SELECT name, version, after::text FROM registry_changes\n"+
			"WHERE project = "+placeholder(1)+" AND kind = 'model' AND jsonb_typeof(after) = 'object'\n"+
			"  AND (name, version) IN (SELECT * FROM unnest("+placeholder(2)+"::text[], "+placeholder(3)+"::bigint[]))\n"+
			"ORDER BY id", []any{project, names, versions})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if len(r) != 3 {
				return nil, fmt.Errorf("analytics: a model change has %d columns, want 3", len(r))
			}
			name, _ := r[0].(string)
			addSpec(out, modelVersion{name, asInt64(r[1])}, r[2]) // ordered by id: the last write of a version wins
		}
	}

	current := map[string][]modelVersion{}
	var missing []string
	for _, w := range want {
		if _, ok := out[w]; ok {
			continue
		}
		if _, ok := current[w.name]; !ok {
			missing = append(missing, w.name)
		}
		current[w.name] = append(current[w.name], w)
	}
	if len(missing) == 0 {
		return out, nil
	}
	rows, err := run(ctx, "SELECT name, spec::text FROM registry_objects\n"+
		"WHERE project = "+placeholder(1)+" AND kind = 'model' AND NOT deleted AND name = ANY("+placeholder(2)+"::text[])",
		[]any{project, missing})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if len(r) != 2 {
			return nil, fmt.Errorf("analytics: a model has %d columns, want 2", len(r))
		}
		name, _ := r[0].(string)
		for _, w := range current[name] {
			addSpec(out, w, r[1])
		}
	}
	return out, nil
}

// addSpec decodes the scanned JSON text spec as the spec of mv into specs; a spec that does not decode is left out.
func addSpec(specs map[modelVersion]core.ModelSpec, mv modelVersion, spec any) {
	text, _ := spec.(string)
	var m core.ModelSpec
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		return
	}
	specs[mv] = m
}

// asInt64 is a scanned whole number as int64, 0 for anything else.
func asInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	}
	return 0
}
