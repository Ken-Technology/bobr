// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// These tests are in package store to lower maxBuckets; budgetTestStore is testdb.Store's equivalent here.

// leaseWindow is the window start of the leases the tests ask for directly.
var leaseWindow = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// leaseTestStore is budgetTestStore with budget b holding spec.
func leaseTestStore(t *testing.T, spec string) *PG {
	t.Helper()
	st := budgetTestStore(t)
	if _, _, err := st.Put(context.Background(), budgetPut(core.KindBudget, "b", spec)); err != nil {
		t.Fatal(err)
	}
	return st
}

// leaseReq asks for a lease on bucket of budget b, def hash h1, in leaseWindow.
func leaseReq(node, bucket string, limit, want, pending float64) core.LeaseRequest {
	return core.LeaseRequest{Project: "demo", Budget: "b", DefHash: "h1", Bucket: bucket, WindowStart: leaseWindow,
		Node: node, Limit: limit, Want: want, Pending: pending}
}

// setSpent sets budget b's spent on bucket, def hash h1, in leaseWindow.
func setSpent(t *testing.T, st *PG, bucket string, spent float64) {
	t.Helper()
	if _, err := st.pool.Exec(context.Background(), `
		INSERT INTO budget_spend (project, budget, def_hash, window_start, bucket, spent) VALUES ('demo', 'b', 'h1', $1, $2, $3)
		ON CONFLICT (project, budget, def_hash, window_start, bucket) DO UPDATE SET spent = EXCLUDED.spent`, leaseWindow, bucket, spent); err != nil {
		t.Fatal(err)
	}
}

// storedLease is one budget_leases row.
type storedLease struct {
	amount, unused float64
	inFlight       int
	expires        time.Time
}

// leasesOf reads budget b's lease rows, by node and bucket.
func leasesOf(t *testing.T, st *PG) map[string]storedLease {
	t.Helper()
	rows, _ := st.pool.Query(context.Background(), `SELECT node, bucket, amount::float8, unused::float8, in_flight, expires_at
		FROM budget_leases WHERE project = 'demo' AND budget = 'b'`)
	defer rows.Close()
	out := map[string]storedLease{}
	for rows.Next() {
		var node, bucket string
		var l storedLease
		if err := rows.Scan(&node, &bucket, &l.amount, &l.unused, &l.inFlight, &l.expires); err != nil {
			t.Fatal(err)
		}
		out[node+" "+bucket] = l
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLeaseGrant(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"limit":5,"hard":true}`)
	setSpent(t, st, "", 1)

	g, err := st.Lease(ctx, leaseReq("n1", "", 5, 3, 0))
	if err != nil || g.Amount != 3 || g.Spent != 1 || g.Others != 0 || g.ExpiresAt.IsZero() {
		t.Fatalf("n1: %+v %v, want 3 granted with spent 1", g, err)
	}
	if l := leasesOf(t, st)["n1 "]; l.amount != 3 || l.unused != 3 || time.Until(l.expires) < 20*time.Second {
		t.Fatalf("n1's row %+v, want amount 3, unused 3, expiring in 30 s", l)
	}

	g, err = st.Lease(ctx, leaseReq("n2", "", 5, 3, 0))
	if err != nil || g.Amount != 1 || g.Others != 3 {
		t.Fatalf("n2: %+v %v, want 1 granted with others 3", g, err)
	}

	// An expired lease is not live: the other node no longer counts it.
	if _, err := st.pool.Exec(ctx, `UPDATE budget_leases SET expires_at = now() - interval '1 second' WHERE node = 'n1'`); err != nil {
		t.Fatal(err)
	}
	g, err = st.Lease(ctx, leaseReq("n2", "", 5, 3, 0))
	if err != nil || g.Others != 0 || g.Amount != 3 {
		t.Fatalf("n2 after n1 expired: %+v %v, want others 0 and 3 granted", g, err)
	}

	// A renewal of the same node replaces its row: a want of 0 leaves nothing unused.
	if g, err = st.Lease(ctx, leaseReq("n2", "", 5, 0, 0)); err != nil || g.Amount != 0 {
		t.Fatalf("n2 renewed with want 0: %+v %v", g, err)
	}
	if l := leasesOf(t, st)["n2 "]; l.amount != 0 || l.unused != 0 {
		t.Fatalf("n2's row after a want of 0: %+v", l)
	}
}

func TestLeasePending(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"limit":5,"hard":true}`)
	req := leaseReq("n1", "", 5, 5, 2)
	req.InFlight = 2
	g, err := st.Lease(ctx, req)
	if err != nil || g.Amount != 3 || g.Spent != 0 {
		t.Fatalf("grant %+v %v, want 3", g, err)
	}
	if l := leasesOf(t, st)["n1 "]; l.amount != 5 || l.unused != 3 || l.inFlight != 2 {
		t.Fatalf("row %+v, want amount 5 (3 unused and 2 pending), in flight 2", l)
	}
	// The other node sees the pending tries in this node's amount.
	if g, err := st.Lease(ctx, leaseReq("n2", "", 5, 5, 0)); err != nil || g.Others != 5 || g.Amount != 0 {
		t.Fatalf("n2: %+v %v, want others 5 and nothing granted", g, err)
	}
}

