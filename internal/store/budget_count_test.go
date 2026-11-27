// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// countStore opens a store on a fresh database with project demo holding vendors fake-a and fake-b, model
// small-1, group support, operation support.reply and budget b with the given spec. It also returns the
// database URL, for a second connection.
func countStore(t *testing.T, budget string) (*store.PG, string) {
	t.Helper()
	ctx := context.Background()
	u := testdb.New(t)
	st, err := store.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	newProject(t, st, "demo")
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
		{core.KindBudget, "b", budget},
	} {
		in := core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	return st, u
}

// countRow is a trusted gateway row of project demo on vendor at at, costing cost.
func countRow(vendor, tenant string, cost float64, at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: "ok",
		Tenant: tenant, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
}

// spendOf reads budget b's budget_spend rows: spent by window start, then bucket.
func spendOf(t *testing.T, st *store.PG) map[time.Time]map[string]float64 {
	t.Helper()
	rows, _ := st.Pool().Query(context.Background(), `SELECT window_start, bucket, spent::float8 FROM budget_spend WHERE project = 'demo' AND budget = 'b'`)
	out := map[time.Time]map[string]float64{}
	for rows.Next() {
		var w time.Time
		var bucket string
		var spent float64
		if err := rows.Scan(&w, &bucket, &spent); err != nil {
			t.Fatal(err)
		}
		if out[w.UTC()] == nil {
			out[w.UTC()] = map[string]float64{}
		}
		out[w.UTC()][bucket] = spent
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func budgetSpec(t *testing.T, js string) core.BudgetSpec {
	t.Helper()
	var s core.BudgetSpec
	if err := json.Unmarshal([]byte(js), &s); err != nil {
		t.Fatal(err)
	}
	return s.Defaults()
}

func TestInsertCallsCounts(t *testing.T) {
	ctx := context.Background()
	const spec = `{"match":{"vendor":["fake-a"]},"limit":10}`
	st, _ := countStore(t, spec)
	now := time.Now().UTC()
	a1, a2 := countRow("fake-a", "", 1.5, now), countRow("fake-a", "", 2, now)
	a1.ExternalID, a2.ExternalID = "ext-1", "ext-2"
	untrusted := countRow("fake-a", "", 7, now)
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	if n, err := st.InsertCalls(ctx, []core.CallRow{a1, a2, countRow("fake-b", "", 4, now), untrusted}); err != nil || n != 4 {
		t.Fatalf("insert: %d %v", n, err)
	}
	start, _ := budgetSpec(t, spec).WindowAt(now)
	want := map[time.Time]map[string]float64{start: {"": 3.5}}
	if got := spendOf(t, st); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("spend %v, want %v", got, want)
	}

	// The same two rows again, under new ids and the same external ids: none is stored, nothing counts.
	again1, again2 := countRow("fake-a", "", 1.5, now), countRow("fake-a", "", 2, now)
	again1.ExternalID, again2.ExternalID = "ext-1", "ext-2"
	if n, err := st.InsertCalls(ctx, []core.CallRow{again1, again2}); err != nil || n != 0 {
		t.Fatalf("insert again: %d %v", n, err)
	}
	if got := spendOf(t, st); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("spend after a retried batch %v, want %v", got, want)
	}
}

func TestInsertCallsWindow(t *testing.T) {
	ctx := context.Background()
	const spec = `{"match":{"vendor":["fake-a"]},"limit":10}`
	st, _ := countStore(t, spec)
	now := time.Now().UTC()
	thisMonth, _ := budgetSpec(t, spec).WindowAt(now)
	lastMonthAt := thisMonth.Add(-36 * time.Hour)
	lastMonth, _ := budgetSpec(t, spec).WindowAt(lastMonthAt)
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 2, lastMonthAt), countRow("fake-a", "", 1, now)}); err != nil {
		t.Fatal(err)
	}
	want := map[time.Time]map[string]float64{lastMonth: {"": 2}, thisMonth: {"": 1}}
	if got := spendOf(t, st); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("spend %v, want %v", got, want)
	}
}

