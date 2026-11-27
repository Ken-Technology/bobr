// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// tsSetup answers a store with project demo and today's UTC date.
func tsSetup(t *testing.T) (*store.PG, time.Time) {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	now := time.Now().UTC()
	return st, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// tsNear reports whether two dollar amounts agree to the counters' 9 decimals.
func tsNear(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// reserve is Reserve with the run's cap, the daily cap and the playground cap, failing on an error.
func reserve(t *testing.T, st *store.PG, run string, day time.Time, est, runCap, dailyCap, pgCap float64) string {
	t.Helper()
	refused, err := st.Reserve(context.Background(), "demo", run, day, est, runCap, dailyCap, pgCap)
	if err != nil {
		t.Fatalf("reserve %s %v: %v", run, est, err)
	}
	return refused
}

// runCounter answers a run counter's cap, spent and reserved, read by direct SQL.
func runCounter(t *testing.T, st *store.PG, run string) (capUSD, spent, reserved float64) {
	t.Helper()
	err := st.Pool().QueryRow(context.Background(),
		`SELECT cap_usd::float8, spent_usd::float8, reserved_usd::float8 FROM test_spend_runs WHERE project = 'demo' AND run = $1`, run).
		Scan(&capUSD, &spent, &reserved)
	if err != nil {
		t.Fatalf("the counter of %s: %v", run, err)
	}
	return capUSD, spent, reserved
}

// dayCounter answers a day row's four amounts, read by direct SQL.
func dayCounter(t *testing.T, st *store.PG, day time.Time) (spent, reserved, pgSpent, pgReserved float64) {
	t.Helper()
	err := st.Pool().QueryRow(context.Background(), `SELECT spent_usd::float8, reserved_usd::float8, playground_spent_usd::float8,
		playground_reserved_usd::float8 FROM test_spend_days WHERE project = 'demo' AND day = $1::date`, day.Format(time.DateOnly)).
		Scan(&spent, &reserved, &pgSpent, &pgReserved)
	if err != nil {
		t.Fatalf("the day row of %s: %v", day.Format(time.DateOnly), err)
	}
	return spent, reserved, pgSpent, pgReserved
}

func TestTestSpendRunCap(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if err := st.OpenTestRun(ctx, "demo", "r1", 0.01); err != nil {
		t.Fatal(err)
	}
	if got := reserve(t, st, "r1", day, 0.006, 5, 50, 5); got != "" {
		t.Fatalf("the first reserve was refused by %q", got)
	}
	if got := reserve(t, st, "r1", day, 0.006, 5, 50, 5); got != "run:r1" {
		t.Fatalf("the second reserve answered %q, want run:r1", got)
	}
	spent, reserved, err := st.DaySpent(ctx, "demo", day)
	if err != nil {
		t.Fatal(err)
	}
	if !tsNear(spent, 0) || !tsNear(reserved, 0.006) {
		t.Fatalf("the day holds spent %v reserved %v, want 0 and 0.006", spent, reserved)
	}
	if capUSD, _, reserved := runCounter(t, st, "r1"); !tsNear(capUSD, 0.01) || !tsNear(reserved, 0.006) {
		t.Fatalf("r1 holds cap %v reserved %v, want 0.01 and 0.006: the run cap is the one OpenTestRun set", capUSD, reserved)
	}
	// A day with no row holds nothing.
	if spent, reserved, err := st.DaySpent(ctx, "demo", day.AddDate(0, 0, 1)); err != nil || spent != 0 || reserved != 0 {
		t.Fatalf("tomorrow holds %v %v (%v), want 0 and 0", spent, reserved, err)
	}
}

func TestTestSpendDailyCap(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	for _, r := range []string{"r1", "r2"} {
		if err := st.OpenTestRun(ctx, "demo", r, 1); err != nil {
			t.Fatal(err)
		}
	}
	if got := reserve(t, st, "r1", day, 0.006, 5, 0.01, 5); got != "" {
		t.Fatalf("r1 was refused by %q", got)
	}
	if got := reserve(t, st, "r2", day, 0.006, 5, 0.01, 5); got != core.TestDailyBudget {
		t.Fatalf("r2 answered %q, want %s", got, core.TestDailyBudget)
	}
	if _, _, reserved := runCounter(t, st, "r2"); reserved != 0 {
		t.Fatalf("r2 holds reserved %v, want 0: the refusal rolls back its run counter", reserved)
	}
	if _, reserved, _, _ := dayCounter(t, st, day); !tsNear(reserved, 0.006) {
		t.Fatalf("the day holds reserved %v, want 0.006", reserved)
	}
}

func TestTestSpendOpensUnknownTag(t *testing.T) {
	st, day := tsSetup(t)
	if got := reserve(t, st, "playground-1", day, 0.006, 0.01, 50, 5); got != "" {
		t.Fatalf("the first reserve was refused by %q", got)
	}
	if capUSD, _, _ := runCounter(t, st, "playground-1"); !tsNear(capUSD, 0.01) {
		t.Fatalf("the new counter's cap is %v, want 0.01", capUSD)
	}
	if got := reserve(t, st, "playground-1", day, 0.006, 0.01, 50, 5); got != "run:playground-1" {
		t.Fatalf("the second reserve answered %q, want run:playground-1", got)
	}
}

func TestTestSpendClosed(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if err := st.OpenTestRun(ctx, "demo", "r1", 1); err != nil {
		t.Fatal(err)
	}
	if got := reserve(t, st, "r1", day, 0.002, 5, 50, 5); got != "" {
		t.Fatalf("refused by %q", got)
	}
	if err := st.CloseTestRun(ctx, "demo", "r1"); err != nil {
		t.Fatal(err)
	}
	if got := reserve(t, st, "r1", day, 0, 5, 50, 5); got != "run:r1" {
		t.Fatalf("a closed run answered %q, want run:r1", got)
	}
	if _, _, reserved := runCounter(t, st, "r1"); reserved != 0 {
		t.Fatalf("the closed run holds reserved %v, want 0", reserved)
	}
	// A tag with no counter stays closed: a later reserve does not open it again.
	if err := st.CloseTestRun(ctx, "demo", "r9"); err != nil {
		t.Fatal(err)
	}
	if got := reserve(t, st, "r9", day, 0, 5, 50, 5); got != "run:r9" {
		t.Fatalf("a tag closed before its first reserve answered %q, want run:r9", got)
	}
}

func TestTestSpendPlaygroundCap(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if got := reserve(t, st, "playground-1", day, 0.006, 5, 50, 0.01); got != "" {
		t.Fatalf("playground-1 was refused by %q", got)
	}
	if got := reserve(t, st, "playground-2", day, 0.006, 5, 50, 0.01); got != core.TestPlaygroundBudget {
		t.Fatalf("playground-2 answered %q, want %s", got, core.TestPlaygroundBudget)
	}
	if _, reserved, _, pgReserved := dayCounter(t, st, day); !tsNear(reserved, 0.006) || !tsNear(pgReserved, 0.006) {
		t.Fatalf("the day holds reserved %v and playground reserved %v, want 0.006 and 0.006", reserved, pgReserved)
	}
	// The refusal rolled back the whole transaction, the new tag's counter with it.
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM test_spend_runs WHERE project = 'demo' AND run = 'playground-2'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("playground-2 has %d counters (%v), want none", n, err)
	}
	// The playground cap applies only to playground tags.
	if got := reserve(t, st, "try-1", day, 0.006, 5, 50, 0.01); got != "" {
		t.Fatalf("try-1 was refused by %q", got)
	}
	if err := st.Settle(ctx, "demo", "playground-1", day, 0.006, 0.002); err != nil {
		t.Fatal(err)
	}
	spent, reserved, pgSpent, pgReserved := dayCounter(t, st, day)
	if !tsNear(spent, 0.002) || !tsNear(reserved, 0.006) || !tsNear(pgSpent, 0.002) || !tsNear(pgReserved, 0) {
		t.Fatalf("after the settle the day holds spent %v reserved %v playground %v %v, want 0.002 0.006 0.002 0",
			spent, reserved, pgSpent, pgReserved)
	}
}

func TestTestSpendConcurrent(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if err := st.OpenTestRun(ctx, "demo", "r1", 0.01); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	admitted := 0
	for range 20 {
		wg.Go(func() {
			refused, err := st.Reserve(ctx, "demo", "r1", day, 0.001, 5, 50, 5)
			if err != nil {
				t.Error(err)
				return
			}
			if refused == "" {
				mu.Lock()
				admitted++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if admitted != 10 {
		t.Fatalf("%d of 20 reservations of 0.001 admitted under a cap of 0.01, want 10", admitted)
	}
	if _, _, reserved := runCounter(t, st, "r1"); !tsNear(reserved, 0.01) {
		t.Fatalf("r1 holds reserved %v, want 0.01", reserved)
	}
}

func TestTestSpendSettle(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if got := reserve(t, st, "r1", day, 0.006, 5, 50, 5); got != "" {
		t.Fatalf("refused by %q", got)
	}
	check := func(wantSpent float64) {
		t.Helper()
		_, spent, reserved := runCounter(t, st, "r1")
		dSpent, dReserved, _, _ := dayCounter(t, st, day)
		if !tsNear(spent, wantSpent) || reserved != 0 || !tsNear(dSpent, wantSpent) || dReserved != 0 {
			t.Fatalf("run spent %v reserved %v, day spent %v reserved %v; want spent %v and reserved 0 on both",
				spent, reserved, dSpent, dReserved, wantSpent)
		}
	}
	if err := st.Settle(ctx, "demo", "r1", day, 0.006, 0.002); err != nil {
		t.Fatal(err)
	}
	check(0.002)
	// A second settle of the same attempt floors the reservation at 0.
	if err := st.Settle(ctx, "demo", "r1", day, 0.006, 0.002); err != nil {
		t.Fatal(err)
	}
	check(0.004)
}

func TestTestSpendClearStale(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if got := reserve(t, st, "old", day, 0.003, 5, 50, 5); got != "" {
		t.Fatalf("refused by %q", got)
	}
	if got := reserve(t, st, "new", day, 0.002, 5, 50, 5); got != "" {
		t.Fatalf("refused by %q", got)
	}
	if got := reserve(t, st, "playground-old", day, 0.001, 5, 50, 5); got != "" {
		t.Fatalf("refused by %q", got)
	}
	now := time.Now().UTC()
	// "old" and "playground-old" were last touched 20 minutes ago, on today's date (or yesterday's,
	// just after midnight: the day row of that date is the one cleared).
	touched := now.Add(-20 * time.Minute)
	touchedDay := time.Date(touched.Year(), touched.Month(), touched.Day(), 0, 0, 0, 0, time.UTC)
	if !touchedDay.Equal(day) {
		t.Skip("the clock is within 20 minutes after UTC midnight")
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE test_spend_runs SET updated_at = $1 WHERE project = 'demo' AND run IN ('old', 'playground-old')`, touched); err != nil {
		t.Fatal(err)
	}
	// Yesterday's row was left with reservations.
	yesterday := day.AddDate(0, 0, -1)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO test_spend_days (project, day, reserved_usd, playground_reserved_usd)
		VALUES ('demo', $1::date, 0.5, 0.25)`, yesterday.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}

	cleared, err := st.ClearStale(ctx, now, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if cleared != 2 {
		t.Fatalf("cleared %d counters, want 2", cleared)
	}
	if _, _, reserved := runCounter(t, st, "old"); reserved != 0 {
		t.Fatalf("old holds reserved %v, want 0", reserved)
	}
	if _, _, reserved := runCounter(t, st, "new"); !tsNear(reserved, 0.002) {
		t.Fatalf("new holds reserved %v, want 0.002", reserved)
	}
	if _, reserved, _, pgReserved := dayCounter(t, st, day); !tsNear(reserved, 0.002) || pgReserved != 0 {
		t.Fatalf("today holds reserved %v and playground reserved %v, want 0.002 and 0", reserved, pgReserved)
	}
	if _, reserved, _, pgReserved := dayCounter(t, st, yesterday); reserved != 0 || pgReserved != 0 {
		t.Fatalf("yesterday holds reserved %v and playground reserved %v, want 0 and 0", reserved, pgReserved)
	}
	// A settle after the clear floors at 0.
	if err := st.Settle(ctx, "demo", "old", day, 0.003, 0.001); err != nil {
		t.Fatal(err)
	}
	if _, spent, reserved := runCounter(t, st, "old"); !tsNear(spent, 0.001) || reserved != 0 {
		t.Fatalf("old after a late settle holds spent %v reserved %v, want 0.001 and 0", spent, reserved)
	}
	if _, reserved, _, _ := dayCounter(t, st, day); !tsNear(reserved, 0) {
		t.Fatalf("today after a late settle holds reserved %v, want 0 (0.002 less the 0.003 floored)", reserved)
	}
	// Nothing is stale any more.
	if cleared, err := st.ClearStale(ctx, now, 15*time.Minute); err != nil || cleared != 0 {
		t.Fatalf("a second clear cleared %d (%v), want 0", cleared, err)
	}
}

// A cap above what the counter's numeric(18,9) column holds opens the counter with the largest cap it holds,
// instead of failing every reservation with a numeric overflow.
func TestTestSpendCapAboveColumn(t *testing.T) {
	ctx := context.Background()
	st, day := tsSetup(t)
	if err := st.OpenTestRun(ctx, "demo", "r1", 1e12); err != nil {
		t.Fatalf("open with a cap of 1e12: %v", err)
	}
	if capUSD, _, _ := runCounter(t, st, "r1"); capUSD != 999999999 {
		t.Fatalf("r1's cap is %v, want 999999999", capUSD)
	}
	if got := reserve(t, st, "playground-1", day, 0.006, 1e12, 50, 5); got != "" {
		t.Fatalf("a new tag with a run cap of 1e12 was refused by %q", got)
	}
	if capUSD, _, _ := runCounter(t, st, "playground-1"); capUSD != 999999999 {
		t.Fatalf("playground-1's cap is %v, want 999999999", capUSD)
	}
}
