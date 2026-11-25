// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// demoModels are the demo's models by arm.
var demoModels = map[string]string{"default": "ab-big", "concise": "ab-small"}

// callsEach writes one call for each unit u<from> to u<to>, as calls does, each on its arm's model. each, when
// not nil, answers the call's rows from row i of arm: its attempts, oldest first. It returns the latest start.
func (d demo) callsEach(from, to, def, concise int, at time.Time, each func(i int, arm string, r core.CallRow) []core.CallRow) time.Time {
	d.t.Helper()
	vs := []core.Variant{{Name: "default", Weight: def}, {Name: "concise", Weight: concise}}
	var rows []core.CallRow
	last := at
	for i := from; i <= to; i++ {
		unit := fmt.Sprintf("u%04d", i)
		arm := registry.PickVariant("draft-concise", vs, unit).Name
		r := row(arm, unit, at.Add(time.Duration(i)*time.Microsecond))
		r.Model = demoModels[arm]
		attempts := []core.CallRow{r}
		if each != nil {
			attempts = each(i, arm, r)
		}
		for _, a := range attempts {
			if a.StartedAt.After(last) {
				last = a.StartedAt
			}
		}
		rows = append(rows, attempts...)
	}
	if n, err := d.srv.Store.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		d.t.Fatalf("insert %d rows: %d, %v", len(rows), n, err)
	}
	return last
}

// fellBack is call r as two attempts: a failed one on the same model, then r 1 µs later as attempt 2.
func fellBack(r core.CallRow) []core.CallRow {
	failed := r
	failed.Status, failed.HTTPStatus, failed.CostUSD, failed.LatencyMS, failed.TTFTMS = "error", 500, 0, 20, 0
	r.ID, r.Attempt, r.StartedAt = core.NewID(), 2, r.StartedAt.Add(time.Microsecond)
	return []core.CallRow{failed, r}
}

func near(got *float64, want, tol float64) bool { return got != nil && math.Abs(*got-want) <= tol }

func TestReportLedgerMetricsDemo(t *testing.T) {
	d, _, last := demoPhase1(t)
	ramp := d.write(d.put(core.KindOperation, "support.draft", operation(50, 50)))
	if !ramp.CreatedAt.After(last) {
		t.Fatalf("the ramp at %s is not after phase 1's last call at %s", ramp.CreatedAt, last)
	}
	d.callsEach(1, 2000, 50, 50, ramp.CreatedAt, nil)

	r := d.report(metrics.Default, 0)
	if r.Phase != 2 {
		t.Fatalf("phase %d, want 2", r.Phase)
	}
	wantUnits(t, r, 1010, 990)

	// 300 ms against 100 ms.
	m := metricOf(t, r, "latency_ms")
	if !near(armOf(t, m, "default").Value, 300, 1e-6) || !near(armOf(t, m, "concise").Value, 100, 1e-6) || len(m.Comparisons) != 1 {
		t.Fatalf("latency_ms = %+v, want 300 and 100", m)
	}
	if c := m.Comparisons[0]; !near(c.Change, -200, 1e-6) || c.High == nil || *c.High >= 0 || c.Verdict != core.VerdictBetter {
		t.Errorf("latency_ms change = %s [%s, %s] %s, want about -200 with an interval below 0, better",
			digits(c.Change, 6), digits(c.Low, 6), digits(c.High, 6), c.Verdict)
	}

	m = metricOf(t, r, "error_rate")
	if v := armOf(t, m, "default").Value; v == nil || *v != 0 {
		t.Errorf("error_rate default = %s, want 0", digits(v, 3))
	}
	if v := armOf(t, m, "concise").Value; v == nil || *v != 0 {
		t.Errorf("error_rate concise = %s, want 0", digits(v, 3))
	}
	if len(r.Guardrails) != 1 || r.Guardrails[0].Metric != "error_rate" || r.Guardrails[0].Broken || r.Guardrails[0].Bound == nil {
		t.Errorf("guardrails = %+v, want error_rate on concise, with a bound, not broken", r.Guardrails)
	}

	// Each arm's model, and concise's extra cost per day: its change in cost per call times its 990 calls,
	// over a phase shorter than an hour, which counts as one hour.
	if def, con := r.Arms[0], r.Arms[1]; !reflect.DeepEqual(def.Models, map[string]int64{"ab-big": 1010}) ||
		!reflect.DeepEqual(con.Models, map[string]int64{"ab-small": 990}) {
		t.Errorf("models = %v and %v, want ab-big for default and ab-small for concise", def.Models, con.Models)
	}
	if r.Arms[0].ExtraCostPerDayUSD != nil {
		t.Errorf("the control's extra cost per day = %v, want none", *r.Arms[0].ExtraCostPerDayUSD)
	}
	change := metricOf(t, r, "cost_per_call").Comparisons[0].Change
	extra := r.Arms[1].ExtraCostPerDayUSD
	if extra == nil || *extra >= 0 || math.Abs(*extra-*change*990*24) > 1e-9*math.Abs(*extra) {
		t.Errorf("concise extra cost per day = %s, want %v (negative)", digits(extra, 6), *change*990*24)
	}
	b, _ := json.Marshal(r.Arms)
	t.Logf("phase 2 arms: %s", b)
}

