// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// explainPut writes budget name of project with spec, and answers the spec with its defaults.
func explainPut(t *testing.T, st *store.PG, project, name, spec string) core.BudgetSpec {
	t.Helper()
	in := core.PutObject{Project: project, Kind: core.KindBudget, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	if _, _, err := st.Put(context.Background(), in); err != nil {
		t.Fatalf("put budget %s: %v", name, err)
	}
	return budgetSpec(t, spec)
}

// explainRead reads budget name's counter and ledger in the window holding now, and fails unless the
// reading is stable and they agree bucket by bucket to 1e-9.
func explainRead(t *testing.T, st *store.PG, name string, spec core.BudgetSpec, now time.Time) store.BudgetReading {
	t.Helper()
	start, _ := spec.WindowAt(now)
	r, err := store.ReadBudget(context.Background(), st, "demo", name, spec, start)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	if !r.Stable {
		t.Errorf("%s: the reading is not stable", name)
	}
	for _, m := range []map[string]float64{r.CounterBuckets, r.LedgerBuckets} {
		for b := range m {
			if d := r.CounterBuckets[b] - r.LedgerBuckets[b]; math.Abs(d) > 1e-9 {
				t.Errorf("%s bucket %q: counter %g, ledger %g", name, b, r.CounterBuckets[b], r.LedgerBuckets[b])
			}
		}
	}
	if math.Abs(r.Counter-r.Ledger) > 1e-9 {
		t.Errorf("%s: counter %g, ledger %g", name, r.Counter, r.Ledger)
	}
	return r
}

// explainRows is one row of each kind the counter must agree with the ledger on, all in the window holding
// now but the last, which is in the window before it.
func explainRows(now time.Time) []core.CallRow {
	with := func(vendor string, cost float64, f func(r *core.CallRow)) core.CallRow {
		r := countRow(vendor, "", cost, now)
		r.Usage = core.Usage{InputTokens: 10, CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 4, ReasoningTokens: 5, OutputTokens: 6}
		if f != nil {
			f(&r)
		}
		return r
	}
	failed := func(kind core.ErrorKind) func(r *core.CallRow) {
		return func(r *core.CallRow) { r.Status, r.ErrorKind = "error", kind }
	}
	monthStart, _ := core.BudgetSpec{Limit: 1}.WindowAt(now)
	return []core.CallRow{
		with("fake-a", 0.5, nil),
		with("fake-b", 0.25, nil),
		with("fake-a", 0.001, failed("rate_limit")),
		with("fake-b", 0, failed(core.ErrBudget)),
		with("fake-a", 0, failed(core.ErrLimited)),
		with("fake-a", 0, failed(core.ErrCircuitOpen)),
		with("fake-b", 0, failed(core.ErrPrivacy)),
		with("fake-a", 0, failed("")),
		with("fake-a", 0, func(r *core.CallRow) { r.Status, r.ErrorKind = "refused", core.ErrBudget }),
		with("fake-a", 0.125, func(r *core.CallRow) { r.Payer = core.PayerTenant; r.Tenant = "t1" }),
		with("fake-b", 0.0625, func(r *core.CallRow) { r.Payer = core.PayerOperator }),
		with("fake-a", 0.03125, func(r *core.CallRow) { r.Payer = "" }),
		with("fake-a", 7, func(r *core.CallRow) { r.Trusted, r.Source = false, core.SourceIngest }),
		with("fake-a", 3, func(r *core.CallRow) { r.StartedAt = monthStart.Add(-time.Hour) }),
	}
}

func TestLedgerSumMatchesCounter(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	now := time.Now().UTC()
	specs := map[string]core.BudgetSpec{}
	for _, m := range []string{"usd", "tokens", "calls"} {
		specs[m] = explainPut(t, st, "demo", m, `{"metric":"`+m+`","split_by":["vendor"],"limit":1000}`)
		specs[m+"-flat"] = explainPut(t, st, "demo", m+"-flat", `{"metric":"`+m+`","limit":1000}`)
	}
	specs["tenant-paid"] = explainPut(t, st, "demo", "tenant-paid", `{"match":{"payer":["tenant"]},"limit":1000}`)
	specs["except-b"] = explainPut(t, st, "demo", "except-b", `{"metric":"calls","exclude":{"vendor":["fake-b"],"payer":["operator"]},"limit":1000}`)
	if _, err := st.InsertCalls(ctx, explainRows(now)); err != nil {
		t.Fatal(err)
	}

	// Counted by task 02's Go helpers as the rows came in, the counter already equals the SQL; a recount
	// gives the same.
	want := map[string]float64{
		"usd": 0.5 + 0.25 + 0.001 + 0.0625 + 0.03125, "usd-flat": 0.5 + 0.25 + 0.001 + 0.0625 + 0.03125,
		"tokens": 30 * 11, "tokens-flat": 30 * 11, // every trusted operator row in the window has 30 tokens
		"calls": 6, "calls-flat": 6, // ok, ok, rate_limit, error with no kind, payer operator, payer ""
		"tenant-paid": 0.125,
		"except-b":    4, // fake-b rows paid by the operator are left out
	}
	for _, recount := range []bool{false, true} {
		for name, spec := range specs {
			if recount {
				if err := st.Recount(ctx, "demo", name, spec, now); err != nil {
					t.Fatalf("recount %s: %v", name, err)
				}
			}
			r := explainRead(t, st, name, spec, now)
			if math.Abs(r.Ledger-want[name]) > 1e-9 {
				t.Errorf("recount %v: %s ledger %g, want %g", recount, name, r.Ledger, want[name])
			}
		}
	}
	if r := explainRead(t, st, "usd", specs["usd"], now); len(r.LedgerBuckets) != 2 ||
		math.Abs(r.LedgerBuckets["vendor=fake-b"]-0.3125) > 1e-9 {
		t.Errorf("usd buckets %v, want vendor=fake-a and vendor=fake-b 0.3125", r.LedgerBuckets)
	}

	// An exempt entry for small-1 whose until falls between two small-1 rows: the counter and LedgerSum leave
	// out only the earlier row, as the rows come in and on a recount. Window total, so the later row, which
	// starts after the write, is in the window whenever the test runs.
	until := time.Now().UTC().Add(time.Minute).Truncate(time.Second)
	exempt := explainPut(t, st, "demo", "exempt", `{"match":{"tenant":["t-exempt"]},"window":"total","starts_at":"2026-01-01T00:00:00Z",`+
		`"limit":1000,"exempt":[{"models":["small-1"],"until":"`+until.Format(time.RFC3339)+`"}]}`)
	if _, err := st.InsertCalls(ctx, []core.CallRow{
		countRow("fake-a", "t-exempt", 0.5, until.Add(-time.Second)), countRow("fake-a", "t-exempt", 0.25, until),
	}); err != nil {
		t.Fatal(err)
	}
	for _, recount := range []bool{false, true} {
		if recount {
			if err := st.Recount(ctx, "demo", "exempt", exempt, now); err != nil {
				t.Fatalf("recount exempt: %v", err)
			}
		}
		if r := explainRead(t, st, "exempt", exempt, now); math.Abs(r.Ledger-0.25) > 1e-9 {
			t.Errorf("recount %v: exempt ledger %g, want 0.25: the row from until on", recount, r.Ledger)
		}
	}
	start, _ := exempt.WindowAt(now)
	buckets, sql, err := st.LedgerSum(ctx, "demo", exempt, start)
	if err != nil || math.Abs(buckets[""]-0.25) > 1e-9 {
		t.Fatalf("exempt LedgerSum %v %v, want 0.25", buckets, err)
	}
	if clause := "NOT (model = ANY(ARRAY['small-1']::text[]) AND started_at < '" + until.Format(time.RFC3339) + "'::timestamptz)"; !strings.Contains(sql, clause) {
		t.Errorf("the printed SQL does not hold %s:\n%s", clause, sql)
	}
	var got float64
	if err := st.Pool().QueryRow(ctx, sql).Scan(&got); err != nil || math.Abs(got-0.25) > 1e-9 {
		t.Errorf("the printed SQL gives %g %v, want 0.25\n%s", got, err, sql)
	}
}

// A calls budget counts attempts sent to a vendor. Of one miss and three response-cache hits, written as the
// gateway writes them (no vendor; the last a replay the caller left), the hits add nothing: not to the
// counter as the rows come in, the ledger SQL, a recount, the printed SQL or a preview.
func TestCallsBudgetLeavesOutCacheHits(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	now := time.Now().UTC()
	at := now.Add(-time.Second) // a preview reads the rows started before now
	spec := explainPut(t, st, "demo", "cached", `{"match":{"operation":["support.reply"]},"metric":"calls","limit":100}`)
	miss := countRow("fake-a", "", 0.5, at)
	miss.CacheStatus = core.CacheMiss
	rows := []core.CallRow{miss}
	for i := range 3 {
		hit := countRow("", "", 0, at)
		hit.VendorModel, hit.CacheStatus, hit.CacheHitOf = "", core.CacheHit, miss.CallID
		if i == 2 {
			hit.Status, hit.ErrorKind = "error", core.ErrCanceled
		}
		rows = append(rows, hit)
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	for _, recount := range []bool{false, true} {
		if recount {
			if err := st.Recount(ctx, "demo", "cached", spec, now); err != nil {
				t.Fatal(err)
			}
		}
		if r := explainRead(t, st, "cached", spec, now); r.Counter != 1 || r.Ledger != 1 {
			t.Errorf("recount %v: counter %g, ledger %g; want 1 each, the miss alone", recount, r.Counter, r.Ledger)
		}
	}
	start, _ := spec.WindowAt(now)
	_, sql, err := st.LedgerSum(ctx, "demo", spec, start)
	if err != nil {
		t.Fatal(err)
	}
	var got float64
	if err := st.Pool().QueryRow(ctx, sql).Scan(&got); err != nil || got != 1 {
		t.Errorf("the printed SQL gives %g %v, want 1\n%s", got, err, sql)
	}
	p, err := st.PreviewBudget(ctx, "demo", spec, now)
	if err != nil {
		t.Fatal(err)
	}
	if cur := p.Windows[0].Buckets; len(cur) != 1 || cur[0].Spent != 1 {
		t.Errorf("preview's current window %+v, want one bucket spent 1", cur)
	}
}

// A bucket of a million dollars or more has more digits than a float8 carries: the recount writes the
// ledger's exact sum, so the counter equals the ledger to the last decimal.
func TestRecountKeepsLargeSumsExact(t *testing.T) {
	ctx := context.Background()
	const js = `{"match":{"vendor":["fake-a"]},"limit":100000000}`
	st, _ := countStore(t, js)
	spec := budgetSpec(t, js)
	now := time.Now().UTC()
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 12345678.123456789, now)}); err != nil {
		t.Fatal(err)
	}
	if err := st.Recount(ctx, "demo", "b", spec, now); err != nil {
		t.Fatal(err)
	}
	var counter, ledger string
	if err := st.Pool().QueryRow(ctx, `SELECT spent::text FROM budget_spend WHERE budget = 'b'`).Scan(&counter); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT cost_usd::text FROM calls`).Scan(&ledger); err != nil {
		t.Fatal(err)
	}
	if counter != ledger {
		t.Errorf("budget_spend holds %s after the recount, the ledger %s", counter, ledger)
	}
	explainRead(t, st, "b", spec, now)
}

func TestExplainSQLRunsAndAgrees(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"match":{"vendor":["fake-a"]},"limit":10}`)
	now := time.Now().UTC()
	flat := budgetSpec(t, `{"match":{"vendor":["fake-a"]},"limit":10}`)
	split := explainPut(t, st, "demo", "split", `{"split_by":["tenant"],"exclude":{"tenant":["d'arcy","c:\\dir"]},"limit":10}`)
	long := strings.Repeat("x", core.MaxBucketValue+1)
	var rows []core.CallRow
	for i, tenant := range []string{"t1", "o'neil", long, "a\tb", "d'arcy", `c:\dir`, "nb\u00a0sp", "zw\u200bsp"} {
		rows = append(rows, countRow("fake-a", tenant, float64(i+1), now))
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	start, _ := flat.WindowAt(now)
	for _, c := range []struct {
		name    string
		spec    core.BudgetSpec
		buckets map[string]float64
	}{
		{"b", flat, map[string]float64{"": 36}},
		{"split", split, map[string]float64{"tenant=t1": 1, "tenant=o'neil": 2}},
	} {
		r := explainRead(t, st, c.name, c.spec, now)
		if fmt.Sprint(r.LedgerBuckets) != fmt.Sprint(c.buckets) {
			t.Errorf("%s: ledger buckets %v, want %v", c.name, r.LedgerBuckets, c.buckets)
		}
		buckets, sql, err := st.LedgerSum(ctx, "demo", c.spec, start)
		if err != nil || fmt.Sprint(buckets) != fmt.Sprint(c.buckets) {
			t.Fatalf("%s: LedgerSum %v %v", c.name, buckets, err)
		}
		if strings.Contains(sql, "$") || strings.HasSuffix(strings.TrimSpace(sql), ";") {
			t.Errorf("%s: the printed SQL holds a placeholder or ends with ;:\n%s", c.name, sql)
		}
		var got float64
		if err := st.Pool().QueryRow(ctx, sql).Scan(&got); err != nil {
			t.Fatalf("%s: the printed SQL does not run: %v\n%s", c.name, err, sql)
		}
		if math.Abs(got-r.Ledger) > 1e-9 {
			t.Errorf("%s: the printed SQL gives %g, the ledger %g\n%s", c.name, got, r.Ledger, sql)
		}
	}
	_, sql, _ := st.LedgerSum(ctx, "demo", split, start)
	if !strings.Contains(sql, `'d''arcy'`) || !strings.Contains(sql, `'c:\dir'`) {
		t.Errorf("the printed SQL does not quote the excluded tenants:\n%s", sql)
	}
}