func TestLeaseNonFinite(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"limit":5,"hard":true}`)
	nan, inf := math.NaN(), math.Inf(1)
	for _, req := range []core.LeaseRequest{
		leaseReq("n1", "", 5, nan, 0),
		leaseReq("n1", "", 5, 1, nan),
		leaseReq("n1", "", 5, 1, inf),
		leaseReq("n1", "", inf, 1, 0),
		leaseReq("n1", "", 5, math.Inf(-1), 0),
	} {
		if g, err := st.Lease(ctx, req); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("limit %v, want %v, pending %v: %+v %v, want ErrInvalid", req.Limit, req.Want, req.Pending, g, err)
		}
	}
	if rows := leasesOf(t, st); len(rows) != 0 {
		t.Fatalf("lease rows %v after refused requests, want none", rows)
	}
}

func TestLeaseSerializes(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"limit":10,"hard":true}`)
	type result struct {
		g   core.LeaseGrant
		err error
	}
	results := make(chan result, 20)
	start := make(chan struct{})
	for i := range 20 {
		go func() {
			<-start
			g, err := st.Lease(ctx, leaseReq(fmt.Sprintf("n%02d", i), "", 10, 1, 0))
			results <- result{g, err}
		}()
	}
	close(start)
	sum := 0.0
	for range 20 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		sum += r.g.Amount
	}
	if sum != 10 {
		t.Fatalf("20 nodes were granted %v in all, want 10", sum)
	}
}

func TestLeaseWaitsForRecount(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"limit":10,"hard":true}`)
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op once committed
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.budgets'), hashtext('demo'))`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := st.Lease(ctx, leaseReq("n1", "", 10, 1, 0))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Lease returned (%v) while a recount held the budgets lock", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Lease after the recount: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Lease still waits after the recount committed")
	}
}

func TestLeaseBucketCap(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"split_by":["tenant"],"limit":10,"hard":true}`)
	old := maxBuckets
	maxBuckets = 2
	t.Cleanup(func() { maxBuckets = old })
	setSpent(t, st, "tenant=t1", 1)
	setSpent(t, st, "tenant=t2", 1)

	_, err := st.Lease(ctx, leaseReq("n1", "tenant=t3", 10, 1, 0))
	if !errors.Is(err, core.ErrConflict) || err.Error() != "budget b has 2 buckets in this window" {
		t.Fatalf("a third bucket: %v, want ErrConflict", err)
	}
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM budget_spend WHERE budget = 'b') + (SELECT count(*) FROM budget_leases)`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows after a refused lease: %d %v, want the 2 spend rows only", n, err)
	}
	if g, err := st.Lease(ctx, leaseReq("n1", "tenant=t1", 10, 1, 0)); err != nil || g.Amount != 1 {
		t.Fatalf("an existing bucket: %+v %v, want 1 granted", g, err)
	}
}

// leaseRow is a trusted gateway row of project demo on fake-a for tenant at at, costing cost.
func leaseRow(tenant string, cost float64, at time.Time) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "a-1", Status: "ok",
		Tenant: tenant, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
}