// wantNoExtraCost checks that no arm of r has an extra cost per day.
func wantNoExtraCost(t *testing.T, r *core.Report, why string) {
	t.Helper()
	for _, a := range r.Arms {
		if a.ExtraCostPerDayUSD != nil {
			t.Errorf("phase %d, %s: %s extra cost per day = %v, want none", r.Phase, why, a.Variant, *a.ExtraCostPerDayUSD)
		}
	}
}

// TestReportExtraCostPerDayNone: no arm has an extra cost per day when cost_per_call is not registered, or when
// the report has no control, even one whose control still has calls and a cost per call.
func TestReportExtraCostPerDayNone(t *testing.T) {
	d := newDemo(t, demoDraft)
	start := d.start(demoDraft, 50, 50)
	last := d.calls(1, 40, 50, 50, start.CreatedAt, nil)
	if r := d.report(metrics.Default, 0); len(r.Arms) != 2 || r.Arms[1].ExtraCostPerDayUSD == nil {
		t.Fatalf("phase 1 arms = %+v, want concise with an extra cost per day", r.Arms)
	}
	set := &ab.MetricSet{}
	set.Register(metrics.Call("error_rate", core.BetterLower, core.UnitColErrorCalls, core.UnitColCalls))
	wantNoExtraCost(t, d.report(set, 0), "without cost_per_call")

	// Phase 2: the control ramped to 0, so the report has no control. First it has no calls, then a few leak in,
	// which give it a cost per call.
	ramp := d.write(d.put(core.KindOperation, "support.draft", operation(0, 100)))
	if !ramp.CreatedAt.After(last) {
		t.Fatalf("the ramp at %s is not after phase 1's last call at %s", ramp.CreatedAt, last)
	}
	last = d.calls(1, 30, 0, 100, ramp.CreatedAt, nil)
	r := d.report(metrics.Default, 0)
	if r.Phase != 2 || !r.NoControl {
		t.Fatalf("phase %d: no_control %v, want phase 2 with no control", r.Phase, r.NoControl)
	}
	wantNoExtraCost(t, r, "a control with no units")

	d.calls(41, 80, 50, 50, last, func(arm string) bool { return arm == "default" })
	r = d.report(metrics.Default, 0)
	if !r.NoControl || len(r.Arms) != 2 || r.Arms[0].Variant != "default" || r.Arms[0].Units == 0 ||
		armOf(t, metricOf(t, r, "cost_per_call"), "default").Value == nil {
		t.Fatalf("phase %d: no_control %v, arms %+v; want a control with units and a cost per call, and no control",
			r.Phase, r.NoControl, r.Arms)
	}
	wantNoExtraCost(t, r, "a control ramped to 0 that still has calls")
}

