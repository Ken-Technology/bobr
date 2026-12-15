// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// spendRow is one ledger row for the spend tests.
func spendRow(project, callID string, attempt int, at time.Time, op, group, vendor, status string, cost float64, u core.Usage) core.CallRow {
	id := callID
	if attempt > 1 {
		id = core.NewID()
	}
	src := core.CostPriceTable
	if cost == 0 {
		src = core.CostNone
	}
	return core.CallRow{ID: id, CallID: callID, Attempt: attempt, Project: project, StartedAt: at, Operation: op, Group: group,
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: vendor, VendorModel: "small-1", Status: status,
		Usage: u, CostUSD: cost, CostSource: src, CacheStatus: "off", Trusted: true, Source: "gateway"}
}

// spendSplit checks that the last row is the total and no other is, and returns the rows before it and the total.
func spendSplit(t *testing.T, rows []core.SpendRow) ([]core.SpendRow, core.SpendRow) {
	t.Helper()
	if len(rows) == 0 || !rows[len(rows)-1].Total {
		t.Fatalf("the last row is not the total: %+v", rows)
	}
	total := rows[len(rows)-1]
	if total.Key != "" || total.Day != "" || total.Others {
		t.Fatalf("the total has a key, day or others: %+v", total)
	}
	for _, r := range rows[:len(rows)-1] {
		if r.Total {
			t.Fatalf("a total before the last row: %+v", rows)
		}
	}
	return rows[:len(rows)-1], total
}

func spendKeys(rows []core.SpendRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Day+"|"+r.Key)
	}
	return out
}

