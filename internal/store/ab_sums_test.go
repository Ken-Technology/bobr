// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// sumsStart is the start of the phase the sums tests read; the phase runs one hour.
var sumsStart = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

// sumsRow is one attempt that counts: a trusted gateway row of experiment draft-concise in the phase, ok,
// 300 ms, at sumsStart plus sec seconds.
func sumsRow(call string, attempt int, variant, unit string, sec float64, cost float64) core.CallRow {
	id := call
	if attempt > 1 {
		id = core.NewID()
	}
	return core.CallRow{ID: id, CallID: call, Attempt: attempt, Project: "demo",
		StartedAt: sumsStart.Add(time.Duration(sec * float64(time.Second))), Operation: "support.draft", Group: "support",
		Variant: variant, Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "a-small", Status: "ok",
		CostUSD: cost, CostSource: core.CostPriceTable, LatencyMS: 300, CacheStatus: core.CacheOff, UnitKey: unit,
		Trusted: true, Source: "gateway", Experiment: "draft-concise"}
}

// sumsMetrics are the metrics the sums tests read.
var sumsMetrics = []core.MetricPair{
	{Name: "cost_per_call", Num: core.UnitColCost, Den: core.UnitColCalls},
	{Name: "ttft_ms", Num: core.UnitColTTFTMS, Den: core.UnitColTTFTCalls},
	{Name: "latency_ms", Num: core.UnitColLatencyMS, Den: core.UnitColCalls},
	{Name: "fallback_rate", Num: core.UnitColFallbackCalls, Den: core.UnitColCalls},
	{Name: "error_rate", Num: core.UnitColErrorCalls, Den: core.UnitColCalls},
	{Name: "calls_per_unit", Num: core.UnitColCalls, Den: core.UnitColOne},
	{Name: "cache_read_share", Num: core.UnitColCacheReadTokens, Den: core.UnitColPromptTokens},
}

func sumsQuery(unit core.UnitKind) core.SumsQuery {
	return core.SumsQuery{Experiment: "draft-concise", Unit: unit, Since: sumsStart, Until: sumsStart.Add(time.Hour),
		Window: 7 * 24 * time.Hour, Now: sumsStart.Add(time.Hour), Metrics: sumsMetrics}
}

func insertRows(t *testing.T, st *store.PG, rows ...core.CallRow) {
	t.Helper()
	if n, err := st.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert %d rows: %d, %v", len(rows), n, err)
	}
}

func armSums(t *testing.T, st *store.PG, q core.SumsQuery) map[string]core.ArmSums {
	t.Helper()
	arms, err := st.ArmSums(context.Background(), "demo", q)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]core.ArmSums{}
	for i, a := range arms {
		if i > 0 && arms[i-1].Variant >= a.Variant {
			t.Fatalf("arms not sorted by variant: %+v", arms)
		}
		out[a.Variant] = a
	}
	return out
}

// wantSums checks one metric's sums of one arm to a relative 1e-12.
func wantSums(t *testing.T, arm core.ArmSums, metric string, want core.MetricSums) {
	t.Helper()
	got := arm.Metrics[metric]
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-12*math.Max(math.Abs(b), 1e-300) }
	if got.N != want.N || !near(got.SumX, want.SumX) || !near(got.SumY, want.SumY) || !near(got.SumXX, want.SumXX) ||
		!near(got.SumYY, want.SumYY) || !near(got.SumXY, want.SumXY) {
		t.Errorf("%s %s sums = %+v, want %+v", arm.Variant, metric, got, want)
	}
}