// TestReportErrorRateBreaksGuardrail: one concise call in four fails, with no other vendor to fall back to.
func TestReportErrorRateBreaksGuardrail(t *testing.T) {
	d := newDemo(t, demoDraft)
	start := d.start(demoDraft, 50, 50)
	failed := 0
	d.callsEach(1, 2000, 50, 50, start.CreatedAt, func(i int, arm string, r core.CallRow) []core.CallRow {
		if arm == "concise" && i%4 == 0 {
			r.Status, r.HTTPStatus, r.CostUSD = "error", 500, 0
			failed++
		}
		return []core.CallRow{r}
	})
	r := d.report(metrics.Default, 0)
	wantUnits(t, r, 1010, 990)

	m := metricOf(t, r, "error_rate")
	rate := armOf(t, m, "concise").Value
	if !near(rate, float64(failed)/990, 1e-12) || *rate < 0.20 || *rate > 0.30 {
		t.Errorf("concise error_rate = %s, want %d of 990, between 0.20 and 0.30", digits(rate, 4), failed)
	}
	if v := armOf(t, m, "default").Value; v == nil || *v != 0 {
		t.Errorf("default error_rate = %s, want 0", digits(v, 3))
	}
	if len(r.Guardrails) != 1 {
		t.Fatalf("guardrails = %+v, want error_rate on concise", r.Guardrails)
	}
	g := r.Guardrails[0]
	if g.Metric != "error_rate" || g.Variant != "concise" || g.Bound == nil || *g.Bound <= 0.02 || !g.Broken {
		t.Errorf("guardrail = %+v (bound %s), want its bound above 0.02 and broken", g, digits(g.Bound, 4))
	}
	if r.Verdict.Status != core.StatusGuardrail || !r.Verdict.Decided {
		t.Errorf("verdict = %+v, want guardrail", r.Verdict)
	}
	// A failed call costs nothing here, so concise's cost per answer is above its cost per call.
	perCall, perOK := metricOf(t, r, "cost_per_call"), metricOf(t, r, "cost_per_ok_call")
	if a, b := armOf(t, perCall, "concise").Value, armOf(t, perOK, "concise").Value; a == nil || b == nil || *b <= *a {
		t.Errorf("concise cost_per_ok_call %s, cost_per_call %s: want the first above", digits(b, 6), digits(a, 6))
	}
	t.Logf("concise error_rate %s (%d of 990 failed), guardrail change %s, bound %s, broken %v, verdict %s",
		digits(rate, 5), failed, digits(g.Change, 5), digits(g.Bound, 5), g.Broken, r.Verdict.Status)
}

