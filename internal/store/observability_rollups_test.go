// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// rollupHour is the start of the hour five hours before now. The rollup tests' rows lie in it and the hours after
// it, which are whole past hours, so a query over them reads the rollup.
func rollupHour() time.Time { return time.Now().UTC().Truncate(time.Hour).Add(-5 * time.Hour) }

// rollupBucket is the histogram bucket of ms, as the rollup computes it.
func rollupBucket(ms int64) int {
	if ms <= 1 {
		return 0
	}
	return min(63, int(math.Ceil(math.Log(float64(ms))/math.Log(1.25))))
}

// rollupDirty lists the dirty hours of project, oldest first, in RFC 3339.
func rollupDirty(t *testing.T, st *store.PG, project string) []string {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT hour FROM calls_hourly_dirty WHERE project = $1 ORDER BY hour`, project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h time.Time
		if err := rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		out = append(out, h.UTC().Format(time.RFC3339))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// rollupRefresh calls RefreshRollups until it answers 0 hours and returns how many it recomputed.
func rollupRefresh(t *testing.T, st *store.PG) int {
	t.Helper()
	total := 0
	for range 20 {
		n, err := st.RefreshRollups(context.Background(), 50)
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if n == 0 {
			return total
		}
		total += n
	}
	t.Fatal("the refresh never ran out of dirty hours")
	return total
}

func TestMarkRollupsDirty(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	since, until := day.Add(10*time.Hour+20*time.Minute), day.Add(13*time.Hour)
	want := []string{"2026-11-20T10:00:00Z", "2026-11-20T11:00:00Z", "2026-11-20T12:00:00Z"}
	for range 2 { // marking again adds nothing
		if err := st.MarkRollupsDirty(ctx, "demo", since, until); err != nil {
			t.Fatal(err)
		}
		if got := rollupDirty(t, st, "demo"); !reflect.DeepEqual(got, want) {
			t.Fatalf("dirty %v, want %v", got, want)
		}
	}
	if got := rollupDirty(t, st, "other"); len(got) != 0 {
		t.Fatalf("another project's hours: %v", got)
	}
	for _, c := range []struct {
		since, until time.Time
		msg          string
	}{
		{until, since, "since must be before until"},
		{since, since, "since must be before until"},
		{since, since.Add(401 * 24 * time.Hour), "a rebuild covers at most 400 days"},
		{since, since.Add(400*24*time.Hour + time.Second), "a rebuild covers at most 400 days"},
	} {
		err := st.MarkRollupsDirty(ctx, "x", c.since, c.until)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.msg {
			t.Errorf("%v to %v: %v, want ErrInvalid %q", c.since, c.until, err, c.msg)
		}
	}
	// Exactly 400 days is taken: 9,600 hours.
	if err := st.MarkRollupsDirty(ctx, "x", day, day.Add(400*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := len(rollupDirty(t, st, "x")); got != 9600 {
		t.Fatalf("400 days marked %d hours, want 9600", got)
	}
}

func TestRefreshRollupsCounts(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h1 := rollupHour()
	h2 := h1.Add(time.Hour)
	at := func(h time.Time, m int) time.Time { return h.Add(time.Duration(m) * time.Minute) }
	fb := core.NewID()

	ok1 := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, at(h1, 1))
	ok1.Run = "r1"
	failed := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "error", 0.000002, 50, at(h1, 2))
	fb1 := cleanAttempt(fb, 1, "support.reply", "fake-a", "error", 0.000003, 80, at(h1, 3))
	fb2 := cleanAttempt(fb, 2, "support.reply", "fake-b", "ok", 0.000004, 300, at(h1, 4))
	length := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000005, 400, at(h1, 5))
	length.FinishReason = "length"
	unpriced := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0, 600, at(h2, 1))
	unpriced.CostSource, unpriced.Usage = core.CostNone, core.Usage{InputTokens: 7}
	drift := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.002, 700, at(h2, 2))
	vendorCost := 0.001
	drift.Usage.VendorCostUSD = &vendorCost
	streamed := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000006, 500, at(h2, 3))
	streamed.Stream, streamed.TTFTMS = true, 120
	queryInsert(t, st, ok1, failed, fb1, fb2, length, unpriced, drift, streamed)

	if got, want := rollupDirty(t, st, ledgerProject), []string{h1.Format(time.RFC3339), h2.Format(time.RFC3339)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the insert marked %v, want %v", got, want)
	}
	if n, err := st.RefreshRollups(ctx, 10); err != nil || n != 2 {
		t.Fatalf("refresh: %d %v, want 2", n, err)
	}
	if n, err := st.RefreshRollups(ctx, 10); err != nil || n != 0 {
		t.Fatalf("second refresh: %d %v, want 0", n, err)
	}
	if got := rollupDirty(t, st, ledgerProject); len(got) != 0 {
		t.Fatalf("still dirty: %v", got)
	}

	rows, err := st.Pool().Query(ctx, `SELECT hour, sum(attempts), sum(ok_attempts), sum(cost_usd)::text, sum(wasted_cost_usd)::text,
		sum(input_tokens), sum(length_stops), sum(unpriced_rows), sum(unpriced_calls), sum(drift_cost_usd)::text,
		sum(drift_vendor_cost_usd)::text, sum(first_attempts), sum(last_ok), sum(last_failed), sum(fell_back_calls),
		count(*) FILTER (WHERE tagged), count(*) FILTER (WHERE tier = 1 AND vendor = 'fake-b')
		FROM calls_hourly WHERE project = $1 GROUP BY hour ORDER BY hour`, ledgerProject)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var hour time.Time
		var cost, wasted, driftCost, driftVendor string
		var n [12]int64
		if err := rows.Scan(&hour, &n[0], &n[1], &cost, &wasted, &n[2], &n[3], &n[4], &n[5], &driftCost, &driftVendor,
			&n[6], &n[7], &n[8], &n[9], &n[10], &n[11]); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s attempts %d ok %d cost %s wasted %s input %d length %d unpriced %d/%d drift %s/%s "+
			"first %d last %d/%d fell_back %d tagged %d tier1 %d", hour.UTC().Format("15:04"), n[0], n[1], cost, wasted, n[2], n[3],
			n[4], n[5], driftCost, driftVendor, n[6], n[7], n[8], n[9], n[10], n[11]))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		h1.Format("15:04") + " attempts 5 ok 3 cost 0.000015000 wasted 0.000005000 input 0 length 1 unpriced 0/0 drift 0.000000000/0.000000000 " +
			"first 4 last 3/1 fell_back 1 tagged 1 tier1 1",
		h2.Format("15:04") + " attempts 3 ok 3 cost 0.002006000 wasted 0.000000000 input 7 length 0 unpriced 1/1 drift 0.002000000/0.001000000 " +
			"first 3 last 3/0 fell_back 0 tagged 0 tier1 0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rollup sums:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The histograms: latency over the ok rows, ttft over the ok streamed ones.
	hists := map[string][2][64]int64{}
	rows, err = st.Pool().Query(ctx, `SELECT hour, latency_hist, ttft_hist FROM calls_hourly WHERE project = $1`, ledgerProject)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var hour time.Time
		var lat, ttft []int64
		if err := rows.Scan(&hour, &lat, &ttft); err != nil {
			t.Fatal(err)
		}
		if len(lat) != 64 || len(ttft) != 64 {
			t.Fatalf("histograms of %d and %d buckets", len(lat), len(ttft))
		}
		h := hists[hour.UTC().Format("15:04")]
		for i := range 64 {
			h[0][i] += lat[i]
			h[1][i] += ttft[i]
		}
		hists[hour.UTC().Format("15:04")] = h
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantHist := func(latencies, ttfts []int64) [2][64]int64 {
		var h [2][64]int64
		for _, ms := range latencies {
			h[0][rollupBucket(ms)]++
		}
		for _, ms := range ttfts {
			h[1][rollupBucket(ms)]++
		}
		return h
	}
	if got, want := hists[h1.Format("15:04")], wantHist([]int64{100, 300, 400}, nil); got != want {
		t.Errorf("%s histograms %v, want %v", h1.Format("15:04"), got, want)
	}
	if got, want := hists[h2.Format("15:04")], wantHist([]int64{600, 700, 500}, []int64{120}); got != want {
		t.Errorf("%s histograms %v, want %v", h2.Format("15:04"), got, want)
	}
}

// rollupData inserts the ledger of the rollup tests: perHour calls in each of hours whole past hours from h, with
// fallbacks, failures, unpriced and drifting rows, length stops, streamed rows and token usage, all from a fixed seed.
// Every attempt of a call lies in one hour.
func rollupData(t *testing.T, st *store.PG, h time.Time, hours, perHour int) {
	rng := rand.New(rand.NewPCG(3, 3))
	ops := []string{"support.reply", "support.summary"}
	var rows []core.CallRow
	for i := range perHour * hours {
		at := h.Add(time.Duration(rng.IntN(hours))*time.Hour + time.Duration(rng.Int64N(3590))*time.Second)
		op := ops[i%2]
		latency := logUniform(rng, 300, 3000)
		cost := float64(1+rng.Int64N(5000)) / 1e9
		id := core.NewID()
		if i%9 == 0 { // falls back: fake-a fails, fake-b answers a second later in the same hour
			a1 := cleanAttempt(id, 1, op, "fake-a", "error", float64(rng.Int64N(50))/1e9, 50+rng.Int64N(100), at)
			if i%18 == 0 { // both attempts unpriced, under different vendors: still one unpriced call
				a1.CostSource, a1.Usage, a1.CostUSD = core.CostNone, core.Usage{Units: 1}, 0
			}
			rows = append(rows, a1)
			r := cleanAttempt(id, 2, op, "fake-b", "ok", cost, latency, at.Add(time.Second))
			if i%18 == 0 {
				r.CostSource, r.Usage, r.CostUSD = core.CostNone, core.Usage{OutputTokens: 3}, 0
			}
			rows = append(rows, r)
			continue
		}
		vendor := "fake-a"
		if rng.IntN(3) == 0 {
			vendor = "fake-b"
		}
		status := "ok"
		if rng.IntN(12) == 0 {
			status = "error"
		}
		r := cleanAttempt(id, 1, op, vendor, status, cost, latency, at)
		r.Usage = core.Usage{InputTokens: 10 + rng.Int64N(900), CacheReadTokens: rng.Int64N(200), CacheWriteTokens: rng.Int64N(30),
			CacheWriteLongTokens: rng.Int64N(10), ReasoningTokens: rng.Int64N(40), OutputTokens: 5 + rng.Int64N(300), Units: float64(rng.IntN(3))}
		switch {
		case status == "ok" && rng.IntN(2) == 0:
			r.Stream, r.TTFTMS = true, logUniform(rng, 40, 280)
		case status == "ok" && rng.IntN(8) == 0:
			r.FinishReason = "length"
		}
		switch rng.IntN(10) {
		case 0:
			r.CostSource, r.CostUSD = core.CostNone, 0
		case 1:
			vc := cost * float64(1+rng.IntN(3)) / 2
			r.Usage.VendorCostUSD = &vc
		case 2:
			r.Run = "r1"
		}
		rows = append(rows, r)
	}
	queryInsert(t, st, rows...)
	// A new database has no statistics until autovacuum runs, and the raw calls grain's joins plan badly without them.
	if _, err := st.Pool().Exec(context.Background(), `ANALYZE calls`); err != nil {
		t.Fatal(err)
	}
}

// logUniform is a whole number of milliseconds from lo to hi, spread evenly on a log scale: as dense near each
// percentile, relative to its value, as anywhere else.
func logUniform(rng *rand.Rand, lo, hi float64) int64 {
	return int64(math.Exp(math.Log(lo) + rng.Float64()*(math.Log(hi)-math.Log(lo))))
}

// rollupCompare runs q from the rollup and raw, and compares their rows by keys and their totals: exactly, but for
// the percentiles, which must be within 12%. It returns the rollup answer.
func rollupCompare(t *testing.T, st *store.PG, q core.QuerySpec, source string) *core.QueryResult {
	t.Helper()
	roll := queryRun(t, st, q)
	q.Raw = true
	raw := queryRun(t, st, q)
	percentile := slices.ContainsFunc(q.Measures, func(m string) bool { return strings.HasSuffix(m, "_ms") })
	if roll.Source != source || raw.Source != "raw" || roll.Approximate != percentile || raw.Approximate {
		t.Fatalf("%v by %v: source %s approximate %v (raw: %s %v), want %s %v", q.Measures, q.By, roll.Source, roll.Approximate,
			raw.Source, raw.Approximate, source, percentile)
	}
	byKey := func(res *core.QueryResult) map[string][]*float64 {
		out := map[string][]*float64{"TOTAL": res.Totals.Values}
		for _, r := range res.Rows {
			out[strings.Join(r.Keys, "|")] = r.Values
		}
		return out
	}
	rk, wk := byKey(roll), byKey(raw)
	if len(rk) != len(wk) {
		t.Fatalf("%v by %v: rollup rows %v, raw rows %v", q.Measures, q.By, rk, wk)
	}
	for key, want := range wk {
		got, ok := rk[key]
		if !ok {
			t.Errorf("%v by %v: the rollup has no row %q", q.Measures, q.By, key)
			continue
		}
		for i, m := range q.Measures {
			g, w := *got[i], *want[i]
			if strings.HasSuffix(m, "_ms") {
				if w == 0 && g != 0 || w != 0 && math.Abs(g-w)/w > 0.12 {
					t.Errorf("%s of %q: rollup %v, raw %v: off by more than 12%%", m, key, g, w)
				}
				continue
			}
			if g != w {
				t.Errorf("%s of %q: rollup %.12f, raw %.12f", m, key, g, w)
			}
		}
	}
	return roll
}

// TestRollupMatchesRaw: over whole past hours, each measure the rollup holds answers from the rollup what the raw
// read answers: sums, counts and ratios exactly, percentiles within 12%.
func TestRollupMatchesRaw(t *testing.T) {
	st := testdb.Store(t)
	h := rollupHour()
	// Enough rows that neighbouring latencies lie within 0.2% of each other: a raw percentile interpolates between
	// two of them and the histogram takes the bucket of one, so a wide gap across a bucket's lower edge would add to
	// the bucket's own 11.8%.
	rollupData(t, st, h, 2, 4000)
	if n := rollupRefresh(t, st); n != 2 {
		t.Fatalf("refreshed %d hours, want 2", n)
	}
	// A dirty hour left behind would read raw: the test reads the rollup rows themselves.
	if got := rollupDirty(t, st, ledgerProject); len(got) != 0 {
		t.Fatalf("still dirty: %v", got)
	}
	window := func(q core.QuerySpec) core.QuerySpec {
		q.Since, q.Until = h, h.Add(2*time.Hour)
		return q
	}
	attempts := []string{"attempts", "errors", "cost_usd", "wasted_cost_usd", "input_tokens", "cache_read_tokens",
		"cache_write_tokens", "cache_write_long_tokens", "reasoning_tokens", "output_tokens", "units", "cache_share",
		"latency_p50_ms", "latency_p95_ms", "latency_p99_ms", "ttft_p50_ms", "ttft_p95_ms", "truncated_share", "price_drift"}
	calls := []string{"calls", "failed_calls", "error_rate", "fallback_rate"}
	for _, by := range [][]string{nil, {"operation"}, {"vendor"}, {"operation", "status"}} {
		for _, m := range attempts {
			rollupCompare(t, st, window(core.QuerySpec{Grain: core.GrainAttempts, Measures: []string{m}, By: by}), "rollup")
		}
		for _, m := range calls {
			rollupCompare(t, st, window(core.QuerySpec{Grain: core.GrainCalls, Measures: []string{m}, By: by}), "rollup")
		}
	}
	// The measures that count whole calls read the rollup by the keys all of a call's attempts share.
	for _, by := range [][]string{nil, {"operation"}} {
		for _, m := range []string{"calls", "unpriced_calls"} {
			rollupCompare(t, st, window(core.QuerySpec{Grain: core.GrainAttempts, Measures: []string{m}, By: by}), "rollup")
		}
		for _, m := range []string{"cost_usd", "cost_per_call_usd"} {
			rollupCompare(t, st, window(core.QuerySpec{Grain: core.GrainCalls, Measures: []string{m}, By: by}), "rollup")
		}
	}
	// Filters, a series, two measures, limit 1 with its _other row, and compare.
	for _, q := range []core.QuerySpec{
		{Measures: []string{"cost_usd", "attempts"}, By: []string{"vendor"}, Where: "status:ok tagged:false"},
		{Measures: []string{"errors", "latency_p95_ms"}, By: []string{"operation"}, Interval: "hour"},
		{Measures: []string{"cost_usd", "latency_p50_ms"}, Interval: "day", Where: "-vendor:fake-b"},
		{Measures: []string{"attempts", "latency_p95_ms"}, By: []string{"vendor", "operation"}, Limit: 1},
		{Grain: core.GrainCalls, Measures: []string{"calls", "error_rate"}, By: []string{"vendor"}, Where: "tier:<1"},
	} {
		rollupCompare(t, st, window(q), "rollup")
	}
	q := window(core.QuerySpec{Measures: []string{"attempts", "cost_usd"}, By: []string{"operation"}, Compare: "previous"})
	q.Since = q.Since.Add(time.Hour)
	if res := rollupCompare(t, st, q, "rollup"); len(res.Rows) == 0 || res.Rows[0].Previous == nil {
		t.Fatalf("compare: %+v", res.Rows)
	}
	for i, r := range queryRun(t, st, q).Rows {
		raw := q
		raw.Raw = true
		if want := queryRun(t, st, raw).Rows[i]; !reflect.DeepEqual(r.Previous, want.Previous) || !reflect.DeepEqual(r.Keys, want.Keys) {
			t.Errorf("compare row %d: %v %v, raw %v %v", i, r.Keys, queryVals(r.Previous), want.Keys, queryVals(want.Previous))
		}
	}
}

// TestRollupMixed: a window that starts or ends inside an hour reads its edges raw and the rest from the rollup.
func TestRollupMixed(t *testing.T) {
	st := testdb.Store(t)
	h := rollupHour()
	rollupData(t, st, h, 3, 100)
	rollupRefresh(t, st)
	for _, w := range [][2]time.Time{
		{h.Add(20 * time.Minute), h.Add(3 * time.Hour)},
		{h, h.Add(2*time.Hour + 40*time.Minute)},
		{h.Add(20 * time.Minute), time.Now()}, // up to now: the current hour reads raw
	} {
		for _, by := range [][]string{nil, {"operation"}} {
			q := core.QuerySpec{Measures: []string{"calls", "cost_usd"}, By: by, Since: w[0], Until: w[1]}
			rollupCompare(t, st, q, "mixed")
		}
	}
}

// TestRefreshLateAttempt: an attempt that lands after its call's earlier hour was recomputed marks that hour again,
// so the failed first attempt stops counting as the call's last.
func TestRefreshLateAttempt(t *testing.T) {
	st := testdb.Store(t)
	h1 := rollupHour()
	h2 := h1.Add(time.Hour)
	id := core.NewID()
	queryInsert(t, st, cleanAttempt(id, 1, "support.reply", "fake-a", "error", 0.000001, 100, h1.Add(59*time.Minute)))
	if n := rollupRefresh(t, st); n != 1 {
		t.Fatalf("refreshed %d hours, want 1", n)
	}
	q := core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"failed_calls", "calls"}, Since: h1, Until: h2.Add(time.Hour)}
	if res := queryRun(t, st, q); res.Source != "rollup" || queryVals(res.Totals.Values) != "1.000000000 1.000000000" {
		t.Fatalf("before the late attempt: %s %s", res.Source, queryVals(res.Totals.Values))
	}
	queryInsert(t, st, cleanAttempt(id, 2, "support.reply", "fake-b", "ok", 0.000002, 100, h2.Add(time.Minute)))
	// h2, then h1 again, which h2's refresh marked.
	if n := rollupRefresh(t, st); n != 2 {
		t.Fatalf("refreshed %d hours, want 2", n)
	}
	res := rollupCompare(t, st, q, "rollup")
	if queryVals(res.Totals.Values) != "0.000000000 1.000000000" {
		t.Fatalf("after the late attempt: %s, want 0 failed of 1 call", queryVals(res.Totals.Values))
	}
}

// TestRollupDirtyHourReadsRaw: an hour marked for recomputing reads its ledger rows until the job recomputes it, so a
// query never answers from stale rollup rows.
func TestRollupDirtyHourReadsRaw(t *testing.T) {
	st := testdb.Store(t)
	h := rollupHour()
	queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, h.Add(time.Minute)))
	rollupRefresh(t, st)
	q := core.QuerySpec{Measures: []string{"attempts", "cost_usd"}, Since: h, Until: h.Add(time.Hour)}
	queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000002, 100, h.Add(2*time.Minute)))
	if res := rollupCompare(t, st, q, "rollup"); queryVals(res.Totals.Values) != "2.000000000 0.000003000" {
		t.Fatalf("a dirty hour: %s, want both rows", queryVals(res.Totals.Values))
	}
	rollupRefresh(t, st)
	if res := rollupCompare(t, st, q, "rollup"); queryVals(res.Totals.Values) != "2.000000000 0.000003000" {
		t.Fatalf("recomputed: %s, want both rows", queryVals(res.Totals.Values))
	}
}

// TestRefreshRollupsTimeout: an hour's refresh past its statement timeout (60 seconds; shortened here) fails, and the
// hour stays dirty for the next round.
func TestRefreshRollupsTimeout(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h := rollupHour()
	queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, h.Add(time.Minute)))
	defer store.SetRefreshTimeout(200 * time.Millisecond)()

	lock, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(ctx, `LOCK TABLE calls_hourly IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	n, err := st.RefreshRollups(ctx, 10)
	if err == nil || !strings.Contains(err.Error(), "statement timeout") || n != 0 {
		t.Fatalf("refresh behind a lock: %d %v, want the statement timeout", n, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("the refresh waited %v", d)
	}
	_ = lock.Rollback(ctx)
	if got := rollupDirty(t, st, ledgerProject); !reflect.DeepEqual(got, []string{h.Format(time.RFC3339)}) {
		t.Fatalf("dirty after the timeout: %v", got)
	}
	if n := rollupRefresh(t, st); n != 1 {
		t.Fatalf("refreshed %d hours, want 1", n)
	}
}

// TestRollupQueryNoJIT: the statements of a query that reads the rollup run without JIT, which Postgres would spend
// seconds on, since it costs the read by the whole ledger; a raw query keeps the server's setting.
func TestRollupQueryNoJIT(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h := rollupHour()
	queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, h.Add(time.Minute)))
	rollupRefresh(t, st)
	var server string
	if err := st.Pool().QueryRow(ctx, `SHOW jit`).Scan(&server); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		raw         bool
		source, jit string
	}{{false, "rollup", "off"}, {true, "raw", server}} {
		run, done := store.QueryRunner(ctx, st)
		q := core.QuerySpec{Measures: []string{"attempts", "latency_p95_ms"}, By: []string{"operation"}, Since: h,
			Until: h.Add(time.Hour), Raw: c.raw}
		res, err := analytics.Run(ctx, ledgerProject, q, time.Now().UTC(), run)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := run(ctx, `SHOW jit`, nil)
		done()
		if err != nil {
			t.Fatal(err)
		}
		if res.Source != c.source || len(rows) != 1 || rows[0][0] != c.jit {
			t.Fatalf("raw %v: source %s, jit %v, want %s and jit %s", c.raw, res.Source, rows, c.source, c.jit)
		}
	}
}