// sumsBase is three units per arm. In default: unit a1 one call of 0.004; unit a2 two calls, the first with two
// attempts (error then ok, 0.001 and 0.002) and one of 0.005 with 470 prompt tokens, 300 of them cache reads;
// unit a3 one streamed call of 0.006 with ttft 120. In concise: b1, b2 and b3 one call each, b3's an error with
// 50 prompt tokens, 10 of them cache reads.
func sumsBase() []core.CallRow {
	callB := core.NewID()
	b1 := sumsRow(callB, 1, "default", "a2", 2, 0.001)
	b1.Status, b1.LatencyMS = "error", 200
	b2 := sumsRow(callB, 2, "default", "a2", 2.5, 0.002) // the call runs 2.0 s to 2.8 s: 800 ms
	d := sumsRow(core.NewID(), 1, "default", "a3", 4, 0.006)
	d.Stream, d.TTFTMS, d.LatencyMS = true, 120, 400
	c := sumsRow(core.NewID(), 1, "default", "a2", 3, 0.005)
	c.LatencyMS = 100
	c.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 300, CacheWriteTokens: 50, CacheWriteLongTokens: 20}
	g := sumsRow(core.NewID(), 1, "concise", "b3", 7, 0.0003)
	g.Status = "error"
	g.Usage = core.Usage{InputTokens: 40, CacheReadTokens: 10}
	return []core.CallRow{
		sumsRow(core.NewID(), 1, "default", "a1", 1, 0.004), b1, b2, c, d,
		sumsRow(core.NewID(), 1, "concise", "b1", 5, 0.0005), sumsRow(core.NewID(), 1, "concise", "b2", 6, 0.0007), g,
	}
}

// TestArmSumsRows: the per-call and per-unit aggregates match sums worked out by hand.
func TestArmSumsRows(t *testing.T) {
	st := testdb.Store(t)
	insertRows(t, st, sumsBase()...)
	arms := armSums(t, st, sumsQuery(core.UnitUnit))
	if len(arms) != 2 {
		t.Fatalf("arms %+v, want default and concise", arms)
	}
	def, con := arms["default"], arms["concise"]
	if def.Units != 3 || def.Calls != 4 || math.Abs(def.SpendUSD-0.018) > 1e-12 || def.Crossovers != 0 || def.NoUnitCalls != 0 {
		t.Errorf("default = %+v, want 3 units, 4 calls (the two attempts are one call), spend 0.018", def)
	}
	if con.Units != 3 || con.Calls != 3 || math.Abs(con.SpendUSD-0.0015) > 1e-12 {
		t.Errorf("concise = %+v, want 3 units, 3 calls, spend 0.0015", con)
	}

	// Per unit in default: a1 (1 call, 0.004), a2 (2 calls, 0.003 + 0.005), a3 (1 call, 0.006).
	wantSums(t, def, "cost_per_call", core.MetricSums{N: 3, SumX: 0.018, SumY: 4, SumXX: 0.004*0.004 + 0.008*0.008 + 0.006*0.006,
		SumYY: 1 + 4 + 1, SumXY: 0.004 + 0.016 + 0.006})
	wantSums(t, def, "ttft_ms", core.MetricSums{N: 3, SumX: 120, SumY: 1, SumXX: 14400, SumYY: 1, SumXY: 120})
	// Latency per unit: a1 300; a2 800 (2.0 s to 2.5 s + 300 ms) + 100; a3 400.
	wantSums(t, def, "latency_ms", core.MetricSums{N: 3, SumX: 300 + 900 + 400, SumY: 4, SumXX: 300*300 + 900*900 + 400*400,
		SumYY: 6, SumXY: 300 + 1800 + 400})
	wantSums(t, def, "fallback_rate", core.MetricSums{N: 3, SumX: 1, SumY: 4, SumXX: 1, SumYY: 6, SumXY: 2})
	wantSums(t, def, "error_rate", core.MetricSums{N: 3, SumX: 0, SumY: 4, SumXX: 0, SumYY: 6, SumXY: 0})
	wantSums(t, def, "calls_per_unit", core.MetricSums{N: 3, SumX: 4, SumY: 3, SumXX: 6, SumYY: 3, SumXY: 4})
	wantSums(t, con, "cost_per_call", core.MetricSums{N: 3, SumX: 0.0015, SumY: 3,
		SumXX: 0.0005*0.0005 + 0.0007*0.0007 + 0.0003*0.0003, SumYY: 3, SumXY: 0.0015})
	wantSums(t, con, "error_rate", core.MetricSums{N: 3, SumX: 1, SumY: 3, SumXX: 1, SumYY: 3, SumXY: 1})
	wantSums(t, con, "ttft_ms", core.MetricSums{N: 3})
	// Prompt tokens per unit: a2 300 read of 470 in default, b3 10 of 50 in concise.
	wantSums(t, def, "cache_read_share", core.MetricSums{N: 3, SumX: 300, SumY: 470, SumXX: 90000, SumYY: 220900, SumXY: 141000})
	wantSums(t, con, "cache_read_share", core.MetricSums{N: 3, SumX: 10, SumY: 50, SumXX: 100, SumYY: 2500, SumXY: 500})
}