func TestSpendStore(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	day1 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 10, 2, 23, 30, 0, 0, time.UTC)
	a, b, c := core.NewID(), core.NewID(), core.NewID()
	rows := []core.CallRow{
		// Call A on day 1: fails on fake-a, then succeeds on fake-b.
		spendRow("spend-p1", a, 1, day1, "support.reply", "support", "fake-a", "error", 0, core.Usage{}),
		spendRow("spend-p1", a, 2, day1.Add(time.Second), "support.reply", "support", "fake-b", "ok", 0.00001,
			core.Usage{InputTokens: 10, CacheReadTokens: 2, CacheWriteTokens: 1, CacheWriteLongTokens: 6, ReasoningTokens: 3, OutputTokens: 4}),
		// Call B on day 1, another group.
		spendRow("spend-p1", b, 1, day1.Add(time.Hour), "billing.invoice", "billing", "fake-a", "ok", 0.00002, core.Usage{InputTokens: 20, OutputTokens: 8}),
		// Call C on day 2.
		spendRow("spend-p1", c, 1, day2, "support.reply", "support", "fake-a", "ok", 0.000005, core.Usage{InputTokens: 5, OutputTokens: 1}),
		// Another project, never counted.
		spendRow("spend-p2", core.NewID(), 1, day1, "support.reply", "support", "fake-a", "ok", 1, core.Usage{InputTokens: 1}),
		// Call G on day 1, posted by another app: spend counts it whatever trusted says.
		spendRow("spend-p1", core.NewID(), 1, day1.Add(2*time.Hour), "billing.invoice", "billing", "fake-a", "ok", 0.00003, core.Usage{InputTokens: 3}),
	}
	rows[5].Trusted, rows[5].Source = false, core.SourceIngest
	if n, err := st.InsertCalls(ctx, rows); err != nil || n != 6 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	spend := func(project string, f core.SpendFilter) []core.SpendRow {
		t.Helper()
		got, err := st.Spend(ctx, project, f)
		if err != nil {
			t.Fatalf("Spend(%s, %+v): %v", project, f, err)
		}
		rows, _ := spendSplit(t, got)
		return rows
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

	// By group, the default.
	g := spend("spend-p1", core.SpendFilter{})
	if len(g) != 2 || g[0].Key != "billing" || g[0].Calls != 2 || !near(g[0].CostUSD, 0.00005) || g[1].Key != "support" {
		t.Fatalf("by group: %+v", g)
	}
	s := g[1]
	if s.Calls != 2 || !near(s.CostUSD, 0.000015) || s.Errors != 1 || s.Day != "" || s.Others || s.UnpricedCalls != 0 ||
		s.InputTokens != 15 || s.CacheReadTokens != 2 || s.CacheWriteTokens != 1 || s.CacheWriteLongTokens != 6 ||
		s.ReasoningTokens != 3 || s.OutputTokens != 5 {
		t.Fatalf("support: %+v", s)
	}

	// By vendor: call A counts once on each vendor it tried.
	v := spend("spend-p1", core.SpendFilter{By: "vendor"})
	if len(v) != 2 || v[0].Key != "fake-a" || v[0].Calls != 4 || !near(v[0].CostUSD, 0.000055) || v[0].Errors != 1 ||
		v[1].Key != "fake-b" || v[1].Calls != 1 || !near(v[1].CostUSD, 0.00001) {
		t.Fatalf("by vendor: %+v", v)
	}

	// By model, by operation.
	if m := spend("spend-p1", core.SpendFilter{By: "model"}); len(m) != 1 || m[0].Key != "small-1" || m[0].Calls != 4 || !near(m[0].CostUSD, 0.000065) {
		t.Fatalf("by model: %+v", m)
	}
	if o := spend("spend-p1", core.SpendFilter{By: "operation"}); len(o) != 2 || o[0].Key != "billing.invoice" || o[1].Key != "support.reply" {
		t.Fatalf("by operation: %+v", o)
	}

	// By day, and by operation split by day: ordered by day, then key.
	d := spend("spend-p1", core.SpendFilter{By: "day"})
	if len(d) != 2 || d[0].Key != "2026-10-01" || d[0].Calls != 3 || !near(d[0].CostUSD, 0.00006) || d[1].Key != "2026-10-02" {
		t.Fatalf("by day: %+v", d)
	}
	od := spend("spend-p1", core.SpendFilter{By: "operation", Interval: "day"})
	want := []string{"2026-10-01|billing.invoice", "2026-10-01|support.reply", "2026-10-02|support.reply"}
	if got := spendKeys(od); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("by operation per day: %v", got)
	}

	// Time range and filters.
	if r := spend("spend-p1", core.SpendFilter{Since: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)}); len(r) != 1 || r[0].Calls != 1 || !near(r[0].CostUSD, 0.000005) {
		t.Fatalf("since day 2: %+v", r)
	}
	if r := spend("spend-p1", core.SpendFilter{Until: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), By: "day"}); len(r) != 1 || r[0].Key != "2026-10-01" {
		t.Fatalf("until day 2: %+v", r)
	}
	// Since takes a call that starts exactly then; until does not.
	if r := spend("spend-p1", core.SpendFilter{Since: day2}); len(r) != 1 || r[0].Key != "support" || r[0].Calls != 1 || !near(r[0].CostUSD, 0.000005) {
		t.Fatalf("since day2: %+v", r)
	}
	if r := spend("spend-p1", core.SpendFilter{Until: day2, By: "day"}); len(r) != 1 || r[0].Key != "2026-10-01" {
		t.Fatalf("until day2: %+v", r)
	}
	if r := spend("spend-p1", core.SpendFilter{By: "operation", Group: "billing"}); len(r) != 1 || r[0].Key != "billing.invoice" {
		t.Fatalf("group filter: %+v", r)
	}
	if r := spend("spend-p1", core.SpendFilter{By: "vendor", Operation: "support.reply"}); len(r) != 2 || r[0].Calls != 2 {
		t.Fatalf("operation filter: %+v", r)
	}

	// Limit: billing.invoice costs the most and keeps its row; support.reply falls into the others row, last.
	l := spend("spend-p1", core.SpendFilter{By: "operation", Limit: 1})
	if len(l) != 2 || l[0].Key != "billing.invoice" || l[0].Others || !l[1].Others || l[1].Key != "" ||
		l[1].Calls != 2 || !near(l[1].CostUSD, 0.000015) || l[1].Errors != 1 {
		t.Fatalf("limit 1: %+v", l)
	}
	ld := spend("spend-p1", core.SpendFilter{By: "operation", Interval: "day", Limit: 1})
	want = []string{"2026-10-01|billing.invoice", "2026-10-01|", "2026-10-02|"}
	if got := spendKeys(ld); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || !ld[1].Others || !ld[2].Others {
		t.Fatalf("limit 1 per day: %v", got)
	}
	if r := spend("spend-p1", core.SpendFilter{By: "day", Limit: 1}); len(r) != 2 || r[0].Others || r[1].Others {
		t.Fatalf("by day ignores the limit: %+v", r)
	}

	// Wasted cost, unpriced calls, by status and by tier, in a third project.
	dd, e, f := core.NewID(), core.NewID(), core.NewID()
	more := []core.CallRow{
		// Call D: a billed empty answer on tier 0, then an answer on tier 1.
		spendRow("spend-p3", dd, 1, day1, "support.reply", "support", "fake-a", "error", 0.000004, core.Usage{InputTokens: 12}),
		spendRow("spend-p3", dd, 2, day1.Add(time.Second), "support.reply", "support", "fake-b", "ok", 0.000022, core.Usage{InputTokens: 12, OutputTokens: 5}),
		// Call E: answered by a model with no price.
		spendRow("spend-p3", e, 1, day1.Add(time.Minute), "support.reply", "support", "fake-a", "ok", 0, core.Usage{InputTokens: 10, OutputTokens: 2}),
		// Call F: failed and used nothing.
		spendRow("spend-p3", f, 1, day1.Add(2*time.Minute), "support.reply", "support", "fake-a", "error", 0, core.Usage{}),
		// Call H: no price, and its usage is only units.
		spendRow("spend-p3", core.NewID(), 1, day1.Add(3*time.Minute), "support.reply", "support", "fake-a", "ok", 0, core.Usage{Units: 3}),
	}
	more[0].ErrorKind, more[3].ErrorKind = core.ErrEmptyOutput, core.ErrServer
	more[1].Tier = 1
	if n, err := st.InsertCalls(ctx, more); err != nil || n != 5 {
		t.Fatalf("insert p3: %d, %v", n, err)
	}
	if r := spend("spend-p3", core.SpendFilter{}); len(r) != 1 || r[0].Calls != 4 || !near(r[0].CostUSD, 0.000026) ||
		!near(r[0].WastedCostUSD, 0.000004) || r[0].UnpricedCalls != 2 || r[0].Errors != 2 {
		t.Fatalf("p3 by group: %+v", r)
	}
	st3 := spend("spend-p3", core.SpendFilter{By: "status"})
	if len(st3) != 2 || st3[0].Key != "error" || st3[0].Calls != 2 || !near(st3[0].WastedCostUSD, 0.000004) ||
		st3[1].Key != "ok" || st3[1].Calls != 3 || !near(st3[1].CostUSD, 0.000022) || st3[1].WastedCostUSD != 0 || st3[1].UnpricedCalls != 2 {
		t.Fatalf("p3 by status: %+v", st3)
	}
	tr := spend("spend-p3", core.SpendFilter{By: "tier"})
	if len(tr) != 2 || tr[0].Key != "0" || tr[0].Calls != 4 || !near(tr[0].CostUSD, 0.000004) ||
		tr[1].Key != "1" || tr[1].Calls != 1 || !near(tr[1].CostUSD, 0.000022) {
		t.Fatalf("p3 by tier: %+v", tr)
	}

	// Keys compare as bytes, not by the database's collation, tiers as numbers, and a tie in cost
	// picks the kept keys by key.
	p4 := []core.CallRow{
		spendRow("spend-p4", core.NewID(), 1, day1, "alpha.op", "alpha", "fake-a", "ok", 0.000001, core.Usage{InputTokens: 1}),
		spendRow("spend-p4", core.NewID(), 1, day1, "Zeta.op", "Zeta", "fake-a", "ok", 0.000001, core.Usage{InputTokens: 1}),
		spendRow("spend-p4", core.NewID(), 1, day1, "beta.op", "beta", "fake-a", "ok", 0.000001, core.Usage{InputTokens: 1}),
	}
	p4[0].Tier, p4[1].Tier, p4[2].Tier = 10, 2, 0
	if n, err := st.InsertCalls(ctx, p4); err != nil || n != 3 {
		t.Fatalf("insert p4: %d, %v", n, err)
	}
	want = []string{"|Zeta", "|alpha", "|beta"}
	if got := spendKeys(spend("spend-p4", core.SpendFilter{})); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("p4 by group: %v", got)
	}
	want = []string{"|0", "|2", "|10"}
	if got := spendKeys(spend("spend-p4", core.SpendFilter{By: "tier"})); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("p4 by tier: %v", got)
	}
	p4l := spend("spend-p4", core.SpendFilter{Limit: 2})
	if got := spendKeys(p4l); len(got) != 3 || got[0] != "|Zeta" || got[1] != "|alpha" || got[2] != "|" || !p4l[2].Others || p4l[2].Calls != 1 {
		t.Fatalf("p4 limit 2: %v", got)
	}

	// Nothing matches: only the total, all zero.
	if r, err := st.Spend(ctx, "spend-none", core.SpendFilter{}); err != nil || len(r) != 1 || r[0] != (core.SpendRow{Total: true}) {
		t.Fatalf("empty project: %+v, %v", r, err)
	}

	// Trusted: call G was posted by an app, every other row of spend-p1 was written by bobr.
	no, yes := false, true
	if r := spend("spend-p1", core.SpendFilter{Trusted: &no}); len(r) != 1 || r[0].Key != "billing" || r[0].Calls != 1 || !near(r[0].CostUSD, 0.00003) {
		t.Fatalf("trusted false: %+v", r)
	}
	if r := spend("spend-p1", core.SpendFilter{Trusted: &yes}); len(r) != 2 || r[0].Calls != 1 || !near(r[0].CostUSD, 0.00002) ||
		r[1].Calls != 2 || !near(r[1].CostUSD, 0.000015) {
		t.Fatalf("trusted true: %+v", r)
	}

	// Invalid filters.
	for _, f := range []core.SpendFilter{{By: "key"}, {Interval: "week"}, {By: "day", Interval: "day"}, {Limit: -1}, {Limit: 1001}} {
		if _, err := st.Spend(ctx, "spend-p1", f); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("Spend(%+v) = %v, want ErrInvalid", f, err)
		}
	}
}