// rollupOpenInsert begins a transaction that inserts a copy of the ledger row id as a new call at at, and leaves it
// open: its trigger has run, so it holds the lock of at's hour until the test commits or rolls it back.
func rollupOpenInsert(t *testing.T, st *store.PG, id string, at time.Time) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	newID := core.NewID()
	if _, err := tx.Exec(ctx, `INSERT INTO calls SELECT (jsonb_populate_record(NULL::calls, to_jsonb(c) ||
		jsonb_build_object('id', $2::uuid, 'call_id', $2::uuid, 'attempt', 1, 'external_id', NULL, 'started_at', $3::timestamptz))).*
		FROM calls c WHERE c.id = $1`, id, newID, at); err != nil {
		t.Fatal(err)
	}
	return tx
}

// TestRefreshWaitsForOpenInsert: an insert into an hour already marked dirty marks nothing more. While it is still
// open, a refresh cannot see its row, so it leaves the hour dirty instead of recomputing it without the row and
// losing it; once the insert commits, the next refresh counts it.
func TestRefreshWaitsForOpenInsert(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h := rollupHour()
	first := cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, h.Add(time.Minute))
	queryInsert(t, st, first)
	open := rollupOpenInsert(t, st, first.ID, h.Add(2*time.Minute))

	if n, err := st.RefreshRollups(ctx, 10); err != nil || n != 0 {
		t.Fatalf("refresh beside the open insert: %d %v, want 0", n, err)
	}
	if got := rollupDirty(t, st, ledgerProject); !reflect.DeepEqual(got, []string{h.Format(time.RFC3339)}) {
		t.Fatalf("dirty beside the open insert: %v", got)
	}
	if err := open.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := rollupRefresh(t, st); n != 1 {
		t.Fatalf("refreshed %d hours, want 1", n)
	}
	q := core.QuerySpec{Measures: []string{"attempts", "cost_usd"}, Since: h, Until: h.Add(time.Hour)}
	if res := rollupCompare(t, st, q, "rollup"); queryVals(res.Totals.Values) != "2.000000000 0.000002000" {
		t.Fatalf("after the commit: %s, want both rows", queryVals(res.Totals.Values))
	}
}