// TestArmSumsCacheReadShare: cache_read_share's denominator is every prompt token, input, cache read and both
// cache writes, over a call's attempts, so it is a share: 900 read of 1,000 is 0.9, not 900 over the 100 input
// tokens. core.Usage counts input tokens without the cache.
func TestArmSumsCacheReadShare(t *testing.T) {
	st := testdb.Store(t)
	a := sumsRow(core.NewID(), 1, "default", "a1", 1, 0.001)
	a.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 900}
	// concise: one call of two attempts: 50 input and 250 cache write, then 100 input, 450 read and 150 long write.
	call := core.NewID()
	b1 := sumsRow(call, 1, "concise", "b1", 2, 0.001)
	b1.Status, b1.Usage = "error", core.Usage{InputTokens: 50, CacheWriteTokens: 250}
	b2 := sumsRow(call, 2, "concise", "b1", 3, 0.001)
	b2.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 450, CacheWriteLongTokens: 150}
	insertRows(t, st, a, b1, b2)

	arms := armSums(t, st, sumsQuery(core.UnitUnit))
	def, con := arms["default"].Metrics["cache_read_share"], arms["concise"].Metrics["cache_read_share"]
	if def.SumX/def.SumY != 0.9 || con.SumX/con.SumY != 0.45 {
		t.Errorf("cache_read_share default %v, concise %v; want 0.9 and 0.45", def.SumX/def.SumY, con.SumX/con.SumY)
	}
	wantSums(t, arms["default"], "cache_read_share", core.MetricSums{N: 1, SumX: 900, SumY: 1000, SumXX: 810000,
		SumYY: 1e6, SumXY: 900000})
	wantSums(t, arms["concise"], "cache_read_share", core.MetricSums{N: 1, SumX: 450, SumY: 1000, SumXX: 202500,
		SumYY: 1e6, SumXY: 450000})
}

// TestArmSumsExcludes: untrusted, ingested, eval, playground, run-tagged and named-variant rows, rows of another
// experiment and rows outside the phase change no sum.
func TestArmSumsExcludes(t *testing.T) {
	st := testdb.Store(t)
	insertRows(t, st, sumsBase()...)
	before := armSums(t, st, sumsQuery(core.UnitUnit))

	excluded := func(change func(r *core.CallRow)) core.CallRow {
		r := sumsRow(core.NewID(), 1, "concise", "b9", 30, 0.5)
		change(&r)
		return r
	}
	insertRows(t, st,
		excluded(func(r *core.CallRow) { r.Trusted = false }),
		excluded(func(r *core.CallRow) { r.Source, r.Trusted = "ingest", false }),
		excluded(func(r *core.CallRow) { r.Source = "ingest" }),
		excluded(func(r *core.CallRow) { r.Source = "eval" }),
		excluded(func(r *core.CallRow) { r.Source = "playground" }),
		excluded(func(r *core.CallRow) { r.Run = "r1" }),
		excluded(func(r *core.CallRow) { r.VariantForced = true }),
		excluded(func(r *core.CallRow) { r.Experiment = "other-test" }),
		excluded(func(r *core.CallRow) { r.Experiment = "" }),
		excluded(func(r *core.CallRow) { r.StartedAt = sumsStart.Add(-time.Millisecond) }),
		excluded(func(r *core.CallRow) { r.StartedAt = sumsStart.Add(time.Hour) }),
	)
	if after := armSums(t, st, sumsQuery(core.UnitUnit)); !reflect.DeepEqual(after, before) {
		t.Errorf("rows that do not count changed the sums:\nbefore %+v\nafter  %+v", before, after)
	}
}