func TestCountHookAfterCommit(t *testing.T) {
	ctx := context.Background()
	st, u := countStore(t, `{"match":{"vendor":["fake-a"]},"limit":10}`)
	other, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close(context.Background()) })

	var got [][]core.CallRow
	var readable []int
	st.SetCountHook(func(rows []core.CallRow) {
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		var n int
		if err := other.QueryRow(context.Background(), `SELECT count(*) FROM calls WHERE id = ANY($1::uuid[])`, ids).Scan(&n); err != nil {
			t.Error(err)
		}
		got, readable = append(got, rows), append(readable, n)
	})

	now := time.Now().UTC()
	first := countRow("fake-a", "", 1, now)
	first.ExternalID = "ext-1"
	if _, err := st.InsertCalls(ctx, []core.CallRow{first}); err != nil {
		t.Fatal(err)
	}
	dup, fresh := countRow("fake-a", "", 1, now), countRow("fake-b", "", 1, now)
	dup.ExternalID = "ext-1"
	if _, err := st.InsertCalls(ctx, []core.CallRow{dup, fresh}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0]) != 1 || got[0][0].ID != first.ID || len(got[1]) != 1 || got[1][0].ID != fresh.ID {
		t.Fatalf("hook calls %+v, want [first] then [fresh]", got)
	}
	if readable[0] != 1 || readable[1] != 1 {
		t.Errorf("rows readable from another connection in the hook: %v, want every one", readable)
	}

	// A batch whose transaction fails calls no hook and counts nothing.
	bad := countRow("fake-a", "", 5, now)
	bad.ID = "not-a-uuid"
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 5, now), bad}); err == nil {
		t.Fatal("a batch with a bad id was stored")
	}
	if len(got) != 2 {
		t.Errorf("a failed batch called the hook: %d calls", len(got))
	}
	counts, seq, err := st.BudgetState(ctx, "demo", []core.BudgetKey{{Budget: "b", DefHash: budgetSpec(t, `{"match":{"vendor":["fake-a"]},"limit":10}`).CountHash(),
		WindowStart: func() time.Time { s, _ := budgetSpec(t, `{"limit":1}`).WindowAt(now); return s }()}})
	if err != nil || seq != 2 || counts[0].Buckets[""] != 1 {
		t.Errorf("state %+v seq %d %v, want 1 spent after 2 hook calls", counts, seq, err)
	}

	// A hook that panics leaves the batch stored.
	st.SetCountHook(func([]core.CallRow) { panic("boom") })
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 1, now)}); err != nil {
		t.Fatalf("insert with a panicking hook: %v", err)
	}
	// With no hook set, a batch is not counted in seq.
	st.SetCountHook(nil)
	if _, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 1, now)}); err != nil {
		t.Fatal(err)
	}
	if _, seq, err := st.BudgetState(ctx, "demo", nil); err != nil || seq != 3 {
		t.Errorf("seq %d %v, want 3: two hook calls, one that panicked, none without a hook", seq, err)
	}
}