// TestRefreshLeavesHourOfOpenEarlierHour: an hour whose refresh must mark an earlier hour dirty, while an insert into
// that earlier hour is open, stays dirty and the refresh returns at once: the insert may be waiting for this hour's
// lock, so waiting for its mark could deadlock.
func TestRefreshLeavesHourOfOpenEarlierHour(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h1 := rollupHour()
	h2 := h1.Add(time.Hour)
	id := core.NewID()
	first := cleanAttempt(id, 1, "support.reply", "fake-a", "error", 0.000001, 100, h1.Add(59*time.Minute))
	queryInsert(t, st, first, cleanAttempt(id, 2, "support.reply", "fake-b", "ok", 0.000002, 100, h2.Add(time.Minute)))
	rollupRefresh(t, st)
	if err := st.MarkRollupsDirty(ctx, ledgerProject, h2, h2.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	open := rollupOpenInsert(t, st, first.ID, h1.Add(time.Minute))

	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if n, err := st.RefreshRollups(rctx, 10); err != nil || n != 0 {
		t.Fatalf("refresh beside the open insert into the earlier hour: %d %v, want 0", n, err)
	}
	if got := rollupDirty(t, st, ledgerProject); !reflect.DeepEqual(got, []string{h2.Format(time.RFC3339)}) {
		t.Fatalf("dirty beside the open insert: %v", got)
	}
	if err := open.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := rollupRefresh(t, st); n != 3 { // h1 (the insert), h2, then h1 again, which h2 marked
		t.Fatalf("refreshed %d hours, want 3", n)
	}
	q := core.QuerySpec{Grain: core.GrainCalls, Measures: []string{"calls", "failed_calls"}, Since: h1, Until: h2.Add(time.Hour)}
	// The inserted copy is a call of one failed attempt; the first call answered on its second attempt.
	if res := rollupCompare(t, st, q, "rollup"); queryVals(res.Totals.Values) != "2.000000000 1.000000000" {
		t.Fatalf("after the commit: %s, want 2 calls, 1 failed", queryVals(res.Totals.Values))
	}
}

// TestRefreshRollupsGoesOn: an hour whose refresh fails stays dirty, and the refresh goes on with the next hour
// and returns the first error, so one hour that always fails never stops the others.
func TestRefreshRollupsGoesOn(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h1 := rollupHour()
	h2 := h1.Add(time.Hour)
	queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, h1.Add(time.Minute)))
	rollupRefresh(t, st)
	queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000002, 100, h1.Add(2*time.Minute)),
		cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000003, 100, h2.Add(time.Minute)))
	defer store.SetRefreshTimeout(200 * time.Millisecond)()

	// h1's rollup rows are locked, so its refresh runs past its statement timeout.
	lock, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	if _, err := lock.Exec(ctx, `SELECT 1 FROM calls_hourly WHERE project = $1 AND hour = $2 FOR UPDATE`, ledgerProject, h1); err != nil {
		t.Fatal(err)
	}
	n, err := st.RefreshRollups(ctx, 10)
	if err == nil || !strings.Contains(err.Error(), "statement timeout") || n != 1 {
		t.Fatalf("refresh with h1 locked: %d %v, want 1 and the statement timeout", n, err)
	}
	if got := rollupDirty(t, st, ledgerProject); !reflect.DeepEqual(got, []string{h1.Format(time.RFC3339)}) {
		t.Fatalf("dirty after the refresh: %v, want h1 only", got)
	}
	_ = lock.Rollback(ctx)
	if n := rollupRefresh(t, st); n != 1 {
		t.Fatalf("refreshed %d hours, want 1", n)
	}
}

