// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Result is the report's result: its verdict in one sentence, with the numbers the sentence reads. It reads only
// r, so the report route works it out on every read and a report stored before it existed has one too.
//
// The arm it is about: with status guardrail, the first broken guardrail's arm, on that guardrail's metric; with
// untrustworthy and no_control, none; else, on the primary metric (the first of r.Metrics, as Decide reads it),
// the winner, or with status equivalent and no winner the first treatment equivalent there, or with status
// undecided the first treatment still undecided there (a settled treatment never leads an undecided result), else
// the first treatment there.
func Result(r *core.Report) *core.ExperimentResult {
	res := &core.ExperimentResult{Status: r.Verdict.Status, Winner: r.Verdict.Winner, Control: r.Control}
	switch r.Verdict.Status {
	case core.StatusUntrustworthy:
		res.Sentence = untrustworthy(r.SplitCheck)
		return res
	case core.StatusNoControl:
		res.Sentence = noControl(r)
		return res
	case core.StatusGuardrail:
		guardrailResult(r, res)
		return res
	}
	if len(r.Metrics) == 0 {
		res.Sentence = "Undecided: the report has no metric yet."
		return res
	}
	primary := r.Metrics[0]
	res.Metric = primary.Metric
	switch {
	case primary.Note == noteNotBuilt:
		res.Sentence = fmt.Sprintf("Undecided: the primary metric %s is not built yet.", primary.Metric)
		return res
	case primary.Role != core.MetricDecides:
		res.Sentence = fmt.Sprintf("Undecided: the primary metric %s is %s, so it never decides.", primary.Metric, primary.Role)
		return res
	case len(primary.Comparisons) == 0:
		res.Sentence = fmt.Sprintf("Undecided: %s has no comparison with control %s yet.", primary.Metric, r.Control)
		return res
	}
	i := slices.IndexFunc(primary.Comparisons, func(c core.Comparison) bool { return c.Variant == r.Verdict.Winner })
	switch {
	case i >= 0:
	case r.Verdict.Status == core.StatusEquivalent:
		i = slices.IndexFunc(primary.Comparisons, func(c core.Comparison) bool { return c.Verdict == core.VerdictEquivalent })
	case r.Verdict.Status == core.StatusUndecided:
		i = slices.IndexFunc(primary.Comparisons, func(c core.Comparison) bool {
			return cmp.Or(c.Verdict, core.VerdictUndecided) == core.VerdictUndecided
		})
	}
	c := primary.Comparisons[max(i, 0)]
	res.Arm, res.Change, res.Low, res.High = c.Variant, c.Change, c.Low, c.High
	res.Relative, res.RelativeLow, res.RelativeHigh, res.UnitsNeeded = c.Relative, c.RelativeLow, c.RelativeHigh, c.UnitsNeeded

	value, ok := changeText(c, primary.Metric)
	var s string
	switch {
	case !ok:
		s = fmt.Sprintf("Undecided: %s has no value on %s yet.", c.Variant, primary.Metric)
	case r.Verdict.Status == core.StatusBetter:
		s = fmt.Sprintf("%s is better than control %s on %s: %s.", c.Variant, r.Control, primary.Metric, value)
	case r.Verdict.Status == core.StatusEquivalent && r.Verdict.Winner != "":
		s = fmt.Sprintf("%s is as good as control %s on %s and cheaper per call: %s.", c.Variant, r.Control, primary.Metric, value)
	case r.Verdict.Status == core.StatusEquivalent:
		s = fmt.Sprintf("No arm beats control %s: %s is equivalent on %s but not shown to be cheaper per call.",
			r.Control, c.Variant, primary.Metric)
	case r.Verdict.Status == core.StatusWorse:
		s = fmt.Sprintf("%s is worse than control %s on %s: %s.", c.Variant, r.Control, primary.Metric, value)
	default:
		s = fmt.Sprintf("Undecided: %s against control %s on %s is %s%s.", c.Variant, r.Control, primary.Metric, value, settle(c, primary.Note))
	}
	res.Sentence = s + others(primary.Comparisons, c.Variant)
	return res
}

