// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// near reports whether got is want to 1e-12.
func near(got, want float64) bool { return math.Abs(got-want) < 1e-12 }

// TestCacheMoney: savings are what cache reads saved against the input rate, net of the premium; the premium is
// what cache writes cost above it. A cache rate of 0 falls back as pricing.Pricer bills it; no input rate is 0.
func TestCacheMoney(t *testing.T) {
	for _, c := range []struct {
		name                     string
		p                        core.Price
		read, write, writeLong   int64
		wantSavings, wantPremium float64
	}{
		{"cache read", core.Price{Input: 1, CacheRead: 0.1}, 800, 0, 0, 0.00072, 0},
		{"cache write", core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25}, 800, 100, 0, 0.000695, 0.000025},
		{"no cache prices", core.Price{Input: 1, Output: 2}, 800, 100, 50, 0, 0},
		{"long write at cache write", core.Price{Input: 1, CacheWrite: 2}, 0, 0, 50, -0.00005, 0.00005},
		{"long write at its own", core.Price{Input: 1, CacheWrite: 2, CacheWriteLong: 3}, 0, 0, 50, -0.0001, 0.0001},
		{"written, never read", core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25}, 0, 1000, 0, -0.00025, 0.00025},
		{"no input price", core.Price{CacheRead: 0.1, CacheWrite: 1.25, Output: 2}, 800, 100, 50, 0, 0},
		{"no price", core.Price{}, 800, 100, 50, 0, 0},
	} {
		savings, premium := cacheMoney(c.p, c.read, c.write, c.writeLong)
		if !near(savings, c.wantSavings) || !near(premium, c.wantPremium) {
			t.Errorf("%s: savings %v premium %v, want %v %v", c.name, savings, premium, c.wantSavings, c.wantPremium)
		}
	}
}

