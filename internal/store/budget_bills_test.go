// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var billsAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

// billsStore is a store with the projects bills-p1 and bills-p2.
func billsStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	for _, p := range []string{"bills-p1", "bills-p2"} {
		if _, err := st.CreateProject(context.Background(), p, adminKey(p), "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// billsStored returns the project's stored bills as "vendor day amount source" lines, by vendor and day.
func billsStored(t *testing.T, st *store.PG, project string) []string {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT vendor || ' ' || to_char(day, 'YYYY-MM-DD') || ' ' || amount_usd::text || ' ' || source
		FROM vendor_bills WHERE project = $1 ORDER BY vendor, day`, project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// billsChanges counts the project's change rows of kind bills.
func billsChanges(t *testing.T, st *store.PG, project string) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM registry_changes WHERE project = $1 AND kind = 'bills'`,
		project).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// billsJSON compares a change's before or after with want, a JSON array, ignoring layout.
func billsJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v: %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Fatalf("%s = %s, want %s", what, gb, wb)
	}
}

func TestPutBillsUpsertsAndAudits(t *testing.T) {
	st := billsStore(t)
	ctx := context.Background()

	// The import comes in any order; the store keeps vendor and day order.
	ch, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{
		{Vendor: "fake-c", Day: "2026-11-01", AmountUSD: 2.75},
		{Vendor: "fake-a", Day: "2026-11-02", AmountUSD: 3},
		{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 12.5},
	}, billsAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	if ch == nil || ch.ID == 0 || ch.Kind != core.KindBills || ch.Name != "import" || ch.Version != 1 || ch.Reason != "test" ||
		ch.Actor != "admin" || len(ch.Before) != 0 {
		t.Fatalf("first import: change %+v", ch)
	}
	billsJSON(t, "after", ch.After, `[
		{"vendor": "fake-a", "day": "2026-11-01", "amount_usd": "12.500000", "source": "import"},
		{"vendor": "fake-a", "day": "2026-11-02", "amount_usd": "3.000000", "source": "import"},
		{"vendor": "fake-c", "day": "2026-11-01", "amount_usd": "2.750000", "source": "import"}]`)
	want := []string{"fake-a 2026-11-01 12.500000 import", "fake-a 2026-11-02 3.000000 import", "fake-c 2026-11-01 2.750000 import"}
	if got := billsStored(t, st, "bills-p1"); !slices.Equal(got, want) {
		t.Fatalf("stored %q, want %q", got, want)
	}
	// The change log lists it, with before null.
	changes, err := st.ListChanges(ctx, "bills-p1", core.KindBills, "", 0, 10)
	if err != nil || len(changes) != 1 || changes[0].ID != ch.ID || len(changes[0].Before) != 0 {
		t.Fatalf("ListChanges: %v %+v", err, changes)
	}

	// fake-a again with one day changed and fake-c the same: one change, fake-a's old rows in before.
	ch2, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{
		{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 12.5},
		{Vendor: "fake-a", Day: "2026-11-02", AmountUSD: 3.25, Source: "invoice-7"},
		{Vendor: "fake-c", Day: "2026-11-01", AmountUSD: 2.75},
	}, billsAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	if ch2 == nil || ch2.ID <= ch.ID || ch2.Version != 2 {
		t.Fatalf("second import: change %+v", ch2)
	}
	billsJSON(t, "before", ch2.Before, `[
		{"vendor": "fake-a", "day": "2026-11-01", "amount_usd": "12.500000", "source": "import"},
		{"vendor": "fake-a", "day": "2026-11-02", "amount_usd": "3.000000", "source": "import"}]`)
	billsJSON(t, "after", ch2.After, `[
		{"vendor": "fake-a", "day": "2026-11-01", "amount_usd": "12.500000", "source": "import"},
		{"vendor": "fake-a", "day": "2026-11-02", "amount_usd": "3.250000", "source": "invoice-7"}]`)
	want = []string{"fake-a 2026-11-01 12.500000 import", "fake-a 2026-11-02 3.250000 invoice-7", "fake-c 2026-11-01 2.750000 import"}
	if got := billsStored(t, st, "bills-p1"); !slices.Equal(got, want) {
		t.Fatalf("stored %q, want %q", got, want)
	}

	// The same import again changes nothing: no change, no write. An amount that rounds to the stored one is the same.
	ch3, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{
		{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 12.5000001},
		{Vendor: "fake-a", Day: "2026-11-02", AmountUSD: 3.25, Source: "invoice-7"},
	}, billsAudit, false)
	if err != nil || ch3 != nil {
		t.Fatalf("same import: %v %+v", err, ch3)
	}
	if n := billsChanges(t, st, "bills-p1"); n != 2 {
		t.Fatalf("%d bills changes, want 2", n)
	}
	if got := billsStored(t, st, "bills-p1"); !slices.Equal(got, want) {
		t.Fatalf("stored %q after a no-op import, want %q", got, want)
	}
	// The other project saw nothing.
	if got := billsStored(t, st, "bills-p2"); len(got) != 0 {
		t.Fatalf("bills-p2 stored %q", got)
	}
}