// TestRefreshRollupsLimit: one call recomputes at most limit hours, the oldest first, and leaves the rest dirty.
func TestRefreshRollupsLimit(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h := rollupHour()
	for i := range 3 {
		at := h.Add(time.Duration(i)*time.Hour + time.Minute)
		queryInsert(t, st, cleanAttempt(core.NewID(), 1, "support.reply", "fake-a", "ok", 0.000001, 100, at))
	}
	if n, err := st.RefreshRollups(ctx, 2); err != nil || n != 2 {
		t.Fatalf("refresh with limit 2: %d %v, want 2", n, err)
	}
	if got, want := rollupDirty(t, st, ledgerProject), []string{h.Add(2 * time.Hour).Format(time.RFC3339)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dirty after the refresh: %v, want %v", got, want)
	}
}

// rollupPlans runs q as the store does, after the settings set, and returns the EXPLAIN of each of its statements,
// joined, and its source.
func rollupPlans(t *testing.T, st *store.PG, q core.QuerySpec, set ...string) (string, string) {
	t.Helper()
	ctx := context.Background()
	run, done := store.QueryRunner(ctx, st)
	defer done()
	for _, s := range set {
		if _, err := run(ctx, "SET LOCAL "+s, nil); err != nil {
			t.Fatal(err)
		}
	}
	var plans []string
	explain := func(ctx context.Context, sql string, args []any) ([][]any, error) {
		if !strings.Contains(sql, "set_config") {
			rows, err := run(ctx, "EXPLAIN "+sql, args)
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				plans = append(plans, fmt.Sprint(r[0]))
			}
		}
		return run(ctx, sql, args)
	}
	res, err := analytics.Run(ctx, ledgerProject, q, time.Now().UTC(), explain)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(plans, "\n"), res.Source
}