// TestReportFallbackAndTTFT: calls with two attempts count in fallback_rate, streamed ok calls give ttft_ms, and
// a phase with no streamed call shows ttft_ms with no value and no interval.
func TestReportFallbackAndTTFT(t *testing.T) {
	d := newDemo(t, demoDraft)
	start := d.start(demoDraft, 50, 50)
	last := d.callsEach(1, 400, 50, 50, start.CreatedAt, nil) // phase 1: nothing streamed
	ramp := d.write(d.put(core.KindOperation, "support.draft", operation(40, 60)))
	if !ramp.CreatedAt.After(last) {
		t.Fatalf("the ramp at %s is not after phase 1's last call at %s", ramp.CreatedAt, last)
	}

	// Phase 2: every call streamed. ttft 80 to 99 ms in default, 40 to 49 in concise; one default call in 10 and
	// one concise call in 5 answered on a second attempt.
	calls, fallbacks, ttft := map[string]float64{}, map[string]float64{}, map[string]float64{}
	d.callsEach(1, 400, 40, 60, ramp.CreatedAt, func(i int, arm string, r core.CallRow) []core.CallRow {
		r.Stream, r.TTFTMS = true, int64(80+i%20)
		every := 10
		if arm == "concise" {
			r.TTFTMS, every = int64(40+i%10), 5
		}
		calls[arm]++
		ttft[arm] += float64(r.TTFTMS)
		if i%every == 0 {
			fallbacks[arm]++
			return fellBack(r)
		}
		return []core.CallRow{r}
	})

	r := d.report(metrics.Default, 2)
	if r.Phase != 2 {
		t.Fatalf("phase %d, want 2", r.Phase)
	}
	fb, tt, er := metricOf(t, r, "fallback_rate"), metricOf(t, r, "ttft_ms"), metricOf(t, r, "error_rate")
	for _, arm := range []string{"default", "concise"} {
		if v := armOf(t, fb, arm).Value; !near(v, fallbacks[arm]/calls[arm], 1e-12) || *v == 0 {
			t.Errorf("%s fallback_rate = %s, want %v of %v", arm, digits(v, 5), fallbacks[arm], calls[arm])
		}
		if a := armOf(t, tt, arm); !near(a.Value, ttft[arm]/calls[arm], 1e-9) || a.Low == nil || a.High == nil {
			t.Errorf("%s ttft_ms = %+v (value %s), want %v with an interval", arm, a, digits(a.Value, 5), ttft[arm]/calls[arm])
		}
		if v := armOf(t, er, arm).Value; v == nil || *v != 0 {
			t.Errorf("%s error_rate = %s, want 0: the second attempt answered", arm, digits(v, 3))
		}
	}
	if len(fb.Comparisons) != 1 || fb.Comparisons[0].Change == nil || len(tt.Comparisons) != 1 || tt.Comparisons[0].Change == nil ||
		tt.Comparisons[0].Verdict != core.VerdictBetter {
		t.Errorf("phase 2 comparisons: fallback_rate %+v, ttft_ms %+v; want both, ttft better", fb.Comparisons, tt.Comparisons)
	}

	// Phase 1 had no streamed call: no value and no interval, never a zero-width one.
	p1 := d.report(metrics.Default, 1)
	for _, name := range []string{"ttft_ms", "ttft_p95"} {
		m := metricOf(t, p1, name)
		for _, a := range m.Arms {
			if a.Value != nil || a.Low != nil || a.High != nil {
				t.Errorf("phase 1 %s %s = %+v, want no value and no interval", name, a.Variant, a)
			}
		}
		if len(m.Comparisons) != 1 || m.Comparisons[0].Change != nil || m.Comparisons[0].Low != nil || m.Comparisons[0].High != nil ||
			m.Comparisons[0].Verdict != core.VerdictUndecided {
			t.Errorf("phase 1 %s comparisons = %+v, want one with no change, undecided", name, m.Comparisons)
		}
	}
	if m := metricOf(t, p1, "fallback_rate"); armOf(t, m, "concise").Value == nil || *armOf(t, m, "concise").Value != 0 {
		t.Errorf("phase 1 fallback_rate = %+v, want 0", m.Arms)
	}
}