// bucketsOf reads budget b's counted spend in the window holding now, by bucket.
func bucketsOf(t *testing.T, st *PG, spec core.BudgetSpec, now time.Time) map[string]float64 {
	t.Helper()
	start, _ := spec.WindowAt(now)
	rows, _ := st.pool.Query(context.Background(), `SELECT bucket, spent::float8 FROM budget_spend
		WHERE project = 'demo' AND budget = 'b' AND def_hash = $1 AND window_start = $2`, spec.CountHash(), start)
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var bucket string
		var spent float64
		if err := rows.Scan(&bucket, &spent); err != nil {
			t.Fatal(err)
		}
		out[bucket] = spent
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCountBucketCap(t *testing.T) {
	ctx := context.Background()
	spec := core.BudgetSpec{SplitBy: []core.BudgetDim{core.BudgetDimTenant}, Limit: 100}
	st := leaseTestStore(t, `{"split_by":["tenant"],"limit":100}`)
	old := maxBuckets
	maxBuckets = 2
	t.Cleanup(func() { maxBuckets = old })
	now := time.Now().UTC()

	// Three new tenants in one batch: the first two in key order are counted.
	if _, err := st.InsertCalls(ctx, []core.CallRow{leaseRow("t3", 3, now), leaseRow("t1", 1, now), leaseRow("t2", 2, now)}); err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"tenant=t1": 1, "tenant=t2": 2}
	if got := bucketsOf(t, st, spec, now); !maps.Equal(got, want) {
		t.Fatalf("spend %v, want %v", got, want)
	}

	// An existing bucket still counts; a new one does not.
	if _, err := st.InsertCalls(ctx, []core.CallRow{leaseRow("t1", 4, now), leaseRow("t4", 4, now), leaseRow("t3", 1, now)}); err != nil {
		t.Fatal(err)
	}
	want = map[string]float64{"tenant=t1": 5, "tenant=t2": 2}
	if got := bucketsOf(t, st, spec, now); !maps.Equal(got, want) {
		t.Fatalf("spend after a second batch %v, want %v", got, want)
	}
}