// noControl words a report with no control to compare with: a control with a weight that has had no units yet, as
// right after a start, has no result yet; a control of weight 0, or one not in the phase, has none to compare with.
func noControl(r *core.Report) string {
	if slices.ContainsFunc(r.Arms, func(a core.ArmSummary) bool { return a.Control && a.Weight > 0 }) {
		return fmt.Sprintf("No result yet: control %s has had no units in this phase.", r.Control)
	}
	return fmt.Sprintf("No result: control %s has weight 0 in this phase, so no arm is compared with it.", r.Control)
}

// untrustworthy is the sentence of a failed split check: a leak counts its units, a mismatch names the shares.
func untrustworthy(sc core.SplitCheck) string {
	const after = ", so no number on this report counts until the callers are checked."
	if sc.Status == core.SplitLeak {
		verb := "units reached"
		if sc.LeakUnits == 1 {
			verb = "unit reached"
		}
		return fmt.Sprintf("Untrustworthy: %s %s an arm of weight 0%s", thousands(sc.LeakUnits), verb, after)
	}
	return "Untrustworthy: the arms did not get the shares of units their weights ask for" + after
}

// guardrailResult fills res for status guardrail from the first broken guardrail in report order: its arm, its
// metric and its change, in percent for a relative one. The limit is the change max_worse allows in the bad
// direction: negative on a metric where higher is better.
func guardrailResult(r *core.Report, res *core.ExperimentResult) {
	i := slices.IndexFunc(r.Guardrails, func(g core.GuardrailResult) bool { return g.Broken })
	if i < 0 {
		res.Sentence = "Guardrail broken: a guardrail went past its limit."
		return
	}
	g := r.Guardrails[i]
	res.Arm, res.Metric = g.Variant, g.Metric
	show := inUnit(g.Metric)
	if g.Relative {
		show = pct
		res.Relative, res.RelativeLow, res.RelativeHigh = g.Change, g.Low, g.High
	} else {
		res.Change, res.Low, res.High = g.Change, g.Low, g.High
	}
	limit := g.MaxWorse
	if metricBetter(r, g.Metric) == core.BetterHigher {
		limit = -limit
	}
	change := "-"
	if g.Change != nil {
		change = show(*g.Change)
	}
	res.Sentence = fmt.Sprintf("Guardrail broken: %s made %s worse than control %s by more than its guardrail allows: %s, limit %s.",
		g.Variant, g.Metric, r.Control, change, show(limit))
}

// metricBetter is the direction of metric on r (core.BetterLower, BetterHigher or BetterNone), or "" when r has
// no result for it.
func metricBetter(r *core.Report, metric string) string {
	i := slices.IndexFunc(r.Metrics, func(m core.MetricResult) bool { return m.Metric == metric })
	if i < 0 {
		return ""
	}
	return r.Metrics[i].Better
}

// changeText is c's change on metric with its interval: in percent from Relative when there is one, such as
// "+4.1% (95% interval +1.0% to +7.2%)", else the absolute change in the metric's unit (inUnit): "+0.25 (95%
// interval +0.13 to +0.37)" on a metric with no unit, "+25.0%" on a rate. The interval is left out when either end
// is missing; ok is false when there is no change at all.
func changeText(c core.Comparison, metric string) (text string, ok bool) {
	show, v, lo, hi := pct, c.Relative, c.RelativeLow, c.RelativeHigh
	if v == nil {
		show, v, lo, hi = inUnit(metric), c.Change, c.Low, c.High
	}
	if v == nil {
		return "", false
	}
	text = show(*v)
	if lo != nil && hi != nil {
		text += fmt.Sprintf(" (%s %s to %s)", intervalName(c.Alpha), show(*lo), show(*hi))
	}
	return text, true
}

// intervalName names an interval at alpha: "95% interval" at 0.05, "97.5% interval" at 0.025; "interval" when
// alpha is not between 0 and 1.
func intervalName(alpha float64) string {
	if alpha <= 0 || alpha >= 1 {
		return "interval"
	}
	return strconv.FormatFloat(math.Round((1-alpha)*1000)/10, 'f', -1, 64) + "% interval"
}

