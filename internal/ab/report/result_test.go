// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"math"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// resultReport is a report of control ctl whose primary metric, reply_rate (higher is better), has these
// comparisons, with the verdict Decide gives it.
func resultReport(comparisons ...core.Comparison) *core.Report {
	r := &core.Report{Control: "ctl", SplitCheck: core.SplitCheck{Status: core.SplitOK}, Metrics: []core.MetricResult{
		{Metric: "reply_rate", Better: core.BetterHigher, Role: core.MetricDecides, Comparisons: comparisons}}}
	r.Verdict = Decide(r)
	return r
}

// rel is c at alpha with the relative change r and its interval [lo, hi].
func rel(c core.Comparison, alpha, r, lo, hi float64) core.Comparison {
	c.Alpha, c.Relative, c.RelativeLow, c.RelativeHigh = alpha, f(r), f(lo), f(hi)
	return c
}

// redecide sets r's verdict again after a test changed r, and answers r.
func redecide(r *core.Report) *core.Report {
	r.Verdict = Decide(r)
	return r
}

func TestResultSentences(t *testing.T) {
	better := rel(cmpOf("b", core.VerdictBetter, 0.02, 0.005, 0.035), 0.05, 0.041, 0.010, 0.072)
	worse := rel(cmpOf("b", core.VerdictWorse, -0.015, -0.026, -0.004), 0.05, -0.03, -0.052, -0.008)
	equivalent := rel(cmpOf("b", core.VerdictEquivalent, 0.001, -0.01, 0.012), 0.05, 0.002, -0.020, 0.024)
	units := int64(1200)
	undecided := rel(cmpOf("b", core.VerdictUndecided, 0.006, -0.01, 0.022), 0.05, 0.012, -0.020, 0.044)
	undecided.UnitsNeeded = &units
	over := undecided
	over.UnitsNeeded, over.UnitsNeededOver10x = nil, true
	absolute := cmpOf("b", core.VerdictBetter, 0.25, 0.13, 0.37)
	absolute.Alpha = 0.05

	twoArms := resultReport(rel(cmpOf("b", core.VerdictBetter, 0.02, 0.005, 0.035), 0.025, 0.041, 0.010, 0.072),
		rel(cmpOf("c", core.VerdictUndecided, 0.004, -0.01, 0.018), 0.025, 0.008, -0.02, 0.036))
	cheaper := resultReport(equivalent)
	cheaper.Metrics = append(cheaper.Metrics, core.MetricResult{Metric: "cost_per_call", Better: core.BetterLower,
		Role: core.MetricDecides, Comparisons: []core.Comparison{cmpOf("b", core.VerdictBetter, -0.0002, -0.0003, -0.0001)}})
	noWinner := resultReport(equivalent, rel(cmpOf("c", core.VerdictWorse, -0.015, -0.026, -0.004), 0.05, -0.03, -0.052, -0.008))
	fixed := cmpOf("b", core.VerdictUndecided, 0.006, 0, 0)
	fixed.Low, fixed.High, fixed.Relative, fixed.Alpha = nil, nil, f(0.012), 0.05
	fixedReport := resultReport(fixed)
	fixedReport.Metrics[0].Note = "fixed mode reads once, at 5000 units per arm"
	mismatch := resultReport(better)
	mismatch.SplitCheck.Status = core.SplitMismatch
	leak := resultReport(better)
	leak.SplitCheck = core.SplitCheck{Status: core.SplitLeak, LeakUnits: 3}
	guard := resultReport(better)
	guard.Metrics = append(guard.Metrics, core.MetricResult{Metric: "error_rate", Better: core.BetterLower, Role: core.MetricAdvisory})
	guard.Guardrails = []core.GuardrailResult{{Metric: "error_rate", MaxWorse: 0.02, Variant: "b", Change: f(0.25), Low: f(0.13), High: f(0.37), Broken: true}}
	relGuard := resultReport(better)
	relGuard.Guardrails = []core.GuardrailResult{{Metric: "reply_rate", MaxWorse: 0.25, Relative: true, Variant: "b", Change: f(-0.30), Low: f(-0.36), High: f(-0.27), Broken: true}}
	noControl := resultReport(better)
	noControl.NoControl = true
	waiting := resultReport(better)
	waiting.NoControl = true
	waiting.Arms = []core.ArmSummary{{Variant: "ctl", Control: true, Weight: 90}, {Variant: "b", Weight: 10}}
	notBuilt := resultReport()
	notBuilt.Metrics[0] = core.MetricResult{Metric: "error_rate", Better: core.BetterNone, Role: core.MetricAdvisory, Note: "not built yet"}
	advisory := resultReport(better)
	advisory.Metrics[0].Role = core.MetricAdvisory

	for _, c := range []struct {
		name string
		r    *core.Report
		want string
	}{
		{"better", resultReport(better), "b is better than control ctl on reply_rate: +4.1% (95% interval +1.0% to +7.2%)."},
		{"better with another arm", twoArms, "b is better than control ctl on reply_rate: +4.1% (97.5% interval +1.0% to +7.2%). Other arms: c undecided."},
		{"absolute change", resultReport(absolute), "b is better than control ctl on reply_rate: +0.25 (95% interval +0.13 to +0.37)."},
		{"worse", resultReport(worse), "b is worse than control ctl on reply_rate: -3.0% (95% interval -5.2% to -0.8%)."},
		{"equivalent and cheaper", redecide(cheaper), "b is as good as control ctl on reply_rate and cheaper per call: +0.2% (95% interval -2.0% to +2.4%)."},
		{"equivalent, no winner", noWinner, "No arm beats control ctl: b is equivalent on reply_rate but not shown to be cheaper per call. Other arms: c worse."},
		{"undecided", resultReport(undecided), "Undecided: b against control ctl on reply_rate is +1.2% (95% interval -2.0% to +4.4%); it needs about 1,200 units per arm to settle."},
		{"undecided, over 10x", resultReport(over), "Undecided: b against control ctl on reply_rate is +1.2% (95% interval -2.0% to +4.4%); it needs more than 10 times the units it has to settle."},
		{"fixed mode note", redecide(fixedReport), "Undecided: b against control ctl on reply_rate is +1.2%; fixed mode reads once, at 5000 units per arm."},
		{"no value", resultReport(core.Comparison{Variant: "b", Verdict: core.VerdictUndecided, Alpha: 0.05}), "Undecided: b has no value on reply_rate yet."},
		{"no comparison", resultReport(), "Undecided: reply_rate has no comparison with control ctl yet."},
		{"not built", redecide(notBuilt), "Undecided: the primary metric error_rate is not built yet."},
		{"advisory primary", redecide(advisory), "Undecided: the primary metric reply_rate is advisory, so it never decides."},
		{"no metric", redecide(&core.Report{Control: "ctl", SplitCheck: core.SplitCheck{Status: core.SplitOK}}), "Undecided: the report has no metric yet."},
		{"mismatch", redecide(mismatch), "Untrustworthy: the arms did not get the shares of units their weights ask for, so no number on this report counts until the callers are checked."},
		{"leak", redecide(leak), "Untrustworthy: 3 units reached an arm of weight 0, so no number on this report counts until the callers are checked."},
		{"guardrail", redecide(guard), "Guardrail broken: b made error_rate worse than control ctl by more than its guardrail allows: +25.0%, limit +2.0%."},
		{"relative guardrail", redecide(relGuard), "Guardrail broken: b made reply_rate worse than control ctl by more than its guardrail allows: -30.0%, limit -25.0%."},
		{"no control", redecide(noControl), "No result: control ctl has weight 0 in this phase, so no arm is compared with it."},
		{"no control yet", redecide(waiting), "No result yet: control ctl has had no units in this phase."},
	} {
		res := Result(c.r)
		if res.Sentence != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, res.Sentence, c.want)
		}
		if res.Status != c.r.Verdict.Status || res.Winner != c.r.Verdict.Winner || res.Control != "ctl" {
			t.Errorf("%s: status %s, winner %q, control %q; want the verdict's and ctl", c.name, res.Status, res.Winner, res.Control)
		}
	}
}

