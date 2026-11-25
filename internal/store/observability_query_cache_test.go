// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// cacheStore opens a store whose project ledgerProject has vendors fake-a and fake-b and model small-1, written
// once per price given (version 1, 2, ...). small-1 routes to fake-a at the model's price, then to fake-b at
// fake-b's own price: input 1 and cache read 0.2 USD per million tokens.
func cacheStore(t *testing.T, prices ...string) *store.PG {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, ledgerProject)
	put := func(kind core.Kind, name, spec string) *core.Object {
		in := core.PutObject{Project: ledgerProject, Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin",
			ActorKind: "key"}
		obj, _, err := st.Put(ctx, in)
		if err != nil {
			t.Fatalf("put %s %s: %v", kind, name, err)
		}
		return obj
	}
	put(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	put(core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`)
	for i, price := range prices {
		obj := put(core.KindModel, "small-1", `{"types":["chat"],"price":`+price+`,"route":[`+
			`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},`+
			`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","price":{"input":1,"cache_read":0.2}}]}]}`)
		if obj.Version != int64(i+1) {
			t.Fatalf("small-1 is version %d, want %d", obj.Version, i+1)
		}
	}
	return st
}

// cacheRow is an ok attempt of op at at, of model at version on vendor (vendor model named as the model), with
// 10 input tokens and the cache reads and writes given.
func cacheRow(op, model string, version int64, vendor string, read, write int64, at time.Time) core.CallRow {
	r := callRow(core.NewID(), 1, op, at)
	r.Model, r.ModelVersion, r.Vendor, r.VendorModel = model, version, vendor, model
	r.Usage = core.Usage{InputTokens: 10, CacheReadTokens: read, CacheWriteTokens: write}
	return r
}

// TestCacheMoneyAtVersion: each row is priced at its model version's price from the change history; version 0 at
// the current spec; a model the registry does not know adds 0 without failing the query.
func TestCacheMoneyAtVersion(t *testing.T) {
	st := cacheStore(t, `{"input":1,"cache_read":0.1}`, `{"input":2,"cache_read":0.5}`)
	at := func(m int) time.Time { return queryT0.Add(time.Duration(m) * time.Minute) }
	queryInsert(t, st,
		cacheRow("cache.versions", "small-1", 1, "fake-a", 1000, 0, at(1)),
		cacheRow("cache.versions", "small-1", 2, "fake-a", 1000, 0, at(2)),
		cacheRow("cache.current", "small-1", 0, "fake-a", 1000, 0, at(3)),
		cacheRow("cache.ghost", "ghost-1", 3, "fake-a", 1000, 0, at(4)),
		cacheRow("cache.none", "small-1", 2, "fake-a", 0, 0, at(5)),
	)
	for op, want := range map[string]string{
		"cache.versions": "0.002400000 0.000000000", // 0.9 x 1000 / 1e6 at version 1, 1.5 x 1000 / 1e6 at version 2
		"cache.current":  "0.001500000 0.000000000", // version 0: the current spec, version 2
		"cache.ghost":    "0.000000000 0.000000000",
		"cache.none":     "0.000000000 0.000000000",
	} {
		res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"cache_savings_usd", "cache_write_premium_usd"},
			Where: "operation:" + op}))
		if got := queryVals(res.Totals.Values); got != want {
			t.Errorf("%s: totals %s, want %s", op, got, want)
		}
		if len(res.Rows) != 1 || queryVals(res.Rows[0].Values) != want {
			t.Errorf("%s: rows %+v, want one row of %s", op, res.Rows, want)
		}
	}
}

// TestCacheMoneyTopNAndCompare: with by and a limit, each group adds to its top row or to _other, and the rows add
// up to the totals; with compare, Previous and Delta are set for both measures, in each row and in the totals.
func TestCacheMoneyTopNAndCompare(t *testing.T) {
	// Each row: 1000 cache reads and 100 cache writes. On fake-a (the model's price) that saves 0.0009 - 0.000025
	// and costs a premium of 0.000025; on fake-b (its own price, no cache write rate) it saves 0.0008.
	st := cacheStore(t, `{"input":1,"cache_read":0.1,"cache_write":1.25,"output":2}`)
	var rows []core.CallRow
	add := func(op, vendor string, n int, at time.Time) {
		for i := range n {
			rows = append(rows, cacheRow(op, "small-1", 1, vendor, 1000, 100, at.Add(time.Duration(i)*time.Minute)))
		}
	}
	add("cache.a", "fake-a", 4, queryT0)
	add("cache.b", "fake-a", 3, queryT0.Add(10*time.Minute))
	add("cache.c", "fake-a", 2, queryT0.Add(20*time.Minute))
	add("cache.d", "fake-b", 1, queryT0.Add(30*time.Minute))
	add("cache.a", "fake-a", 1, queryT0.Add(-2*time.Hour)) // the previous window: [T0 - 5h, T0 - 1h)
	add("cache.z", "fake-a", 1, queryT0.Add(-3*time.Hour))
	queryInsert(t, st, rows...)

	measures := []string{"cache_savings_usd", "cache_write_premium_usd", "attempts"}
	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: measures, By: []string{"operation"}, Limit: 2, Compare: "previous"}))
	got := map[string][3]string{}
	var order []string
	for _, r := range res.Rows {
		order = append(order, r.Keys[0])
		got[r.Keys[0]] = [3]string{queryVals(r.Values), queryVals(r.Previous), queryVals(r.Delta)}
	}
	got["totals"] = [3]string{queryVals(res.Totals.Values), queryVals(res.Totals.Previous), queryVals(res.Totals.Delta)}
	want := map[string][3]string{
		// The two keys with the most rows, then c and d folded: 2 x 0.000875 on fake-a and 0.0008 on fake-b.
		"cache.a": {"0.003500000 0.000100000 4.000000000", "0.000875000 0.000025000 1.000000000", "0.002625000 0.000075000 3.000000000"},
		"cache.b": {"0.002625000 0.000075000 3.000000000", "0.000000000 0.000000000 0.000000000", "0.002625000 0.000075000 3.000000000"},
		"_other":  {"0.002550000 0.000050000 3.000000000", "0.000875000 0.000025000 1.000000000", "0.001675000 0.000025000 2.000000000"},
		"totals":  {"0.008675000 0.000225000 10.000000000", "0.001750000 0.000050000 2.000000000", "0.006925000 0.000175000 8.000000000"},
	}
	if fmt.Sprint(order) != "[cache.a cache.b _other]" || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rows %v\n%v\nwant %v", order, got, want)
	}

	// With an hourly interval the comparison window's buckets come shifted: every group still lands on a row,
	// so the rows add up to the totals in both windows.
	res = queryRun(t, st, queryWindow(core.QuerySpec{Measures: measures[:2], By: []string{"operation"}, Interval: "hour", Limit: 1,
		Compare: "previous"}))
	for i := range 2 {
		var cur, prev float64
		for _, r := range res.Rows {
			cur, prev = cur+*r.Values[i], prev+*r.Previous[i]
		}
		if fmt.Sprintf("%.9f %.9f", cur, prev) != fmt.Sprintf("%.9f %.9f", *res.Totals.Values[i], *res.Totals.Previous[i]) {
			t.Errorf("%s by hour: rows sum to %.9f and %.9f, totals %.9f and %.9f", measures[i], cur, prev,
				*res.Totals.Values[i], *res.Totals.Previous[i])
		}
	}
}