func TestDropLeases(t *testing.T) {
	ctx := context.Background()
	st := leaseTestStore(t, `{"split_by":["tenant"],"limit":10,"hard":true}`)
	for _, r := range []core.LeaseRequest{leaseReq("n1", "tenant=t1", 10, 1, 0), leaseReq("n1", "tenant=t2", 10, 1, 0), leaseReq("n2", "tenant=t1", 10, 1, 0)} {
		if _, err := st.Lease(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DropLeases(ctx, "n1"); err != nil {
		t.Fatal(err)
	}
	got := leasesOf(t, st)
	if _, ok := got["n2 tenant=t1"]; len(got) != 1 || !ok {
		t.Fatalf("leases left %v, want n2's only", got)
	}
}

func TestBudgetBounds(t *testing.T) {
	ctx := context.Background()
	const js = `{"match":{"vendor":["fake-a"]},"split_by":["tenant"],"limit":1000,"hard":true}`
	spec := core.BudgetSpec{Match: core.BudgetScope{Vendor: []string{"fake-a"}}, SplitBy: []core.BudgetDim{core.BudgetDimTenant}, Limit: 1000, Hard: true}
	st := leaseTestStore(t, js)
	now := time.Now().UTC()
	start, _ := spec.WindowAt(now)
	if _, err := st.pool.Exec(ctx, `
		INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, amount, unused, in_flight, expires_at) VALUES
		('demo', 'b', $1, $2, 'tenant=t1', 'n1', 4, 4, 2, now() + interval '30 seconds'),
		('demo', 'b', $1, $2, 'tenant=t2', 'n1', 1, 1, 3, now() + interval '30 seconds'),
		('demo', 'b', $1, $2, 'tenant=t1', 'n2', 50, 50, 7, now() - interval '1 second'),
		('demo', 'b', 'other-hash', $2, 'tenant=t1', 'n3', 60, 60, 9, now() + interval '30 seconds')`, spec.CountHash(), start); err != nil {
		t.Fatal(err)
	}
	bounds := func() core.BudgetBounds {
		t.Helper()
		b, err := st.BudgetBounds(ctx, "demo", "b", spec, now)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if b := bounds(); b.InFlight != 5 || b.EarlyRefusalMax != 4 || b.OvershootEstimate != 0 {
		t.Fatalf("with no tries: %+v, want in flight 5, early refusal 4, overshoot 0", b)
	}

	// Rows out of scope never count: an untrusted row and one on another vendor.
	untrusted, other := leaseRow("t1", 5000, now), leaseRow("t1", 5000, now)
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	other.Vendor = "fake-b"
	rows := []core.CallRow{untrusted, other}
	for i := 1; i <= 10; i++ {
		rows = append(rows, leaseRow("t1", float64(i), now.Add(time.Duration(i)*time.Millisecond)))
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if b := bounds(); b.OvershootEstimate != 0 {
		t.Fatalf("with tries costing 1 to 10: overshoot %v, want 5 x (10 - 10) = 0", b.OvershootEstimate)
	}

	rows = nil
	for i := 11; i <= 200; i++ {
		rows = append(rows, leaseRow("t2", float64(i), now.Add(time.Duration(i)*time.Millisecond)))
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if b := bounds(); b.InFlight != 5 || b.OvershootEstimate != 40 {
		t.Fatalf("with tries costing 1 to 200: %+v, want overshoot 5 x (198 - 190) = 40", b)
	}
}

// The overshoot estimate reads each row's start for the exempt entries: rows on the model of an entry that
// expired before they started count, and rows on the model of a live entry do not.
func TestBudgetBoundsExempt(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	st := leaseTestStore(t, `{"match":{"vendor":["fake-a"]},"limit":1000,"hard":true}`)
	spec := core.BudgetSpec{Match: core.BudgetScope{Vendor: []string{"fake-a"}}, Limit: 1000, Hard: true, Exempt: []core.BudgetExemption{
		{Models: []string{"small-1"}, Until: now.Add(-time.Hour)}, {Models: []string{"small-2"}, Until: now.Add(time.Hour)}}}
	start, _ := spec.WindowAt(now)
	if _, err := st.pool.Exec(ctx, `
		INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, amount, unused, in_flight, expires_at)
		VALUES ('demo', 'b', $1, $2, '', 'n1', 4, 4, 5, now() + interval '30 seconds')`, spec.CountHash(), start); err != nil {
		t.Fatal(err)
	}
	var rows []core.CallRow
	for i := 1; i <= 100; i++ {
		rows = append(rows, leaseRow("", float64(i), now.Add(time.Duration(i)*time.Millisecond)))
	}
	for i := 1; i <= 10; i++ {
		r := leaseRow("", 1000, now.Add(time.Duration(i)*time.Millisecond))
		r.Model = "small-2"
		rows = append(rows, r)
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	b, err := st.BudgetBounds(ctx, "demo", "b", spec, now)
	if err != nil {
		t.Fatal(err)
	}
	if b.InFlight != 5 || b.OvershootEstimate != 20 {
		t.Fatalf("%+v, want in flight 5 and overshoot 5 x (99 - 95) = 20 from the small-1 tries alone", b)
	}
}

// The overshoot estimate reads the tries written under a former name of a matched vendor: they count as the
// current name, as MatchesRow reads them.
func TestBudgetBoundsFormerNames(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	st := leaseTestStore(t, `{"match":{"vendor":["fake-a"]},"limit":1000,"hard":true}`)
	spec := core.BudgetSpec{Match: core.BudgetScope{Vendor: []string{"fake-b"}}, Limit: 1000, Hard: true,
		FormerNames: core.BudgetFormerNames{"vendor": {"fake-a": "fake-b"}}}
	start, _ := spec.WindowAt(now)
	if _, err := st.pool.Exec(ctx, `
		INSERT INTO budget_leases (project, budget, def_hash, window_start, bucket, node, amount, unused, in_flight, expires_at)
		VALUES ('demo', 'b', $1, $2, '', 'n1', 4, 4, 5, now() + interval '30 seconds')`, spec.CountHash(), start); err != nil {
		t.Fatal(err)
	}
	var rows []core.CallRow
	for i := 1; i <= 100; i++ {
		rows = append(rows, leaseRow("", float64(i), now.Add(time.Duration(i)*time.Millisecond))) // vendor fake-a
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	b, err := st.BudgetBounds(ctx, "demo", "b", spec, now)
	if err != nil {
		t.Fatal(err)
	}
	if b.InFlight != 5 || b.OvershootEstimate != 20 {
		t.Fatalf("%+v, want in flight 5 and overshoot 5 x (99 - 95) = 20 from the fake-a tries", b)
	}
}