func TestRecountReplacesTheWindow(t *testing.T) {
	ctx := context.Background()
	const js = `{"match":{"vendor":["fake-a"]},"limit":10}`
	st, _ := countStore(t, js)
	spec := budgetSpec(t, js)
	now := time.Now().UTC()
	thisMonth, _ := spec.WindowAt(now)
	lastMonth, _ := spec.WindowAt(thisMonth.Add(-time.Hour))
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 2, thisMonth.Add(-time.Hour)), countRow("fake-a", "", 1.5, now),
		countRow("fake-a", "", 0.5, now)}); err != nil {
		t.Fatal(err)
	}
	var before time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT updated_at FROM budget_spend WHERE window_start = $1`, lastMonth).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE budget_spend SET spent = 999 WHERE window_start = $1`, thisMonth); err != nil {
		t.Fatal(err)
	}
	if err := st.Recount(ctx, "demo", "b", spec, now); err != nil {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "b", spec, now); r.Counter != 2 {
		t.Errorf("counter %g after the recount, want 2", r.Counter)
	}
	var counted *time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT counted_at FROM budget_defs WHERE project = 'demo' AND budget = 'b' AND def_hash = $1`,
		spec.CountHash()).Scan(&counted); err != nil || counted == nil {
		t.Errorf("budget_defs counted_at %v %v, want set", counted, err)
	}
	var spent float64
	var after time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT spent::float8, updated_at FROM budget_spend WHERE window_start = $1`, lastMonth).Scan(&spent, &after); err != nil ||
		spent != 2 || !after.Equal(before) {
		t.Errorf("last month's row: spent %g, updated %v (was %v), %v; want 2 and untouched", spent, after, before, err)
	}
}