// TestArmSumsUnits: a unit counts in the arm of its first call, a call with no unit key is a unit of its own,
// and the experiment's unit picks the key.
func TestArmSumsUnits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	s1a := sumsRow(core.NewID(), 1, "default", "s1", 1, 0.004)
	s1b := sumsRow(core.NewID(), 1, "concise", "s1", 2, 0.001) // s1 crosses into concise
	s2 := sumsRow(core.NewID(), 1, "concise", "s2", 3, 0.001)
	n1 := sumsRow(core.NewID(), 1, "concise", "", 4, 0.001)
	n2 := sumsRow(core.NewID(), 1, "concise", "", 5, 0.001)
	s1a.Tenant, s1b.Tenant, s2.Tenant, n1.Tenant, n2.Tenant = "ta", "ta", "ta", "tb", "tb"
	insertRows(t, st, s1a, s1b, s2, n1, n2)

	arms := armSums(t, st, sumsQuery(core.UnitUnit))
	def, con := arms["default"], arms["concise"]
	if def.Units != 1 || def.Crossovers != 1 || def.Calls != 1 {
		t.Errorf("default = %+v, want s1 counted once, as a crossover", def)
	}
	// concise: s2 and the two calls with no unit key; s1 counts in default.
	if con.Units != 3 || con.Crossovers != 0 || con.Calls != 4 || con.NoUnitCalls != 2 {
		t.Errorf("concise = %+v, want 3 units, 4 calls, 2 with no unit key", con)
	}
	if got := con.Metrics["calls_per_unit"]; got.N != 4 || got.SumX != 4 {
		t.Errorf("concise per-unit lines = %+v, want 4 (s1, s2 and each keyless call)", got)
	}

	// By tenant: ta first calls default and crosses into concise; tb is concise only.
	arms = armSums(t, st, sumsQuery(core.UnitTenant))
	if def, con := arms["default"], arms["concise"]; def.Units != 1 || def.Crossovers != 1 || con.Units != 1 || con.NoUnitCalls != 0 {
		t.Errorf("by tenant: default %+v, concise %+v; want ta in default as a crossover, tb in concise", def, con)
	}

	// By call: each call is a unit, and none lacks a key.
	arms = armSums(t, st, sumsQuery(core.UnitCall))
	if def, con := arms["default"], arms["concise"]; def.Units != 1 || con.Units != 4 || def.Crossovers+con.Crossovers != 0 ||
		def.NoUnitCalls+con.NoUnitCalls != 0 {
		t.Errorf("by call: default %+v, concise %+v; want 1 and 4 units, no crossovers, no keyless calls", def, con)
	}

	// An unknown column or unit answers invalid before any query: a cancelled context would fail a query.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	q := sumsQuery(core.UnitUnit)
	q.Metrics = []core.MetricPair{{Name: "bad", Num: "cost; DROP TABLE calls", Den: core.UnitColCalls}}
	if _, err := st.ArmSums(cancelled, "demo", q); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit column: %v, want invalid", err)
	}
	q = sumsQuery("household")
	if _, err := st.ArmSums(cancelled, "demo", q); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit: %v, want invalid", err)
	}
}