// Spend sums by lane, run and source, and filters on run, source and the run tag.
func TestSpendBySeamColumns(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	u := core.Usage{InputTokens: 10, OutputTokens: 2}
	a := spendRow("spend-seams", core.NewID(), 1, day, "support.reply", "support", "fake-a", "ok", 0.00001, u)
	a.Lane, a.Source = core.LaneSync, core.SourceGateway
	b := spendRow("spend-seams", core.NewID(), 1, day.Add(time.Minute), "support.reply", "support", "fake-a", "ok", 0.00002, u)
	b.Lane, b.Source = core.LaneBatch, core.SourceIngest
	c := spendRow("spend-seams", core.NewID(), 1, day.Add(2*time.Minute), "support.reply", "support", "fake-a", "ok", 0.00004, u)
	c.Lane, c.Run, c.Source, c.Experiment = core.LaneSync, "r1", core.SourceEval, "x1"
	if n, err := st.InsertCalls(ctx, []core.CallRow{a, b, c}); err != nil || n != 3 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	spend := func(f core.SpendFilter) []core.SpendRow {
		t.Helper()
		got, err := st.Spend(ctx, "spend-seams", f)
		if err != nil {
			t.Fatalf("Spend(%+v): %v", f, err)
		}
		rows, _ := spendSplit(t, got)
		return rows
	}
	near := func(x, y float64) bool { return math.Abs(x-y) < 1e-12 }
	no := false

	l := spend(core.SpendFilter{By: "lane"})
	if got := spendKeys(l); !slices.Equal(got, []string{"|batch", "|sync"}) || l[1].Calls != 2 {
		t.Fatalf("by lane: %+v", l)
	}
	if got := spendKeys(spend(core.SpendFilter{By: "run"})); !slices.Equal(got, []string{"|", "|r1"}) {
		t.Fatalf("by run: %v", got)
	}
	if e := spend(core.SpendFilter{By: "experiment"}); !slices.Equal(spendKeys(e), []string{"|", "|x1"}) || e[0].Calls != 2 || e[1].Calls != 1 {
		t.Fatalf("by experiment: %+v", e)
	}
	if got := spendKeys(spend(core.SpendFilter{By: "source", Tagged: &no})); !slices.Equal(got, []string{"|gateway", "|ingest"}) {
		t.Fatalf("by source, untagged: %v", got)
	}
	if r := spend(core.SpendFilter{Source: "eval"}); len(r) != 1 || r[0].Calls != 1 || !near(r[0].CostUSD, 0.00004) {
		t.Fatalf("source eval: %+v", r)
	}
	if r := spend(core.SpendFilter{Run: "r1", By: "operation"}); len(r) != 1 || r[0].Calls != 1 {
		t.Fatalf("run r1 by operation: %+v", r)
	}
	_, err := st.Spend(ctx, "spend-seams", core.SpendFilter{By: "job"})
	if !errors.Is(err, core.ErrInvalid) ||
		!strings.HasPrefix(err.Error(), "by must be group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller") {
		t.Fatalf("by job: %v", err)
	}
}