func TestPutBillsDryRun(t *testing.T) {
	st := billsStore(t)
	ctx := context.Background()
	ch, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 1}}, billsAudit, true)
	if err != nil {
		t.Fatal(err)
	}
	if ch == nil || ch.ID != 0 || ch.Kind != core.KindBills || ch.Name != "import" || ch.Version != 1 {
		t.Fatalf("dry run: change %+v", ch)
	}
	billsJSON(t, "after", ch.After, `[{"vendor": "fake-a", "day": "2026-11-01", "amount_usd": "1.000000", "source": "import"}]`)
	if got := billsStored(t, st, "bills-p1"); len(got) != 0 {
		t.Fatalf("dry run stored %q", got)
	}
	if n := billsChanges(t, st, "bills-p1"); n != 0 {
		t.Fatalf("dry run wrote %d change rows", n)
	}
	// The real write after it gets version 1 too.
	if ch, err = st.PutBills(ctx, "bills-p1", []core.VendorBill{{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 1}}, billsAudit, false); err != nil || ch == nil || ch.ID == 0 || ch.Version != 1 {
		t.Fatalf("write after the dry run: %v %+v", err, ch)
	}
}

func TestPutBillsRefuses(t *testing.T) {
	st := billsStore(t)
	ctx := context.Background()
	ok := core.VendorBill{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 1}
	with := func(f func(*core.VendorBill)) []core.VendorBill {
		b := ok
		f(&b)
		return []core.VendorBill{ok, b}
	}
	future := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	tooMany := make([]core.VendorBill, 10001)
	for i := range tooMany {
		tooMany[i] = core.VendorBill{Vendor: "fake-a", Day: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(time.DateOnly), AmountUSD: 1}
	}
	for _, c := range []struct {
		name  string
		bills []core.VendorBill
		audit core.Audit
		msg   string
	}{
		{"no rows", nil, billsAudit, "a bills import has 1 to 10000 rows, not 0"},
		{"too many rows", tooMany, billsAudit, "a bills import has 1 to 10000 rows, not 10001"},
		{"bad vendor", with(func(b *core.VendorBill) { b.Vendor = "Fake A" }), billsAudit, `bill 2: vendor "Fake A" is not a valid name`},
		{"bad day", with(func(b *core.VendorBill) { b.Day = "11/02/2026" }), billsAudit, `bill 2: day must be YYYY-MM-DD, not "11/02/2026"`},
		{"day before 2000", with(func(b *core.VendorBill) { b.Day = "1999-12-31" }), billsAudit, "bill 2: day 1999-12-31 is before 2000-01-01"},
		{"day after tomorrow", with(func(b *core.VendorBill) { b.Day = future }), billsAudit, "bill 2: day " + future + " is in the future"},
		{"negative amount", with(func(b *core.VendorBill) { b.Day, b.AmountUSD = "2026-11-02", -1 }), billsAudit, "bill 2: amount_usd must be 0 or more"},
		{"NaN", with(func(b *core.VendorBill) { b.Day, b.AmountUSD = "2026-11-02", math.NaN() }), billsAudit, "bill 2: amount_usd must be 0 or more"},
		{"infinite", with(func(b *core.VendorBill) { b.Day, b.AmountUSD = "2026-11-02", math.Inf(1) }), billsAudit, "bill 2: amount_usd must be 0 or more"},
		{"too large", with(func(b *core.VendorBill) { b.Day, b.AmountUSD = "2026-11-02", 1e12 }), billsAudit, "bill 2: amount_usd must be 0 or more"},
		{"bad source", with(func(b *core.VendorBill) { b.Day, b.Source = "2026-11-02", "an invoice" }), billsAudit, `bill 2: source "an invoice"`},
		{"duplicate", with(func(b *core.VendorBill) { b.AmountUSD = 2 }), billsAudit, "bill 2: vendor fake-a, day 2026-11-01 appears twice"},
		{"no reason", []core.VendorBill{ok}, core.Audit{Actor: "admin", ActorKind: "key"}, "a write needs a reason"},
	} {
		_, err := st.PutBills(ctx, "bills-p1", c.bills, c.audit, false)
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v, want ErrInvalid %q", c.name, err, c.msg)
		}
	}
	if got := billsStored(t, st, "bills-p1"); len(got) != 0 {
		t.Fatalf("refused imports stored %q", got)
	}
	if n := billsChanges(t, st, "bills-p1"); n != 0 {
		t.Fatalf("refused imports wrote %d change rows", n)
	}
	// Tomorrow is allowed: a vendor in another time zone may bill it first.
	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
	if _, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{{Vendor: "fake-a", Day: tomorrow}}, billsAudit, false); err != nil {
		t.Fatalf("a bill for tomorrow: %v", err)
	}
	// A project that does not exist is not found.
	if _, err := st.PutBills(ctx, "bills-none", []core.VendorBill{ok}, billsAudit, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a project that does not exist: %v", err)
	}
}