func TestResultFields(t *testing.T) {
	better := rel(cmpOf("b", core.VerdictBetter, 0.02, 0.005, 0.035), 0.05, 0.041, 0.010, 0.072)
	res := Result(resultReport(better))
	if res.Status != core.StatusBetter || res.Winner != "b" || res.Arm != "b" || res.Metric != "reply_rate" ||
		*res.Change != 0.02 || *res.Low != 0.005 || *res.High != 0.035 || *res.Relative != 0.041 ||
		*res.RelativeLow != 0.010 || *res.RelativeHigh != 0.072 || res.UnitsNeeded != nil {
		t.Errorf("better: %+v, want arm b on reply_rate with its comparison's numbers", res)
	}

	mismatch := resultReport(better)
	mismatch.SplitCheck.Status = core.SplitMismatch
	if res := Result(redecide(mismatch)); res.Arm != "" || res.Metric != "" || res.Change != nil || res.Relative != nil {
		t.Errorf("untrustworthy: %+v, want no arm, metric or number", res)
	}

	guard := resultReport(better)
	guard.Guardrails = []core.GuardrailResult{{Metric: "error_rate", MaxWorse: 0.02, Variant: "b", Change: f(0.25), Low: f(0.13), High: f(0.37), Broken: true}}
	if res := Result(redecide(guard)); res.Arm != "b" || res.Metric != "error_rate" || *res.Change != 0.25 || res.Relative != nil {
		t.Errorf("guardrail: %+v, want arm b on error_rate with its change", res)
	}
}