// Spend sums by the variant a call ran, like any plain column: with the operation filter, by day, and
// with the variant named in the refusal of a by it does not know.
func TestSpendByVariant(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	day1 := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour)
	u := core.Usage{InputTokens: 10, OutputTokens: 2}
	a := spendRow("spend-variant", core.NewID(), 1, day1, "support.reply", "support", "fake-a", "ok", 0.00001, u)
	b := spendRow("spend-variant", core.NewID(), 1, day2, "support.reply", "support", "fake-a", "ok", 0.00002, u)
	c := spendRow("spend-variant", core.NewID(), 1, day1.Add(time.Minute), "support.reply", "support", "fake-a", "ok", 0.00004, u)
	c.Variant = "b"
	d := spendRow("spend-variant", core.NewID(), 1, day1.Add(2*time.Minute), "billing.invoice", "billing", "fake-a", "ok", 0.00008, u)
	if n, err := st.InsertCalls(ctx, []core.CallRow{a, b, c, d}); err != nil || n != 4 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	spend := func(f core.SpendFilter) ([]core.SpendRow, core.SpendRow) {
		t.Helper()
		got, err := st.Spend(ctx, "spend-variant", f)
		if err != nil {
			t.Fatalf("Spend(%+v): %v", f, err)
		}
		return spendSplit(t, got)
	}
	near := func(x, y float64) bool { return math.Abs(x-y) < 1e-12 }

	v, total := spend(core.SpendFilter{By: "variant"})
	if !slices.Equal(spendKeys(v), []string{"|b", "|default"}) ||
		v[0].Calls != 1 || !near(v[0].CostUSD, 0.00004) || v[1].Calls != 3 || !near(v[1].CostUSD, 0.00011) {
		t.Fatalf("by variant: %+v", v)
	}
	if total.Calls != 4 || v[0].Calls+v[1].Calls != total.Calls || !near(v[0].CostUSD+v[1].CostUSD, total.CostUSD) ||
		!near(total.CostUSD, 0.00015) || v[0].InputTokens+v[1].InputTokens != total.InputTokens {
		t.Fatalf("by variant, the rows %+v do not add up to the total %+v", v, total)
	}

	op, _ := spend(core.SpendFilter{By: "variant", Operation: "support.reply"})
	if !slices.Equal(spendKeys(op), []string{"|b", "|default"}) ||
		op[0].Calls != 1 || !near(op[0].CostUSD, 0.00004) || op[1].Calls != 2 || !near(op[1].CostUSD, 0.00003) {
		t.Fatalf("by variant of support.reply: %+v", op)
	}

	days, _ := spend(core.SpendFilter{By: "variant", Interval: "day"})
	if !slices.Equal(spendKeys(days), []string{"2026-11-23|b", "2026-11-23|default", "2026-11-24|default"}) ||
		days[1].Calls != 2 || !near(days[1].CostUSD, 0.00009) || days[2].Calls != 1 || !near(days[2].CostUSD, 0.00002) {
		t.Fatalf("by variant and day: %+v", days)
	}

	_, err := st.Spend(ctx, "spend-variant", core.SpendFilter{By: "variants"})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "variant or caller, not \"variants\"") {
		t.Fatalf("by variants: %v", err)
	}
}