func TestReconcileBills(t *testing.T) {
	st := billsStore(t)
	ctx := context.Background()
	d := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	untrusted := spendRow("bills-p1", core.NewID(), 1, d.Add(3*time.Hour), "support.reply", "support", "fake-c", "ok", 0.5, core.Usage{})
	untrusted.Trusted, untrusted.Source = false, core.SourceIngest
	// A call made with a tenant's own vendor key is on the tenant's bill, not the operator's: never counted.
	tenantPaid := spendRow("bills-p1", core.NewID(), 1, d.Add(4*time.Hour), "support.reply", "support", "fake-a", "ok", 0.5, core.Usage{})
	tenantPaid.Payer, tenantPaid.Tenant, tenantPaid.TenantKeyID = core.PayerTenant, "t1", "tk_1"
	calls := []core.CallRow{
		spendRow("bills-p1", core.NewID(), 1, d.Add(time.Hour), "support.reply", "support", "fake-a", "ok", 1, core.Usage{}),
		tenantPaid,
		spendRow("bills-p1", core.NewID(), 1, d.Add(2*time.Hour), "support.reply", "support", "fake-c", "ok", 2, core.Usage{}),
		untrusted,
		spendRow("bills-p1", core.NewID(), 1, d.Add(25*time.Hour), "support.reply", "support", "fake-a", "ok", 3, core.Usage{}),
		// Another project, never counted.
		spendRow("bills-p2", core.NewID(), 1, d.Add(time.Hour), "support.reply", "support", "fake-a", "ok", 100, core.Usage{}),
		// The day before and the day after the range, never counted.
		spendRow("bills-p1", core.NewID(), 1, d.Add(-time.Minute), "support.reply", "support", "fake-a", "ok", 7, core.Usage{}),
		spendRow("bills-p1", core.NewID(), 1, d.Add(48*time.Hour), "support.reply", "support", "fake-a", "ok", 7, core.Usage{}),
	}
	if n, err := st.InsertCalls(ctx, calls); err != nil || n != int64(len(calls)) {
		t.Fatalf("InsertCalls: %d rows, %v", n, err)
	}
	if _, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{
		{Vendor: "fake-a", Day: "2026-10-05", AmountUSD: 1},
		{Vendor: "fake-c", Day: "2026-10-05", AmountUSD: 2.75},
		{Vendor: "fake-d", Day: "2026-10-05", AmountUSD: 4},
		{Vendor: "fake-d", Day: "2026-10-07", AmountUSD: 4}, // after the range
	}, billsAudit, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutBills(ctx, "bills-p2", []core.VendorBill{{Vendor: "fake-a", Day: "2026-10-05", AmountUSD: 9}}, billsAudit, false); err != nil {
		t.Fatal(err)
	}

	f := core.BillFilter{Project: "bills-p1", Since: d, Until: d.AddDate(0, 0, 2), Tolerance: 0.05}
	rows, err := st.ReconcileBills(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	billed := func(r core.BillReconcileRow, want float64) bool {
		return r.BilledUSD != nil && near(*r.BilledUSD, want)
	}
	if len(rows) != 4 {
		t.Fatalf("rows %+v, want 4", rows)
	}
	// By vendor, then by day.
	if r := rows[0]; r.Vendor != "fake-a" || r.Day != "2026-10-05" || !near(r.LedgerTrustedUSD, 1) || !near(r.LedgerUSD, 1) ||
		!billed(r, 1) || r.Diff != 0 || r.DiffPct != 0 || r.Flag {
		t.Errorf("fake-a day 1: %+v", r)
	}
	if r := rows[1]; r.Vendor != "fake-a" || r.Day != "2026-10-06" || !near(r.LedgerUSD, 3) || r.BilledUSD != nil ||
		r.Diff != 0 || r.DiffPct != 0 || r.Flag {
		t.Errorf("fake-a day 2, no bill: %+v", r)
	}
	if r := rows[2]; r.Vendor != "fake-c" || r.Day != "2026-10-05" || !near(r.LedgerTrustedUSD, 2) || !near(r.LedgerUSD, 2.5) ||
		!billed(r, 2.75) || !near(r.Diff, 0.25) || r.DiffPct != 0.0909 || !r.Flag {
		t.Errorf("fake-c day 1: %+v", r)
	}
	if r := rows[3]; r.Vendor != "fake-d" || r.Day != "2026-10-05" || r.LedgerUSD != 0 || r.LedgerTrustedUSD != 0 ||
		!billed(r, 4) || !near(r.Diff, 4) || r.DiffPct != 1 || !r.Flag {
		t.Errorf("fake-d day 1, no ledger rows: %+v", r)
	}
	b, _ := json.Marshal(rows[1])
	if strings.Contains(string(b), "billed_usd") {
		t.Errorf("a row with no bill has billed_usd: %s", b)
	}

	// A tolerance of 0.1 does not flag fake-c; 0 means 0.05.
	f.Tolerance = 0.1
	if rows, err = st.ReconcileBills(ctx, f); err != nil || len(rows) != 4 || rows[2].Flag || !rows[3].Flag {
		t.Fatalf("tolerance 0.1: %v %+v", err, rows)
	}
	f.Tolerance = 0
	if rows, err = st.ReconcileBills(ctx, f); err != nil || len(rows) != 4 || !rows[2].Flag {
		t.Fatalf("tolerance 0: %v %+v", err, rows)
	}

	// The vendor filter keeps only that vendor's rows.
	f.Vendor = "fake-c"
	if rows, err = st.ReconcileBills(ctx, f); err != nil || len(rows) != 1 || rows[0].Vendor != "fake-c" || !near(rows[0].LedgerUSD, 2.5) {
		t.Fatalf("vendor fake-c: %v %+v", err, rows)
	}
	// A project with no rows and no bills answers none.
	if rows, err = st.ReconcileBills(ctx, core.BillFilter{Project: "bills-none", Since: d, Until: d.AddDate(0, 0, 1)}); err != nil || len(rows) != 0 {
		t.Fatalf("a project with nothing: %v %+v", err, rows)
	}

	for _, c := range []struct {
		name string
		f    core.BillFilter
	}{
		{"367 days", core.BillFilter{Project: "bills-p1", Since: d, Until: d.AddDate(0, 0, 367)}},
		{"until before since", core.BillFilter{Project: "bills-p1", Since: d, Until: d.AddDate(0, 0, -1)}},
		{"until equals since", core.BillFilter{Project: "bills-p1", Since: d, Until: d}},
		{"tolerance 2", core.BillFilter{Project: "bills-p1", Since: d, Until: d.AddDate(0, 0, 1), Tolerance: 2}},
		{"negative tolerance", core.BillFilter{Project: "bills-p1", Since: d, Until: d.AddDate(0, 0, 1), Tolerance: -0.1}},
		{"bad vendor", core.BillFilter{Project: "bills-p1", Vendor: "Fake A", Since: d, Until: d.AddDate(0, 0, 1)}},
	} {
		if _, err := st.ReconcileBills(ctx, c.f); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", c.name, err)
		}
	}
	// 366 days is allowed.
	if _, err := st.ReconcileBills(ctx, core.BillFilter{Project: "bills-p1", Since: d, Until: d.AddDate(0, 0, 366)}); err != nil {
		t.Errorf("366 days: %v", err)
	}

	// A bill copied from the ledger's own number is stored with 6 decimals, the ledger has 9: the difference is
	// taken with the ledger at 6 decimals too, so the copy differs by 0 and is not flagged.
	small := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	ledger := 0.0000095
	if n, err := st.InsertCalls(ctx, []core.CallRow{
		spendRow("bills-p1", core.NewID(), 1, small.Add(time.Hour), "support.reply", "support", "fake-e", "ok", ledger, core.Usage{}),
	}); err != nil || n != 1 {
		t.Fatalf("InsertCalls: %d rows, %v", n, err)
	}
	if _, err := st.PutBills(ctx, "bills-p1", []core.VendorBill{{Vendor: "fake-e", Day: "2026-10-20", AmountUSD: ledger}}, billsAudit, false); err != nil {
		t.Fatal(err)
	}
	rows, err = st.ReconcileBills(ctx, core.BillFilter{Project: "bills-p1", Since: small, Until: small.AddDate(0, 0, 1), Tolerance: 0.05})
	if err != nil || len(rows) != 1 {
		t.Fatalf("a bill copied from the ledger: %v %+v", err, rows)
	}
	if r := rows[0]; r.Vendor != "fake-e" || !near(r.LedgerUSD, ledger) || r.BilledUSD == nil || r.Diff != 0 || r.DiffPct != 0 || r.Flag {
		t.Errorf("a bill copied from the ledger: %+v", r)
	}
}