// settle is what would settle an undecided comparison, after "; ": the units per arm it needs, or the metric's
// note (the fixed mode's); "" when there is neither.
func settle(c core.Comparison, note string) string {
	switch {
	case c.UnitsNeeded != nil:
		return fmt.Sprintf("; it needs about %s units per arm to settle", thousands(*c.UnitsNeeded))
	case c.UnitsNeededOver10x:
		return "; it needs more than 10 times the units it has to settle"
	case note != "":
		return "; " + note
	}
	return ""
}

// others names the other treatments' verdicts on the primary metric, " Other arms: c worse, d undecided.", or "".
func others(comparisons []core.Comparison, arm string) string {
	var parts []string
	for _, c := range comparisons {
		if c.Variant != arm {
			parts = append(parts, c.Variant+" "+cmp.Or(c.Verdict, core.VerdictUndecided))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " Other arms: " + strings.Join(parts, ", ") + "."
}

// pct writes a fraction as a percent with one decimal and a sign: 0.041 is "+4.1%", -0.0001 is "+0.0%".
func pct(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "-"
	}
	s := strconv.FormatFloat(v*100, 'f', 1, 64)
	if s == "-0.0" {
		s = "0.0"
	}
	if !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return s + "%"
}

// signed rounds v to 3 significant digits and writes it with no exponent and a sign: 0.25 is "+0.25", -0.0012 is
// "-0.0012", 12345 is "+12300".
func signed(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "-"
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 3, 64), 64)
	if r == 0 {
		r = 0 // no "-0"
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if r >= 0 {
		s = "+" + s
	}
	return s
}

// rateMetrics are the call metrics that are shares of calls, written in percent as the experiment page writes them
// (web/src/screens/experiments/units.ts RATES).
var rateMetrics = []string{"error_rate", "fallback_rate", "cache_read_share", "response_cache_hit_rate"}

// inUnit writes a change on metric in the metric's unit, as the report's tables do: a cost in dollars ("+$0.0123"),
// a duration in ms or, from 1,000 ms, seconds ("-60 ms", "+2.2 s"), a rate or an outcome in percent ("+25.0%"), a
// token count whole ("+1,234"); anything else as signed writes it ("+0.25"). A change that rounds to zero has no
// sign ("0 ms"), and no number is "-".
func inUnit(metric string) func(float64) string {
	var body func(a float64) string // body writes a magnitude in the unit
	switch {
	case strings.HasPrefix(metric, "cost"):
		body = func(a float64) string { return "$" + strings.TrimPrefix(signed(a), "+") }
	case strings.HasSuffix(metric, "_ms") || slices.Contains(percentileNames, metric):
		body = func(a float64) string {
			switch {
			case math.Round(a) < 1000:
				return strconv.FormatFloat(math.Round(a), 'f', 0, 64) + " ms"
			case a/1000 < 9.95:
				return strconv.FormatFloat(a/1000, 'f', 1, 64) + " s"
			}
			return strconv.FormatFloat(math.Round(a/1000), 'f', 0, 64) + " s"
		}
	case slices.Contains(rateMetrics, metric) || strings.HasPrefix(metric, "outcome:"):
		return pct
	case strings.HasSuffix(metric, "_tokens"):
		body = func(a float64) string { return thousands(int64(math.Round(a))) }
	default:
		return signed
	}
	return func(v float64) string {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return "-"
		}
		s := body(math.Abs(v))
		switch {
		case !strings.ContainsAny(s, "123456789"):
			return s
		case v < 0:
			return "-" + s
		}
		return "+" + s
	}
}

// ChangeWords is how the experiment page writes a change on metric: in percent with one decimal when relative (a
// share of the control's value), else in the metric's unit (inUnit). The A/B alerts write their numbers with it, so
// an alert and the page read the same.
func ChangeWords(metric string, relative bool) func(float64) string {
	if relative {
		return pct
	}
	return inUnit(metric)
}

// thousands writes n with a comma every three digits: 1200 is "1,200".
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