// TestRoutePrice: the first route entry for the row's vendor (and vendor model) in the row's lane bills at its own
// price, whole, when it has one; otherwise the model's price applies. With no entry in the row's lane, the first
// entry for the vendor in any lane decides.
func TestRoutePrice(t *testing.T) {
	model := core.Price{Input: 1, CacheRead: 0.1}
	entry := core.Price{Input: 3, Output: 4}
	m := core.ModelSpec{Price: model, Route: []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1-b", Price: &entry}}},
	}}
	if got := routePrice(m, "fake-b", "small-1-b", core.LaneSync); !reflect.DeepEqual(got, entry) {
		t.Errorf("fake-b: %+v, want the entry's price %+v", got, entry)
	}
	// Whole: the entry's cache read of 0 falls back to its own input, not to the model's cache read.
	if s, _ := cacheMoney(routePrice(m, "fake-b", "small-1-b", core.LaneSync), 1000, 0, 0); s != 0 {
		t.Errorf("fake-b savings %v, want 0", s)
	}
	if got := routePrice(m, "fake-a", "small-1", core.LaneSync); !reflect.DeepEqual(got, model) {
		t.Errorf("fake-a with no entry price: %+v, want the model's %+v", got, model)
	}
	if got := routePrice(m, "fake-b", "other-model", core.LaneSync); !reflect.DeepEqual(got, model) {
		t.Errorf("fake-b on another vendor model: %+v, want the model's %+v", got, model)
	}
	if got := routePrice(m, "fake-b", "", core.LaneSync); !reflect.DeepEqual(got, entry) {
		t.Errorf("fake-b with no vendor model: %+v, want the entry's %+v", got, entry)
	}
	if got := routePrice(m, "fake-c", "small-1", core.LaneSync); !reflect.DeepEqual(got, model) {
		t.Errorf("a vendor off the route: %+v, want the model's %+v", got, model)
	}
	// A batch row of a vendor whose only entry is sync: that entry decides.
	if got := routePrice(m, "fake-b", "small-1-b", core.LaneBatch); !reflect.DeepEqual(got, entry) {
		t.Errorf("fake-b batch with no batch entry: %+v, want the sync entry's %+v", got, entry)
	}

	// One vendor and vendor model in two lanes, each lane's entry with its own price or none.
	batch, flex := core.Price{Input: 0.5, CacheRead: 0.05}, core.Price{Input: 0.7, CacheRead: 0.07}
	lanes := core.ModelSpec{Price: model, Route: []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch, Price: &batch}}},
	}}
	flexFirst := core.ModelSpec{Price: model, Route: []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneFlex, Price: &flex}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneSync}}},
	}}
	for _, c := range []struct {
		name string
		m    core.ModelSpec
		lane string
		want core.Price
	}{
		{"a batch row bills at the batch entry's price", lanes, core.LaneBatch, batch},
		{"a sync row bills at the sync entry, which has no price", lanes, core.LaneSync, model},
		{"a row with no lane is sync", lanes, "", model},
		{"a flex row with no flex entry: the first entry", lanes, core.LaneFlex, model},
		{"a sync row after a flex entry: the sync entry", flexFirst, core.LaneSync, model},
		{"a flex row: the flex entry", flexFirst, core.LaneFlex, flex},
		{"a batch row with no batch entry: the first entry, flex", flexFirst, core.LaneBatch, flex},
	} {
		if got := routePrice(c.m, "fake-a", "small-1", c.lane); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// cacheRunner answers the statements of a query with the cache measures: one row of zeros for the totals, the
// scripted groups for the cache statement, and the scripted specs for the two registry statements.
type cacheRunner struct {
	width            int // measures of the query
	groups, versions [][]any
	current          [][]any
	sql              []string
}

// run records each statement and answers it. It skips rollupNoJIT, a setting rather than a statement of the query.
func (c *cacheRunner) run(ctx context.Context, sql string, args []any) ([][]any, error) {
	if sql == rollupNoJIT {
		return [][]any{{""}}, nil
	}
	c.sql = append(c.sql, sql)
	switch {
	case strings.Contains(sql, "FROM registry_changes"):
		return c.versions, nil
	case strings.Contains(sql, "FROM registry_objects"):
		return c.current, nil
	case strings.Contains(sql, "WHERE r.cache_read_tokens > 0"):
		return c.groups, nil
	}
	row := make([]any, c.width)
	for i := range row {
		row[i] = 0.0
	}
	return [][]any{row}, nil
}

// TestCacheMoneyNoCacheMeasure: a query without the two measures runs no extra statement; one with them over no
// cache rows runs one more and reads no registry; with cache rows it reads each table once, and a version with no
// change row is priced at the current spec. With compare, the comparison window reads no version the current
// window already read.
func TestCacheMoneyNoCacheMeasure(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()

	r := &cacheRunner{width: 2}
	if _, err := Run(ctx, "demo", core.QuerySpec{Measures: []string{"calls", "cost_usd"}}, now, r.run); err != nil || len(r.sql) != 1 {
		t.Fatalf("no cache measure: %v, %d statements, want 1", err, len(r.sql))
	}

	r = &cacheRunner{width: 2}
	res, err := Run(ctx, "demo", core.QuerySpec{Measures: []string{"calls", MeasureCacheSavings}}, now, r.run)
	if err != nil || len(r.sql) != 2 || *res.Totals.Values[1] != 0 || *res.Rows[0].Values[1] != 0 {
		t.Fatalf("no cache rows: %v, %d statements, want 2 and savings 0", err, len(r.sql))
	}
	if strings.Count(r.sql[1], "$") != 3 {
		t.Errorf("the cache statement takes the window's 3 parameters:\n%s", r.sql[1])
	}

	r = &cacheRunner{width: 2,
		groups: [][]any{
			{"small-1", int64(1), "fake-a", "small-1", "sync", int64(1000), int64(0), int64(0)},
			{"small-1", int64(7), "fake-a", "small-1", "sync", int64(1000), int64(100), int64(0)}, // no change row: current spec
			{"ghost-1", int64(0), "fake-a", "ghost-1", "sync", int64(1000), int64(0), int64(0)},   // no registry object: 0
		},
		versions: [][]any{{"small-1", int64(1), `{"price":{"input":1,"cache_read":0.1},"route":[]}`}},
		current:  [][]any{{"small-1", `{"price":{"input":2,"cache_read":0.5,"cache_write":2.5},"route":[]}`}},
	}
	q := core.QuerySpec{Measures: []string{MeasureCacheWritePremium, MeasureCacheSavings}}
	if res, err = Run(ctx, "demo", q, now, r.run); err != nil || len(r.sql) != 4 {
		t.Fatalf("cache rows: %v, %d statements, want 4", err, len(r.sql))
	}
	// 0.9 x 1000 / 1e6 at version 1; 1.5 x 1000 / 1e6 - 0.5 x 100 / 1e6 at the current spec.
	if p, s := *res.Totals.Values[0], *res.Totals.Values[1]; p != 0.00005 || s != 0.00235 {
		t.Errorf("totals premium %v savings %v, want 0.00005 0.00235", p, s)
	}
	if p, s := *res.Rows[0].Values[0], *res.Rows[0].Values[1]; p != 0.00005 || s != 0.00235 {
		t.Errorf("the one row: premium %v savings %v, want the totals", p, s)
	}

	// Both windows answer the same groups: the totals of each, then the cache statement and both registry tables
	// for the current window, and only the cache statement for the comparison window.
	r.sql = nil
	q.Compare = ComparePrevious
	if res, err = Run(ctx, "demo", q, now, r.run); err != nil || len(r.sql) != 6 {
		t.Fatalf("cache rows with compare: %v, %d statements, want 6:\n%s", err, len(r.sql), strings.Join(r.sql, "\n\n"))
	}
	if p, s := *res.Totals.Previous[0], *res.Totals.Previous[1]; p != 0.00005 || s != 0.00235 {
		t.Errorf("totals previous premium %v savings %v, want 0.00005 0.00235", p, s)
	}
}