func TestThousands(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1200: "-1,200", -120: "-120"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestResultArm: the arm the result is about when it is not the first treatment: the winner wherever it stands,
// the first equivalent treatment when no arm wins, and the first broken guardrail in report order. A guardrail on
// a metric the report has no result for keeps its limit positive, as the alerts write it.
func TestResultArm(t *testing.T) {
	undecided := rel(cmpOf("b", core.VerdictUndecided, 0.004, -0.01, 0.018), 0.025, 0.008, -0.02, 0.036)
	better := rel(cmpOf("c", core.VerdictBetter, 0.02, 0.005, 0.035), 0.025, 0.041, 0.010, 0.072)
	worse := rel(cmpOf("b", core.VerdictWorse, -0.015, -0.026, -0.004), 0.05, -0.03, -0.052, -0.008)
	equivalent := rel(cmpOf("c", core.VerdictEquivalent, 0.001, -0.01, 0.012), 0.05, 0.002, -0.020, 0.024)

	guard := resultReport(better, undecided)
	guard.Guardrails = []core.GuardrailResult{
		{Metric: "error_rate", MaxWorse: 0.02, Variant: "b", Change: f(0.01), Broken: false},
		{Metric: "latency_ms", MaxWorse: 25, Variant: "c", Change: f(40), Low: f(31), High: f(49), Broken: true},
		{Metric: "error_rate", MaxWorse: 0.02, Variant: "b", Change: f(0.25), Broken: true},
	}

	for _, c := range []struct {
		name, arm string
		r         *core.Report
		want      string
	}{
		{"winner second", "c", resultReport(undecided, better),
			"c is better than control ctl on reply_rate: +4.1% (97.5% interval +1.0% to +7.2%). Other arms: b undecided."},
		{"equivalent second, no winner", "c", resultReport(worse, equivalent),
			"No arm beats control ctl: c is equivalent on reply_rate but not shown to be cheaper per call. Other arms: b worse."},
		{"first broken guardrail", "c", redecide(guard),
			"Guardrail broken: c made latency_ms worse than control ctl by more than its guardrail allows: +40 ms, limit +25 ms."},
	} {
		res := Result(c.r)
		if res.Sentence != c.want || res.Arm != c.arm {
			t.Errorf("%s: arm %q, sentence\n %q\nwant arm %q,\n %q", c.name, res.Arm, res.Sentence, c.arm, c.want)
		}
	}

	leak := resultReport(better)
	leak.SplitCheck = core.SplitCheck{Status: core.SplitLeak, LeakUnits: 1}
	if got, want := Result(redecide(leak)).Sentence, "Untrustworthy: 1 unit reached an arm of weight 0, so no number on this report counts until the callers are checked."; got != want {
		t.Errorf("one leaked unit: %q, want %q", got, want)
	}
	leak.SplitCheck.LeakUnits = 1200
	if got := Result(redecide(leak)).Sentence; !strings.HasPrefix(got, "Untrustworthy: 1,200 units reached") {
		t.Errorf("1200 leaked units: %q, want 1,200 units", got)
	}
}

// TestResultUndecidedLeadsWithAnUndecidedArm: with three arms, one settled worse and one still undecided, the
// result is undecided, and its sentence leads with the undecided arm and the units it still needs, never with the
// settled one, wherever the settled one stands. The settled arm is named among the others.
func TestResultUndecidedLeadsWithAnUndecidedArm(t *testing.T) {
	units := int64(1200)
	worse := rel(cmpOf("b", core.VerdictWorse, -0.015, -0.026, -0.004), 0.05, -0.03, -0.052, -0.008)
	undecided := rel(cmpOf("c", core.VerdictUndecided, 0.004, -0.01, 0.018), 0.05, 0.008, -0.02, 0.036)
	undecided.UnitsNeeded = &units
	want := "Undecided: c against control ctl on reply_rate is +0.8% (95% interval -2.0% to +3.6%); it needs about 1,200 " +
		"units per arm to settle. Other arms: b worse."
	for _, r := range []*core.Report{resultReport(worse, undecided), resultReport(undecided, worse)} {
		res := Result(r)
		if res.Status != core.StatusUndecided || res.Arm != "c" || res.UnitsNeeded == nil || *res.UnitsNeeded != 1200 ||
			res.Relative == nil || *res.Relative != 0.008 || res.Sentence != want {
			t.Errorf("arms %s, %s: status %s, arm %q, units %v, sentence\n %q\nwant undecided on c with 1,200 units,\n %q",
				r.Metrics[0].Comparisons[0].Variant, r.Metrics[0].Comparisons[1].Variant, res.Status, res.Arm, res.UnitsNeeded, res.Sentence, want)
		}
	}
}

// TestResultUndecidedKeepsTheFirstUndecidedArm: with more than one treatment still undecided, an undecided result
// leads with the first of them, as it did before a settled arm was passed over; a settled arm ahead of them is
// passed over.
func TestResultUndecidedKeepsTheFirstUndecidedArm(t *testing.T) {
	worse := rel(cmpOf("b", core.VerdictWorse, -0.015, -0.026, -0.004), 0.05, -0.03, -0.052, -0.008)
	c := rel(cmpOf("c", core.VerdictUndecided, 0.004, -0.01, 0.018), 0.05, 0.008, -0.02, 0.036)
	d := rel(cmpOf("d", core.VerdictUndecided, 0.006, -0.01, 0.022), 0.05, 0.012, -0.020, 0.044)
	for _, tc := range []struct {
		r   *core.Report
		arm string
	}{{resultReport(c, d), "c"}, {resultReport(d, c), "d"}, {resultReport(worse, d, c), "d"}} {
		if res := Result(tc.r); res.Status != core.StatusUndecided || res.Arm != tc.arm ||
			!strings.HasPrefix(res.Sentence, "Undecided: "+tc.arm+" against control ctl") {
			t.Errorf("arms %v: status %s, arm %q, sentence %q; want undecided on %s", tc.r.Verdict.Arms, res.Status, res.Arm, res.Sentence, tc.arm)
		}
	}
}

// TestIntervalName: the interval is named by the comparison's own level, so three treatments at alpha 0.05 read
// 98.3%; an alpha outside (0, 1) names no level.
func TestIntervalName(t *testing.T) {
	for alpha, want := range map[float64]string{0.05: "95% interval", 0.025: "97.5% interval", 0.05 / 3: "98.3% interval",
		0.1: "90% interval", 0: "interval", 1: "interval"} {
		if got := intervalName(alpha); got != want {
			t.Errorf("intervalName(%v) = %q, want %q", alpha, got, want)
		}
	}
	for v, want := range map[float64]string{0.041: "+4.1%", -0.0001: "+0.0%", -0.03: "-3.0%", 0: "+0.0%"} {
		if got := pct(v); got != want {
			t.Errorf("pct(%v) = %q, want %q", v, got, want)
		}
	}
}

// TestResultInUnits: an absolute change reads in its metric's unit, as the report's tables do.
func TestResultInUnits(t *testing.T) {
	for _, c := range []struct {
		metric string
		v      float64
		want   string
	}{
		{"cost_per_call", 0.0123, "+$0.0123"}, {"cost_per_call", -0.00041, "-$0.00041"}, {"cost_per_call", 0, "$0"},
		{"latency_ms", -60.4, "-60 ms"}, {"ttft_p95", 2240, "+2.2 s"}, {"latency_ms", 0.2, "0 ms"}, {"latency_p95", 12400, "+12 s"},
		{"error_rate", 0.25, "+25.0%"}, {"outcome:resolved", -0.031, "-3.1%"},
		{"output_tokens", 1234.4, "+1,234"}, {"reply_rate", 0.25, "+0.25"}, {"latency_ms", math.NaN(), "-"},
	} {
		if got := inUnit(c.metric)(c.v); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.metric, c.v, got, c.want)
		}
	}
}

