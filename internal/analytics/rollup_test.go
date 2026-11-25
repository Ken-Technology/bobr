// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestHistBucket(t *testing.T) {
	for _, c := range []struct {
		v    float64
		want int
	}{{0, 0}, {1, 0}, {1.25, 1}, {1.26, 2}, {1e7, 63}, {-5, 0}} {
		if got := histBucketOf(c.v); got != c.want {
			t.Errorf("histBucketOf(%v) = %d, want %d", c.v, got, c.want)
		}
	}
	for _, c := range []struct {
		ms   int64
		want int
	}{{0, 0}, {1, 0}, {2, 4}, {10_000_000, 63}} {
		if got := histBucket(c.ms); got != c.want {
			t.Errorf("histBucket(%d) = %d, want %d", c.ms, got, c.want)
		}
	}
	// Bucket b holds (1.25^(b-1), 1.25^b], and its value is within 12% of every value in it.
	for ms := int64(2); ms < 200_000; ms = ms*11/10 + 1 {
		b := histBucket(ms)
		if lo, hi := math.Pow(1.25, float64(b-1)), math.Pow(1.25, float64(b)); float64(ms) <= lo || float64(ms) > hi {
			t.Errorf("%d ms is in bucket %d, which holds (%v, %v]", ms, b, lo, hi)
		}
		if v := histValue(b); math.Abs(v-float64(ms))/float64(ms) > 0.12 {
			t.Errorf("%d ms reads %v from bucket %d: off by more than 12%%", ms, v, b)
		}
	}
	if histValue(0) != 1 || histValue(63) != math.Pow(1.25, 62) {
		t.Errorf("bucket values: %v %v", histValue(0), histValue(63))
	}
}

func TestHistPercentile(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	values := make([]int64, 10_000)
	h := make([]int64, histBuckets)
	for i := range values {
		values[i] = 1 + rng.Int64N(60_000)
		h[histBucket(values[i])]++
	}
	slices.Sort(values)
	for _, p := range []float64{0.5, 0.95, 0.99} {
		exact := float64(values[int(math.Ceil(p*float64(len(values))))-1])
		got, ok := histPercentile(h, p)
		if !ok || math.Abs(got-exact)/exact > 0.12 {
			t.Errorf("p%v: %v (%v), exact %v: off by more than 12%%", p*100, got, ok, exact)
		}
	}
	if _, ok := histPercentile(make([]int64, histBuckets), 0.5); ok {
		t.Error("an empty histogram has a percentile")
	}
	// The first bucket whose running count reaches p times the total.
	h = make([]int64, histBuckets)
	h[3], h[10] = 19, 1
	if got, _ := histPercentile(h, 0.95); got != histValue(3) {
		t.Errorf("19 of 20 in bucket 3: p95 %v, want %v", got, histValue(3))
	}
	if got, _ := histPercentile(h, 0.99); got != histValue(10) {
		t.Errorf("19 of 20 in bucket 3: p99 %v, want %v", got, histValue(10))
	}
}

func TestHistogramCounts(t *testing.T) {
	h := HistogramCounts([]int32{0, 3, 3, 63, 70, -1})
	if len(h) != 64 || h[0] != 2 || h[3] != 2 || h[63] != 2 {
		t.Fatalf("counts %v", h)
	}
}

// The SQL of a bucket is the Go rule's, and each measure the rollup reads has a formula that sums its rows.
func TestRollupSQL(t *testing.T) {
	if got := histBucketSQL("ms"); got != "LEAST(63, GREATEST(0, CEIL(LN(GREATEST(ms, 1)::float8) / LN(1.25::float8))))::int" {
		t.Errorf("bucket SQL %s", got)
	}
	for m, sql := range rollupSQL {
		if !strings.Contains(sql, "sum(r.") {
			t.Errorf("%s does not sum the rollup rows: %s", m, sql)
		}
	}
	if got := realias(unpricedSQL, "x"); strings.Contains(got, "r.") || !strings.Contains(got, "x.cost_source") {
		t.Errorf("realias: %s", got)
	}
	if n := strings.Count(RefreshSQL(), "sum(x."); n != len(rollupCounts) {
		t.Errorf("RefreshSQL sums %d columns, want %d", n, len(rollupCounts))
	}
	if len(RollupColumns) != 2+len(rollupDims)+1+len(rollupCounts)+2 {
		t.Errorf("RollupColumns: %v", RollupColumns)
	}
}

// TestRollupNoJIT: a query that reads the rollup turns JIT compiling off once, before its first statement, which
// Postgres would otherwise compile for seconds; a raw query leaves the setting alone.
func TestRollupNoJIT(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 30, 0, 0, time.UTC)
	q := core.QuerySpec{Measures: []string{"attempts", "cost_usd"}, By: []string{"operation"},
		Since: time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC), Until: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
	for _, c := range []struct {
		raw    bool
		source string
		first  bool
	}{{false, SourceRollup, true}, {true, SourceRaw, false}} {
		q.Raw = c.raw
		var sql []string
		run := func(ctx context.Context, s string, args []any) ([][]any, error) {
			sql = append(sql, s)
			switch {
			case s == rollupNoJIT:
				return [][]any{{""}}, nil
			case strings.Contains(s, "GROUP BY"):
				return nil, nil
			}
			return [][]any{{0.0, 0.0}}, nil
		}
		res, err := Run(context.Background(), "demo", q, now, run)
		if err != nil {
			t.Fatal(err)
		}
		if res.Source != c.source {
			t.Fatalf("raw %v: source %s, want %s", c.raw, res.Source, c.source)
		}
		if got := slices.Index(sql, rollupNoJIT); (got == 0) != c.first || slices.Contains(sql[1:], rollupNoJIT) {
			t.Fatalf("raw %v: the JIT setting at statement %d of %d, want first %v and once", c.raw, got, len(sql), c.first)
		}
	}
}