// TestCacheMoneyByLane: a row is priced at its lane's route entry. lane-1 has a sync entry on fake-a with no price
// (the model's: input 1, cache read 0.1) and a batch entry on the same vendor model at half that; a sync and a batch
// row of 1000 cache reads each save 0.0009 and 0.00045.
func TestCacheMoneyByLane(t *testing.T) {
	st := cacheStore(t)
	in := core.PutObject{Project: ledgerProject, Kind: core.KindModel, Name: "lane-1", Reason: "test", Actor: "admin", ActorKind: "key",
		Spec: json.RawMessage(`{"types":["chat"],"price":{"input":1,"cache_read":0.1},"route":[` +
			`{"vendors":[{"vendor":"fake-a","vendor_model":"lane-1"}]},` +
			`{"vendors":[{"vendor":"fake-a","vendor_model":"lane-1","lane":"batch","price":{"input":0.5,"cache_read":0.05}}]}]}`)}
	if _, _, err := st.Put(context.Background(), in); err != nil {
		t.Fatalf("put lane-1: %v", err)
	}
	syncRow := cacheRow("cache.lanes", "lane-1", 1, "fake-a", 1000, 0, queryT0.Add(time.Minute))
	batchRow := cacheRow("cache.lanes", "lane-1", 1, "fake-a", 1000, 0, queryT0.Add(2*time.Minute))
	batchRow.Lane = core.LaneBatch
	queryInsert(t, st, syncRow, batchRow)

	res := queryRun(t, st, queryWindow(core.QuerySpec{Measures: []string{"cache_savings_usd"}, Where: "operation:cache.lanes"}))
	if got := queryVals(res.Totals.Values); got != "0.001350000" {
		t.Errorf("totals %s, want 0.001350000: 0.0009 for the sync row and 0.00045 for the batch row", got)
	}
}

// TestCacheMoneyFoldsInSQL: with a breakdown the cache statement folds the keys outside the top N in the database,
// so it returns at most limit + 1 keys however many the window holds, and the folded keys land on _other even when a
// top key is "" (as a folded key's null scans). Tenant "" has 5 rows and is the one top key; 30 other tenants have
// one row each. Each row saves 0.0009.
func TestCacheMoneyFoldsInSQL(t *testing.T) {
	st := cacheStore(t, `{"input":1,"cache_read":0.1}`)
	var rows []core.CallRow
	for i := range 35 {
		r := cacheRow("cache.fold", "small-1", 1, "fake-a", 1000, 0, queryT0.Add(time.Duration(i)*time.Minute))
		r.Tenant = ""
		if i >= 5 {
			r.Tenant = fmt.Sprintf("t%02d", i)
		}
		rows = append(rows, r)
	}
	queryInsert(t, st, rows...)

	ctx := context.Background()
	run, done := st.QueryRunner(ctx)
	defer done()
	cacheRows := -1
	counted := func(ctx context.Context, sql string, args []any) ([][]any, error) {
		out, err := run(ctx, sql, args)
		if strings.Contains(sql, "WHERE r.cache_read_tokens > 0") {
			cacheRows = len(out)
		}
		return out, err
	}
	q := queryWindow(core.QuerySpec{Measures: []string{"cache_savings_usd"}, By: []string{"tenant"}, Limit: 1, Where: "operation:cache.fold"})
	res, err := analytics.Run(ctx, ledgerProject, q, time.Now().UTC(), counted)
	if err != nil {
		t.Fatal(err)
	}
	if cacheRows < 1 || cacheRows > 2 {
		t.Errorf("the cache statement returned %d rows, want at most limit + 1 = 2", cacheRows)
	}
	got := map[string]string{"totals": queryVals(res.Totals.Values)}
	for _, r := range res.Rows {
		got[r.Keys[0]] = queryVals(r.Values)
	}
	want := map[string]string{"": "0.004500000", "_other": "0.027000000", "totals": "0.031500000"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}