func TestChangeWords(t *testing.T) {
	for _, c := range []struct {
		metric   string
		relative bool
		v        float64
		want     string
	}{
		{"error_rate", false, 0.25, "+25.0%"},
		{"cost_per_call", false, -0.0012, "-$0.0012"},
		{"latency_ms", false, 12345.6, "+12 s"},
		{"latency_ms", true, 0.3, "+30.0%"},
		{"quality", false, 0.25, "+0.25"},
	} {
		if got := ChangeWords(c.metric, c.relative)(c.v); got != c.want {
			t.Errorf("ChangeWords(%q, %v)(%v) = %q, want %q", c.metric, c.relative, c.v, got, c.want)
		}
	}
}

// TestResultSentenceInUnit: the sentence writes the primary metric's absolute change and interval in the metric's
// unit, and a relative change stays in percent whatever the metric's unit.
func TestResultSentenceInUnit(t *testing.T) {
	onMetric := func(metric, better string, c core.Comparison) *core.Report {
		r := &core.Report{Control: "ctl", SplitCheck: core.SplitCheck{Status: core.SplitOK}, Metrics: []core.MetricResult{
			{Metric: metric, Better: better, Role: core.MetricDecides, Comparisons: []core.Comparison{c}}}}
		r.Verdict = Decide(r)
		return r
	}
	latency := cmpOf("b", core.VerdictUndecided, -60, -180, 60)
	latency.Alpha = 0.05
	cost := rel(cmpOf("b", core.VerdictBetter, -0.0003, -0.0005, -0.0001), 0.05, -0.08, -0.121, -0.039)
	for _, c := range []struct {
		name string
		r    *core.Report
		want string
	}{
		{"absolute on a duration", onMetric("latency_ms", core.BetterLower, latency),
			"Undecided: b against control ctl on latency_ms is -60 ms (95% interval -180 ms to +60 ms)."},
		{"relative on a cost", onMetric("cost_per_call", core.BetterLower, cost),
			"b is better than control ctl on cost_per_call: -8.0% (95% interval -12.1% to -3.9%)."},
	} {
		if got := Result(c.r).Sentence; got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