func TestRecountMarksCountingFirst(t *testing.T) {
	ctx := context.Background()
	const js = `{"match":{"vendor":["fake-a"]},"limit":10}`
	st, _ := countStore(t, js)
	spec := budgetSpec(t, js)
	now := time.Now().UTC()
	start, _ := spec.WindowAt(now)
	key := []core.BudgetKey{{Budget: "b", DefHash: spec.CountHash(), WindowStart: start}}
	counting := func() bool {
		counts, _, err := st.BudgetState(ctx, "demo", key)
		if err != nil {
			t.Fatal(err)
		}
		return counts[0].Counting
	}

	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.budgets'), hashtext('demo'))`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- st.Recount(ctx, "demo", "b", spec, now) }()
	deadline := time.Now().Add(10 * time.Second)
	for !counting() {
		if time.Now().After(deadline) {
			t.Fatal("the budget never read counting while its recount waited")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("the recount returned (%v) while the lock was held", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the recount did not return after the lock was released")
	}
	if counting() {
		t.Error("the budget still reads counting after its recount")
	}
}

func TestRecountUnderConcurrentBatches(t *testing.T) {
	ctx := context.Background()
	const js = `{"match":{"vendor":["fake-a"]},"split_by":["tenant"],"limit":1000}`
	st, _ := countStore(t, js)
	spec := budgetSpec(t, js)
	now := time.Now().UTC()
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for w := range 8 {
		wg.Go(func() {
			for range 30 {
				rows := make([]core.CallRow, 20)
				for i := range rows {
					rows[i] = countRow("fake-a", fmt.Sprintf("t%d", (w+i)%3), 0.001, now)
				}
				if _, err := st.InsertCalls(ctx, rows); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Go(func() {
		for range 5 {
			if err := st.Recount(ctx, "demo", "b", spec, now); err != nil {
				errs <- err
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if r := explainRead(t, st, "b", spec, now); math.Abs(r.Counter-8*30*20*0.001) > 1e-9 {
		t.Errorf("counter %g, want %g", r.Counter, 8*30*20*0.001)
	}
}

func TestBudgetDefs(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"match":{"vendor":["fake-a"]},"limit":10}`)
	newProject(t, st, "other")
	now := time.Now().UTC()
	first := budgetSpec(t, `{"match":{"vendor":["fake-a"]},"limit":10}`)
	if err := st.Recount(ctx, "demo", "b", first, now); err != nil {
		t.Fatal(err)
	}
	defs, err := st.BudgetDefs(ctx, "demo")
	if err != nil || len(defs) != 1 || defs[0].Budget != "b" || defs[0].DefHash != first.CountHash() || defs[0].CountedAt == nil ||
		defs[0].CreatedAt.IsZero() {
		t.Fatalf("defs %+v %v, want b's one definition, counted", defs, err)
	}
	second := explainPut(t, st, "demo", "b", `{"match":{"vendor":["fake-b"]},"limit":10}`)
	if err := st.Recount(ctx, "demo", "b", second, now); err != nil {
		t.Fatal(err)
	}
	other := explainPut(t, st, "other", "o1", `{"limit":10}`)
	if err := st.Recount(ctx, "other", "o1", other, now); err != nil {
		t.Fatal(err)
	}
	defs, err = st.BudgetDefs(ctx, "demo")
	if err != nil || len(defs) != 2 {
		t.Fatalf("defs %+v %v, want two", defs, err)
	}
	hashes := map[string]bool{defs[0].DefHash: true, defs[1].DefHash: true}
	if !hashes[first.CountHash()] || !hashes[second.CountHash()] || defs[0].DefHash > defs[1].DefHash ||
		defs[0].CountedAt == nil || defs[1].CountedAt == nil {
		t.Errorf("defs %+v, want both definitions of b, counted, sorted by def_hash", defs)
	}
	if empty, err := st.BudgetDefs(ctx, "nobody"); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("defs of a project with none: %v %v, want []", empty, err)
	}
}

func TestUntrustedSpend(t *testing.T) {
	ctx := context.Background()
	const js = `{"match":{"vendor":["fake-a"]},"limit":10}`
	st, _ := countStore(t, js)
	now := time.Now().UTC()
	untrusted := func(vendor string, cost float64) core.CallRow {
		r := countRow(vendor, "", cost, now)
		r.Trusted, r.Source = false, core.SourceIngest
		return r
	}
	if _, err := st.InsertCalls(ctx, []core.CallRow{untrusted("fake-a", 1.5), untrusted("fake-a", 2.25), untrusted("fake-b", 4),
		countRow("fake-a", "", 8, now)}); err != nil {
		t.Fatal(err)
	}
	got, err := st.UntrustedSpend(ctx, "demo", budgetSpec(t, js), now)
	if err != nil || got != 3.75 {
		t.Errorf("untrusted spend %g %v, want 3.75", got, err)
	}
}

func TestPreviewBudget(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":1}`)
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	at := func(day, hour int) time.Time { return time.Date(2026, 10, day, hour, 0, 0, 0, time.UTC) }
	row := func(t time.Time, tenant string) core.CallRow { return countRow("fake-a", tenant, 0.01, t) }
	rows := []core.CallRow{
		row(at(3, 10), "t-big"), row(at(3, 11), "t-big"),
		row(at(10, 9), "t-small"), row(at(10, 10), "t-small"), row(at(10, 11), "t-small"), row(at(10, 12), "t-small"),
		row(at(-25, 10), ""), row(at(-24, 10), ""), // 5 and 6 September
	}
	limited := row(at(-23, 10), "")
	limited.Status, limited.ErrorKind = "error", core.ErrLimited
	other := row(at(10, 2), "") // 22:00 on 9 October in New York
	other.Operation = "support.other"
	if _, err := st.InsertCalls(ctx, append(rows, limited, other)); err != nil {
		t.Fatal(err)
	}
	var spendBefore, defsBefore string
	snapshot := func() (string, string) {
		var a, b string
		_ = st.Pool().QueryRow(ctx, `SELECT count(*)::text || '/' || COALESCE(sum(spent), 0)::text FROM budget_spend`).Scan(&a)
		_ = st.Pool().QueryRow(ctx, `SELECT count(*)::text FROM budget_defs`).Scan(&b)
		return a, b
	}
	spendBefore, defsBefore = snapshot()
	preview := func(js string) core.BudgetPreview {
		t.Helper()
		p, err := st.PreviewBudget(ctx, "demo", budgetSpec(t, js), now)
		if err != nil {
			t.Fatalf("preview %s: %v", js, err)
		}
		return p
	}

	p := preview(`{"match":{"operation":["support.reply"]},"metric":"calls","limit":4,"alert_at":[0.5]}`)
	if len(p.Windows) != 2 || !p.Windows[0].Start.Equal(at(1, 0)) || p.Windows[0].End == nil || !p.Windows[0].End.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) ||
		!p.Windows[1].Start.Equal(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("windows %+v, want October then September", p.Windows)
	}
	cur := p.Windows[0].Buckets
	if len(cur) != 1 || cur[0].Bucket != "" || cur[0].Spent != 6 || cur[0].Limit != 4 || cur[0].CallsAfterLimit != 2 ||
		cur[0].ExhaustedAt == nil || !cur[0].ExhaustedAt.Equal(at(10, 10)) {
		t.Fatalf("current window %+v, want one bucket: spent 6, exhausted at the 4th attempt, 2 calls after", cur)
	}
	if fmt.Sprint(cur[0].Crossed) != fmt.Sprint([]core.BudgetCrossing{{Fraction: 0.5, At: at(3, 11)}}) {
		t.Errorf("crossed %v, want 0.5 at the 2nd attempt", cur[0].Crossed)
	}
	if fmt.Sprint(cur[0].Days) != fmt.Sprint([]core.BudgetBurnDay{{Day: "2026-10-03", Spent: 2}, {Day: "2026-10-10", Spent: 6}}) {
		t.Errorf("days %v, want 2 on the 3rd and 6 on the 10th", cur[0].Days)
	}
	prev := p.Windows[1].Buckets
	if len(prev) != 1 || prev[0].Spent != 2 || prev[0].ExhaustedAt != nil || prev[0].CallsAfterLimit != 0 {
		t.Errorf("previous window %+v, want spent 2 and never exhausted", prev)
	}

	// The days are the budget's time zone's.
	ny := preview(`{"match":{"operation":["support.other"]},"metric":"calls","limit":4,"timezone":"America/New_York"}`)
	if b := ny.Windows[0].Buckets; len(b) != 1 || fmt.Sprint(b[0].Days) != fmt.Sprint([]core.BudgetBurnDay{{Day: "2026-10-09", Spent: 1}}) ||
		len(b[0].Crossed) != 0 || b[0].Crossed == nil {
		t.Errorf("New York buckets %+v, want one call on 9 October and crossed []", b)
	}

	// No row: [] buckets in both windows, not null.
	none := preview(`{"match":{"vendor":["fake-b"]},"limit":4}`)
	js, _ := json.Marshal(none)
	if want := `"buckets":[]`; strings.Count(string(js), want) != 2 {
		t.Errorf("a preview with no row: %s, want buckets [] twice", js)
	}

	// A split: one bucket per tenant, each with its own limit.
	split := preview(`{"match":{"operation":["support.reply"]},"metric":"calls","split_by":["tenant"],"limit":1,"bucket_limits":{"t-big":10}}`)
	if b := split.Windows[0].Buckets; len(b) != 2 || b[0].Bucket != "tenant=t-big" || b[0].Limit != 10 || b[0].Spent != 2 || b[0].ExhaustedAt != nil ||
		b[1].Bucket != "tenant=t-small" || b[1].Limit != 1 || b[1].Spent != 4 || b[1].CallsAfterLimit != 3 || !b[1].ExhaustedAt.Equal(at(10, 9)) {
		t.Errorf("split buckets %+v", b)
	}

	// A total window reads 93 days back at most.
	starts := now.AddDate(0, 0, -200).Format(time.RFC3339)
	total := preview(`{"window":"total","starts_at":"` + starts + `","metric":"calls","limit":100}`)
	if len(total.Windows) != 1 || !total.Windows[0].Start.Equal(now.AddDate(0, 0, -93)) || total.Windows[0].End != nil {
		t.Errorf("total windows %+v, want one starting 93 days back", total.Windows)
	}

	if s, d := snapshot(); s != spendBefore || d != defsBefore {
		t.Errorf("a preview wrote: budget_spend %s (was %s), budget_defs %s (was %s)", s, spendBefore, d, defsBefore)
	}
}

func TestPreviewBudgetInvalidZone(t *testing.T) {
	st, _ := countStore(t, `{"limit":1}`)
	spec := core.BudgetSpec{Limit: 1, Timezone: "Nowhere/Never"}
	if _, err := st.PreviewBudget(context.Background(), "demo", spec, time.Now()); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a preview in a zone that does not load: %v, want invalid", err)
	}
}

// The preview's row cap and the statement timeout of a preview and of a ledger sum answer invalid, with
// what to do.
func TestPreviewAndLedgerSumCaps(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":10}`)
	now := time.Now().UTC()
	spec := budgetSpec(t, `{"metric":"calls","limit":10}`)
	start, _ := spec.WindowAt(now)
	at := now.Add(-time.Second) // a preview reads the current window up to now
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 1, at), countRow("fake-a", "", 1, at),
		countRow("fake-a", "", 1, at)}); err != nil {
		t.Fatal(err)
	}
	invalid := func(what string, err error, want string) {
		t.Helper()
		if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
			t.Errorf("%s: %v, want invalid %q", what, err, want)
		}
	}

	store.SetPreviewCaps(t, 200*time.Millisecond, 3)
	if p, err := st.PreviewBudget(ctx, "demo", spec, now); err != nil || len(p.Windows[0].Buckets)+len(p.Windows[1].Buckets) != 1 {
		t.Fatalf("a preview of 3 rows with a cap of 3: %+v %v, want one bucket", p, err)
	}
	store.SetPreviewCaps(t, 200*time.Millisecond, 2)
	_, err := st.PreviewBudget(ctx, "demo", spec, now)
	invalid("a preview of 3 rows with a cap of 2", err, "the preview reads too many rows; narrow its match")

	// A statement that waits on a lock past the timeout is stopped.
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `LOCK TABLE calls IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	_, err = st.PreviewBudget(ctx, "demo", spec, now)
	invalid("a preview past the timeout", err, "the preview took over 0.2 seconds; narrow its match")
	_, _, err = st.LedgerSum(ctx, "demo", spec, start)
	invalid("a ledger sum past the timeout", err, "the ledger sum took over 0.2 seconds; narrow its match")
}

// movingCounter is a core.BudgetStore whose counter reads answer counters in turn, the last one again once
// they run out, and whose nth ledger sum answers n. Any other call panics on the nil interface.
type movingCounter struct {
	core.BudgetStore
	counters    []float64
	reads, sums int
}

func (m *movingCounter) BudgetState(ctx context.Context, project string, keys []core.BudgetKey) ([]core.BudgetCount, uint64, error) {
	v := m.counters[min(m.reads, len(m.counters)-1)]
	m.reads++
	return []core.BudgetCount{{Key: keys[0], Buckets: map[string]float64{"": v}}}, 0, nil
}

func (m *movingCounter) LedgerSum(ctx context.Context, project string, spec core.BudgetSpec, windowStart time.Time) (map[string]float64, string, error) {
	m.sums++
	return map[string]float64{"": float64(m.sums)}, "SELECT 1", nil
}

// ReadBudget reads counter, ledger and counter again while the two counter reads differ, at most three
// times, and answers the last reading.
func TestReadBudgetReadsAgain(t *testing.T) {
	spec := budgetSpec(t, `{"limit":10}`)
	for _, c := range []struct {
		name          string
		counters      []float64
		stable        bool
		counter, sums float64
	}{
		{"stable at once", []float64{5}, true, 5, 1},
		{"stable the second time", []float64{1, 2, 2}, true, 2, 2},
		{"never stable", []float64{1, 2, 3, 4, 5, 6}, false, 6, 3},
	} {
		m := &movingCounter{counters: c.counters}
		r, err := store.ReadBudget(context.Background(), m, "demo", "b", spec, time.Now())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if r.Stable != c.stable || r.Counter != c.counter || r.Ledger != c.sums || float64(m.sums) != c.sums {
			t.Errorf("%s: %+v after %d ledger sums, want stable %v, counter %g and the last of %g ledger sums", c.name, r, m.sums,
				c.stable, c.counter, c.sums)
		}
	}
}