// percentileSpec watches latency_p95, which the report already shows, and an outcome.
const percentileSpec = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},` +
	`"guardrails":[{"metric":"error_rate","max_worse":0.02}],"metrics":["latency_p95","outcome:reply"]}`

// nearestRank is the smallest of vs whose share of them reaches p percent.
func nearestRank(vs []float64, p int) float64 {
	s := slices.Sorted(slices.Values(vs))
	k := max(1, (p*len(s)+99)/100)
	return s[k-1]
}

func TestReportPercentiles(t *testing.T) {
	d := newDemo(t, percentileSpec)
	start := d.start(percentileSpec, 50, 50)
	lat, ttft := map[string][]float64{}, map[string][]float64{}
	d.callsEach(1, 600, 50, 50, start.CreatedAt, func(i int, arm string, r core.CallRow) []core.CallRow {
		r.LatencyMS = int64(250 + i*37%100)
		if arm == "concise" {
			r.LatencyMS = int64(80 + i*13%40)
		}
		r.Stream, r.TTFTMS = true, r.LatencyMS/4
		lat[arm] = append(lat[arm], float64(r.LatencyMS))
		ttft[arm] = append(ttft[arm], float64(r.TTFTMS))
		return []core.CallRow{r}
	})

	r := d.report(metrics.Default, 0)
	var names []string
	for _, m := range r.Metrics {
		names = append(names, m.Metric)
	}
	i := slices.Index(names, "calls_per_unit")
	if i < 0 || !slices.Equal(names[i+1:], []string{"latency_p50", "latency_p95", "ttft_p95", "outcome:reply"}) {
		t.Fatalf("metrics %v: want the three percentiles once each, right after the call metrics, then the outcome", names)
	}

	want := map[string]map[string]float64{
		"latency_p50": {"default": nearestRank(lat["default"], 50), "concise": nearestRank(lat["concise"], 50)},
		"latency_p95": {"default": nearestRank(lat["default"], 95), "concise": nearestRank(lat["concise"], 95)},
		"ttft_p95":    {"default": nearestRank(ttft["default"], 95), "concise": nearestRank(ttft["concise"], 95)},
	}
	var pcts []core.MetricResult
	for _, name := range []string{"latency_p50", "latency_p95", "ttft_p95"} {
		m := metricOf(t, r, name)
		pcts = append(pcts, m)
		if m.Role != core.MetricDescriptive || m.Better != core.BetterLower || len(m.Arms) != 2 || m.Note != "" {
			t.Errorf("%s = %+v, want descriptive, lower, two arms", name, m)
			continue
		}
		for _, a := range m.Arms {
			if a.Value == nil || *a.Value != want[name][a.Variant] || a.N != int64(len(lat[a.Variant])) || a.Low == nil || a.High == nil ||
				*a.Low > *a.Value || *a.High < *a.Value {
				t.Errorf("%s %s = %+v (value %s), want %v over %d units with an interval around it",
					name, a.Variant, a, digits(a.Value, 6), want[name][a.Variant], len(lat[a.Variant]))
			}
		}
		if len(m.Comparisons) != 1 {
			t.Errorf("%s comparisons = %+v, want concise", name, m.Comparisons)
			continue
		}
		c := m.Comparisons[0]
		if c.Variant != "concise" || !near(c.Change, want[name]["concise"]-want[name]["default"], 0) || c.Low != nil || c.High != nil ||
			c.Relative != nil || c.Verdict != core.VerdictUndecided {
			t.Errorf("%s comparison = %+v (change %s), want the difference of the point values, no interval, undecided",
				name, c, digits(c.Change, 6))
		}
		t.Logf("%s: default %s [%s, %s], concise %s [%s, %s], change %s", name, digits(m.Arms[0].Value, 5), digits(m.Arms[0].Low, 5),
			digits(m.Arms[0].High, 5), digits(m.Arms[1].Value, 5), digits(m.Arms[1].Low, 5), digits(m.Arms[1].High, 5), digits(c.Change, 5))
	}
	// A percentile never decides: the only guardrail is error_rate, and the verdict comes from cost_per_call.
	if len(r.Guardrails) != 1 || r.Guardrails[0].Metric != "error_rate" || r.Verdict.Status != core.StatusBetter {
		t.Errorf("guardrails %+v, verdict %+v", r.Guardrails, r.Verdict)
	}

	// The bootstrap is seeded by the experiment and phase: a second report gives the same intervals.
	again := d.report(metrics.Default, 0)
	for _, m := range pcts {
		if got := metricOf(t, again, m.Metric); !reflect.DeepEqual(got, m) {
			t.Errorf("%s differs between two reports:\n%+v\n%+v", m.Metric, m, got)
		}
	}

	// With only cost_per_call registered, the guardrail's error_rate is not built yet, and the percentiles still
	// follow the call metric names.
	set := &ab.MetricSet{}
	set.Register(metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls))
	names = nil
	for _, m := range d.report(set, 0).Metrics {
		names = append(names, m.Metric+"/"+m.Note)
	}
	if want := []string{"cost_per_call/", "error_rate/not built yet", "latency_p50/", "latency_p95/", "ttft_p95/",
		"outcome:reply/not built yet"}; !slices.Equal(names, want) {
		t.Errorf("with cost_per_call alone: %v, want %v", names, want)
	}
}