// The total counts a call once whatever the grouping, and a call that ran with no cost and no usage
// is unpriced unless it was a cache hit or failed.
func TestSpendTotal(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	spend := func(project string, f core.SpendFilter) ([]core.SpendRow, core.SpendRow) {
		t.Helper()
		got, err := st.Spend(ctx, project, f)
		if err != nil {
			t.Fatalf("Spend(%s, %+v): %v", project, f, err)
		}
		return spendSplit(t, got)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

	// One call that fell back from fake-a to fake-b.
	call := core.NewID()
	fellBack := []core.CallRow{
		spendRow("spend-total", call, 1, day, "support.reply", "support", "fake-a", "error", 0.000004, core.Usage{InputTokens: 12}),
		spendRow("spend-total", call, 2, day.Add(time.Second), "support.reply", "support", "fake-b", "ok", 0.000022,
			core.Usage{InputTokens: 12, OutputTokens: 5}),
	}
	fellBack[1].Tier = 1
	if n, err := st.InsertCalls(ctx, fellBack); err != nil || n != 2 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	for _, by := range []string{"vendor", "status", "tier"} {
		rows, total := spend("spend-total", core.SpendFilter{By: by})
		if len(rows) != 2 || rows[0].Calls != 1 || rows[1].Calls != 1 {
			t.Fatalf("by %s: %+v", by, rows)
		}
		if total.Calls != 1 || !near(total.CostUSD, 0.000026) || !near(total.WastedCostUSD, 0.000004) || total.UnpricedCalls != 0 ||
			total.InputTokens != 24 || total.OutputTokens != 5 || total.Errors != 1 {
			t.Fatalf("by %s, total: %+v", by, total)
		}
	}
	if _, total := spend("spend-total", core.SpendFilter{By: "operation", Interval: "day", Limit: 1}); total.Calls != 1 || total.Day != "" {
		t.Fatalf("by operation per day, total: %+v", total)
	}

	// Unpriced: an ok row with no usage and no cost is; an ok cache hit and an error row are not.
	noUsage := spendRow("spend-unpriced", core.NewID(), 1, day, "support.reply", "support", "fake-a", "ok", 0, core.Usage{})
	hit := spendRow("spend-unpriced", core.NewID(), 1, day, "support.reply", "support", "fake-a", "ok", 0, core.Usage{})
	hit.CacheStatus = core.CacheHit
	failed := spendRow("spend-unpriced", core.NewID(), 1, day, "support.reply", "support", "fake-a", "error", 0, core.Usage{})
	if n, err := st.InsertCalls(ctx, []core.CallRow{noUsage, hit, failed}); err != nil || n != 3 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	rows, total := spend("spend-unpriced", core.SpendFilter{})
	if len(rows) != 1 || rows[0].Calls != 3 || rows[0].UnpricedCalls != 1 || total.Calls != 3 || total.UnpricedCalls != 1 {
		t.Fatalf("unpriced: %+v, total %+v", rows, total)
	}
	if bs, _ := spend("spend-unpriced", core.SpendFilter{By: "status"}); len(bs) != 2 || bs[0].UnpricedCalls != 0 || bs[1].UnpricedCalls != 1 {
		t.Fatalf("unpriced by status: %+v", bs)
	}
}

// TestFiltersReadPartialIndexes: the run, experiment, job_id and tenant filters of the call list and of spend
// can read their column's partial index, which holds only the rows where the column is not empty, on a
// generic plan, which cannot see the filter's value. The store runs on one connection that plans every
// statement generically and avoids seq scans, over a calls table with no other index but its primary key, so
// a filter reads its index only when its SQL proves the column is not empty.
func TestFiltersReadPartialIndexes(t *testing.T) {
	ctx := context.Background()
	u, err := url.Parse(testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", "1")
	q.Set("plan_cache_mode", "force_generic_plan")
	q.Set("enable_seqscan", "off")
	u.RawQuery = q.Encode()
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)

	keep := []string{"calls_project_run", "calls_experiment", "calls_job", "calls_project_tenant_time"}
	rows, _ := st.Pool().Query(ctx, `SELECT indexrelid::regclass::text FROM pg_index WHERE indrelid = 'calls'::regclass AND NOT indisprimary`)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if !slices.Contains(keep, name) {
			if _, err := st.Pool().Exec(ctx, "DROP INDEX "+name); err != nil {
				t.Fatal(err)
			}
		}
	}
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	tagged := spendRow("demo", core.NewID(), 1, at, "support.reply", "support", "fake-a", "ok", 0.001, core.Usage{InputTokens: 1})
	tagged.Run, tagged.Experiment, tagged.JobID, tagged.Tenant = "r1", "x1", "j1", "t1"
	plain := spendRow("demo", core.NewID(), 1, at, "support.reply", "support", "fake-a", "ok", 0.002, core.Usage{InputTokens: 1})
	if n, err := st.InsertCalls(ctx, []core.CallRow{tagged, plain}); err != nil || n != 2 {
		t.Fatalf("insert: %d, %v", n, err)
	}

	// scans is how many times the database has read index name. The one connection flushes its own counts
	// before it answers pg_stat_force_next_flush, so they include every statement before it.
	scans := func(name string) int64 {
		t.Helper()
		var n int64
		if _, err := st.Pool().Exec(ctx, `SELECT pg_stat_force_next_flush()`); err != nil {
			t.Fatal(err)
		}
		if err := st.Pool().QueryRow(ctx, `SELECT idx_scan FROM pg_stat_user_indexes WHERE indexrelname = $1`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	list := func(f core.CallFilter) func() (int64, error) {
		return func() (int64, error) {
			rows, _, err := st.ListCalls(ctx, "demo", f)
			return int64(len(rows)), err
		}
	}
	spend := func(f core.SpendFilter) func() (int64, error) {
		return func() (int64, error) {
			rows, err := st.Spend(ctx, "demo", f)
			if err != nil {
				return 0, err
			}
			_, total := spendSplit(t, rows)
			return total.Calls, nil
		}
	}
	for _, tc := range []struct {
		name, index string
		run         func() (int64, error) // the number of calls the filter keeps
	}{
		{"calls run", "calls_project_run", list(core.CallFilter{Run: "r1"})},
		{"calls experiment", "calls_experiment", list(core.CallFilter{Experiment: "x1"})},
		{"calls job_id", "calls_job", list(core.CallFilter{JobID: "j1"})},
		{"calls tenant", "calls_project_tenant_time", list(core.CallFilter{Tenant: "t1"})},
		{"spend run", "calls_project_run", spend(core.SpendFilter{Run: "r1"})},
		{"spend tenant", "calls_project_tenant_time", spend(core.SpendFilter{Tenant: "t1"})},
	} {
		before := scans(tc.index)
		if n, err := tc.run(); err != nil || n != 1 {
			t.Fatalf("%s: %d calls, %v; want 1", tc.name, n, err)
		}
		if after := scans(tc.index); after == before {
			t.Errorf("%s: %s was not read; the filter cannot use it on a generic plan", tc.name, tc.index)
		}
	}
}