func TestBudgetStateSeq(t *testing.T) {
	ctx := context.Background()
	const spec = `{"match":{"vendor":["fake-a"]},"split_by":["tenant"],"limit":10}`
	st, _ := countStore(t, spec)
	st.SetCountHook(func([]core.CallRow) {})
	now := time.Now().UTC()
	for _, batch := range [][]core.CallRow{
		{countRow("fake-a", "t1", 1, now), countRow("fake-a", "t2", 2, now)},
		{countRow("fake-a", "t1", 0.25, now)},
	} {
		if _, err := st.InsertCalls(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	s := budgetSpec(t, spec)
	start, _ := s.WindowAt(now)
	key := core.BudgetKey{Budget: "b", DefHash: s.CountHash(), WindowStart: start}
	empty := core.BudgetKey{Budget: "b", DefHash: s.CountHash(), WindowStart: start.AddDate(0, -1, 0)}
	counts, seq, err := st.BudgetState(ctx, "demo", []core.BudgetKey{key, empty})
	if err != nil {
		t.Fatal(err)
	}
	if seq != 2 || len(counts) != 2 || counts[0].Key != key || counts[0].Counting ||
		fmt.Sprint(counts[0].Buckets) != fmt.Sprint(map[string]float64{"tenant=t1": 1.25, "tenant=t2": 2}) {
		t.Fatalf("state %+v seq %d, want t1 1.25 and t2 2 after 2 hook calls", counts, seq)
	}
	if counts[1].Key != empty || counts[1].Buckets == nil || len(counts[1].Buckets) != 0 {
		t.Errorf("a key with no spend: %+v, want an empty map", counts[1])
	}

	if _, err := st.Pool().Exec(ctx, `INSERT INTO budget_defs (project, budget, def_hash) VALUES ('demo', 'b', $1)`, s.CountHash()); err != nil {
		t.Fatal(err)
	}
	counts, _, err = st.BudgetState(ctx, "demo", []core.BudgetKey{key})
	if err != nil || !counts[0].Counting {
		t.Errorf("with a budget_defs row not counted yet: %+v %v, want counting", counts, err)
	}
}

func TestCountConcurrent(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"split_by":["tenant"],"limit":1000000}`)
	now := time.Now().UTC()
	tenants := []string{"t1", "t2", "t3", "t4"}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Go(func() {
			for b := range 50 {
				batch := make([]core.CallRow, 20)
				for i := range batch {
					batch[i] = countRow("fake-a", tenants[(g+b+i)%4], float64((g*7+b*3+i)%11+1)/1000, now)
				}
				if _, err := st.InsertCalls(ctx, batch); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Minute):
		t.Fatal("the batches did not finish: a deadlock?")
	}
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	ledger := map[string]float64{}
	rows, _ := st.Pool().Query(ctx, `SELECT 'tenant=' || tenant, SUM(cost_usd)::float8 FROM calls WHERE project = 'demo' GROUP BY tenant`)
	for rows.Next() {
		var bucket string
		var sum float64
		if err := rows.Scan(&bucket, &sum); err != nil {
			t.Fatal(err)
		}
		ledger[bucket] = sum
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	start, _ := budgetSpec(t, `{"limit":1}`).WindowAt(now)
	spend := spendOf(t, st)[start]
	if len(spend) != 4 || len(ledger) != 4 {
		t.Fatalf("spend %v, ledger %v: want 4 buckets each", spend, ledger)
	}
	for bucket, sum := range ledger {
		if math.Abs(spend[bucket]-sum) > 1e-6 {
			t.Errorf("%s: counter %g, ledger %g", bucket, spend[bucket], sum)
		}
	}
}

func TestCountWaitsForExclusiveLock(t *testing.T) {
	ctx := context.Background()
	st, _ := countStore(t, `{"limit":10}`)
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.budgets'), hashtext('demo'))`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 1, time.Now().UTC())})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("InsertCalls returned while the budgets lock was held alone: %v", err)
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
	case <-time.After(30 * time.Second):
		t.Fatal("InsertCalls did not return after the lock was released")
	}
}

// BudgetSpend reads the counters while a batch holds the budgets lock, its count hook not yet returned,
// where BudgetState waits for the hook.
func TestBudgetSpendTakesNoLock(t *testing.T) {
	ctx := context.Background()
	const spec = `{"match":{"vendor":["fake-a"]},"limit":10}`
	st, _ := countStore(t, spec)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	st.SetCountHook(func([]core.CallRow) { once.Do(func() { close(entered); <-release }) })
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	now := time.Now().UTC()
	stored := make(chan error, 1)
	go func() {
		_, err := st.InsertCalls(ctx, []core.CallRow{countRow("fake-a", "", 1.5, now)})
		stored <- err
	}()
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the batch never called its count hook")
	}

	s := budgetSpec(t, spec)
	start, _ := s.WindowAt(now)
	type result struct {
		counts []core.BudgetCount
		err    error
	}
	read := make(chan result, 1)
	go func() {
		counts, err := st.BudgetSpend(ctx, "demo", []core.BudgetKey{{Budget: "b", DefHash: s.CountHash(), WindowStart: start}})
		read <- result{counts, err}
	}()
	var got result
	select {
	case got = <-read:
	case <-time.After(10 * time.Second):
		unblock()
		<-read
		t.Fatal("BudgetSpend waited for a batch's count hook")
	}
	unblock()
	if err := <-stored; err != nil {
		t.Fatal(err)
	}
	if got.err != nil || len(got.counts) != 1 || got.counts[0].Buckets[""] != 1.5 {
		t.Fatalf("spend %+v %v, want 1.5 in bucket \"\"", got.counts, got.err)
	}
}