// TestRollupReadDirtyHoursByIndex: the rollup read finds the ledger rows of the dirty hours with an index range
// scan per hour, never a scan of the project's whole ledger, even while the statistics of calls_hourly_dirty still
// count hours it no longer holds (the state a drain leaves until the table is next analyzed). Read as a join, each
// dirty hour is costed at a ninth of the ledger, so a ledger too big for the cache was scanned whole.
func TestRollupReadDirtyHoursByIndex(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	h := time.Now().UTC().Truncate(time.Hour).Add(-50 * time.Hour)
	rollupData(t, st, h, 48, 200)
	rollupRefresh(t, st)
	if err := st.MarkRollupsDirty(ctx, ledgerProject, h, h.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`ANALYZE calls_hourly_dirty`, `DELETE FROM calls_hourly_dirty`} {
		if _, err := st.Pool().Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []core.QuerySpec{
		{Measures: []string{"attempts", "cost_usd", "latency_p95_ms"}, By: []string{"operation"}},
		{Grain: core.GrainCalls, Measures: []string{"calls", "error_rate"}},
	} {
		q.Since, q.Until = h, h.Add(48*time.Hour)
		// The test's ledger is small: a small effective_cache_size makes the planner cost it as one of millions of rows.
		plan, source := rollupPlans(t, st, q, "effective_cache_size = '64kB'")
		if source != "rollup" {
			t.Fatalf("%v: source %s, want rollup", q.Measures, source)
		}
		if strings.Contains(plan, "Seq Scan on calls ") {
			t.Errorf("%v: the plan scans the whole ledger:\n%s", q.Measures, plan)
		}
	}
}

// TestRefreshRollupsAnalyzesDirty: a refresh that drains the dirty hours analyzes calls_hourly_dirty when its
// statistics still count more than a batch of hours, so the planner stops costing reads by the hours just emptied.
//
// Autovacuum is off on the table here: on a busy server the drain takes seconds, and an autovacuum or
// autoanalyze of the table in the middle of it counts the hours left then. With a batch or fewer left, the drain's
// own check finds the statistics fresh enough and rightly skips its ANALYZE, and the count stays above 0. Only this
// test's own ANALYZE and the drain's then write the statistics.
func TestRefreshRollupsAnalyzesDirty(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	if _, err := st.Pool().Exec(ctx, `ALTER TABLE calls_hourly_dirty SET (autovacuum_enabled = false)`); err != nil {
		t.Fatal(err)
	}
	h := rollupHour()
	if err := st.MarkRollupsDirty(ctx, ledgerProject, h.Add(-3*24*time.Hour), h); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `ANALYZE calls_hourly_dirty`); err != nil {
		t.Fatal(err)
	}
	if n := rollupRefresh(t, st); n != 72 {
		t.Fatalf("refreshed %d hours, want 72", n)
	}
	var tuples float64
	if err := st.Pool().QueryRow(ctx, `SELECT reltuples FROM pg_class WHERE oid = 'calls_hourly_dirty'::regclass`).Scan(&tuples); err != nil {
		t.Fatal(err)
	}
	if tuples != 0 {
		t.Fatalf("the statistics count %v dirty hours after the drain, want 0", tuples)
	}
}
