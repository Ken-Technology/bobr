// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// calCriterion is criterion helpful: yes (1) or no (0).
var calCriterion = core.Criterion{Name: "helpful", Question: "Does the reply help?",
	Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}

var calRubric = core.RubricSpec{Criteria: []core.Criterion{calCriterion}, Codes: []core.Code{{Key: "invented_fact"}}}

// calLabels answers one label per choice, each by its own person.
func calLabels(choices ...string) []core.CaseLabel {
	out := make([]core.CaseLabel, len(choices))
	for i, ch := range choices {
		out[i] = core.CaseLabel{Labeler: fmt.Sprintf("p%d", i), Choices: map[string]string{"helpful": ch}}
	}
	return out
}

// calJudged answers the judge's score on helpful: its choice, or a grader error for "".
func calJudged(choice string, codes ...string) []core.Score {
	sc := core.Score{Name: "helpful", Criterion: "helpful", Source: core.ScoreSourceJudge, Judge: "helpful", Codes: codes}
	if choice == "" {
		sc.State = core.StateGraderError
	} else {
		sc.State, sc.Choice = core.StateScored, choice
	}
	return []core.Score{sc}
}

// calItemOf is an example on split with people's choices and the judge's.
func calItemOf(split, judged string, people ...string) calibItem {
	return calibItem{split: split, labels: calLabels(people...), scores: calJudged(judged), length: 10}
}

func TestLabelSplitAcceptance(t *testing.T) {
	skip := []string{"c09", "c25", "c27", "c28", "c32", "c40"}
	want := []string{"c04", "c06", "c07", "c08", "c10", "c12", "c13", "c17", "c18", "c19", "c21", "c22", "c24", "c26",
		"c29", "c30", "c35", "c36", "c38"}
	var got []string
	for i := 1; i <= 40; i++ {
		id := fmt.Sprintf("c%02d", i)
		if slices.Contains(skip, id) {
			continue
		}
		if core.LabelSplit(id) == core.SplitHoldout {
			got = append(got, id)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("held-out examples %v, want %v", got, want)
	}
}

func TestConsensus(t *testing.T) {
	if key, ok := consensus(calLabels("yes", "yes", "no"), "helpful"); !ok || key != "yes" {
		t.Errorf("yes, yes, no: %q %v, want yes", key, ok)
	}
	if key, ok := consensus(calLabels("yes", "no"), "helpful"); ok {
		t.Errorf("yes, no: %q, want the example dropped", key)
	}
	if key, ok := consensus(calLabels("no"), "helpful"); !ok || key != "no" {
		t.Errorf("no: %q %v, want no", key, ok)
	}
	if key, ok := consensus(calLabels("yes"), "tone"); ok {
		t.Errorf("a criterion no label answers: %q, want none", key)
	}
	if key, ok := consensus(calLabels("a", "b", "b", "a", "c"), "helpful"); ok {
		t.Errorf("a tie between the two most picked: %q, want none", key)
	}

	three := calLabels("yes", "yes", "yes")
	three[0].Codes, three[1].Codes = []string{"invented_fact"}, []string{"invented_fact"}
	if on, decided := codeConsensus(three, "invented_fact"); !on || !decided {
		t.Errorf("a code on 2 of 3 labels: on %v, decided %v; want on", on, decided)
	}
	if on, decided := codeConsensus(three[1:], "invented_fact"); decided {
		t.Errorf("a code on 1 of 2 labels: on %v, decided; want it dropped", on)
	}
	if on, decided := codeConsensus(three[2:], "invented_fact"); on || !decided {
		t.Errorf("a code on 0 of 1 labels: on %v, decided %v; want off", on, decided)
	}
}

func TestCriterionMetricsAcceptance(t *testing.T) {
	var held []calibItem
	for i := range 19 {
		ch := "yes"
		if i < 2 {
			ch = "no"
		}
		held = append(held, calItemOf(core.SplitHoldout, ch, ch))
	}
	held = append(held, calItemOf(core.SplitHoldout, "", "yes")) // a grader error pairs with nothing
	m := criterionMetrics(calCriterion, nil, held, calibrationSeed(core.NewID()))
	one := func(p *float64) bool { return p != nil && *p == 1 }
	if m.Criterion != "helpful" || m.HeldOut != 19 || m.Weighted || !one(m.Kappa) || !one(m.KappaLower) || !one(m.KappaUpper) || !one(m.Accuracy) {
		t.Fatalf("metrics %+v: want 19 held out, kappa 1 in [1, 1], accuracy 1", m)
	}
	if !slices.Equal(m.Choices, []string{"yes", "no"}) || fmt.Sprint(m.Confusion) != "[[17 0] [0 2]]" {
		t.Fatalf("choices %v, confusion %v", m.Choices, m.Confusion)
	}
	for _, key := range []string{"yes", "no"} {
		if !one(m.Precision[key]) || !one(m.Recall[key]) {
			t.Fatalf("precision %v and recall %v of %s, want 1", m.Precision[key], m.Recall[key], key)
		}
	}
	if m.Codes != nil {
		t.Fatalf("codes %v for a rubric with none, want none", m.Codes)
	}
}

func TestCriterionMetricsMixed(t *testing.T) {
	held := []calibItem{
		calItemOf(core.SplitHoldout, "yes", "yes"), calItemOf(core.SplitHoldout, "yes", "yes"),
		calItemOf(core.SplitHoldout, "yes", "no"), calItemOf(core.SplitHoldout, "yes", "yes"),
	}
	held[0].scores = calJudged("yes", "invented_fact")
	held[0].labels[0].Codes = []string{"invented_fact"}
	held[1].scores = calJudged("yes", "invented_fact") // the judge says on, the person off
	m := criterionMetrics(calCriterion, calRubric.Codes, held, 1)
	if fmt.Sprint(m.Confusion) != "[[3 0] [1 0]]" || m.Accuracy == nil || *m.Accuracy != 0.75 {
		t.Fatalf("confusion %v, accuracy %v", m.Confusion, m.Accuracy)
	}
	if p := m.Precision["yes"]; p == nil || *p != 0.75 {
		t.Errorf("precision of yes %v, want 0.75", p)
	}
	if r := m.Recall["yes"]; r == nil || *r != 1 {
		t.Errorf("recall of yes %v, want 1", r)
	}
	if m.Precision["no"] != nil {
		t.Errorf("precision of no %v, want null: the judge never chose it", *m.Precision["no"])
	}
	if r := m.Recall["no"]; r == nil || *r != 0 {
		t.Errorf("recall of no %v, want 0", r)
	}
	if c := m.Codes["invented_fact"]; c == nil || *c != 0.75 {
		t.Errorf("code agreement %v, want 0.75", c)
	}
	// The judge chose yes every time: no better than chance, kappa 0.
	if m.Kappa == nil || *m.Kappa != 0 || m.KappaLower == nil || m.KappaUpper == nil || *m.KappaLower > 0 || *m.KappaUpper < 0 {
		t.Errorf("kappa %v [%v, %v], want 0 inside its interval", m.Kappa, m.KappaLower, m.KappaUpper)
	}

	empty := criterionMetrics(calCriterion, calRubric.Codes, nil, 1)
	if empty.HeldOut != 0 || empty.Kappa != nil || empty.KappaLower != nil || empty.Accuracy != nil ||
		empty.Precision["yes"] != nil || empty.Recall["no"] != nil || empty.Codes["invented_fact"] != nil {
		t.Errorf("no pairs: %+v, want every number null", empty)
	}
}

func TestKappaIntervalSeeded(t *testing.T) {
	var pairs [][2]int
	for _, c := range []struct{ p, j, n int }{{0, 0, 15}, {0, 1, 5}, {1, 0, 4}, {1, 1, 16}} {
		for range c.n {
			pairs = append(pairs, [2]int{c.p, c.j})
		}
	}
	kappa, ok := stats.Kappa(pairs, 2, false)
	if !ok {
		t.Fatal("kappa is undefined")
	}
	// Two fixed ids, checked to give different intervals ([0.257, 0.798] and [0.25, 0.792]). With 40
	// pairs the percentile bounds take few values, so two random ids gave the same interval about once
	// in 200 runs.
	const id, other = "019a7c3e-4b21-7f05-8a9d-3c6e1f2b7d40", "019a7c3f-6a17-7b4d-8e20-f9c351d08a6e"
	lo1, hi1 := kappaInterval(pairs, 2, false, calibrationSeed(id))
	lo2, hi2 := kappaInterval(pairs, 2, false, calibrationSeed(id))
	lo3, hi3 := kappaInterval(pairs, 2, false, calibrationSeed(other))
	if lo1 == nil || hi1 == nil || lo3 == nil || hi3 == nil {
		t.Fatal("an interval is null")
	}
	if *lo1 != *lo2 || *hi1 != *hi2 {
		t.Errorf("the same id gave [%v, %v] and [%v, %v]", *lo1, *hi1, *lo2, *hi2)
	}
	if *lo1 == *lo3 && *hi1 == *hi3 {
		t.Errorf("another id gave the same bounds [%v, %v]", *lo1, *hi1)
	}
	if !(*lo1 <= kappa && kappa <= *hi1) || *lo1 >= *hi1 {
		t.Errorf("interval [%v, %v] around kappa %v", *lo1, *hi1, kappa)
	}
	if lo, hi := kappaInterval(nil, 2, false, 1); lo != nil || hi != nil {
		t.Errorf("no pairs: [%v, %v], want null", lo, hi)
	}
	// Every resample of one pair agrees: each counts as 1.
	if lo, hi := kappaInterval([][2]int{{1, 1}}, 2, false, 1); lo == nil || *lo != 1 || *hi != 1 {
		t.Errorf("one agreeing pair: [%v, %v], want [1, 1]", lo, hi)
	}
	// One disagreeing pair: kappa 0 in every resample.
	if lo, hi := kappaInterval([][2]int{{0, 1}}, 2, false, 1); lo == nil || *lo != 0 || *hi != 0 {
		t.Errorf("one disagreeing pair: [%v, %v], want [0, 0]", lo, hi)
	}
	// An index out of range leaves kappa undefined in every resample that holds it: fewer than 2 kept is null.
	if lo, hi := kappaInterval([][2]int{{0, 5}}, 2, false, 1); lo != nil || hi != nil {
		t.Errorf("an index out of range: [%v, %v], want null", lo, hi)
	}
}

func TestStatusRules(t *testing.T) {
	ten, sixty := 10, 0.6
	bar := core.CalibrationBar{MinLabels: ten, MinKappa: &sixty}
	crit := func(heldOut int, lower *float64) core.CalibrationMetrics {
		return core.CalibrationMetrics{Criteria: []core.CriterionMetrics{{Criterion: "helpful", HeldOut: heldOut, KappaLower: lower}}}
	}
	for _, c := range []struct {
		name         string
		m            core.CalibrationMetrics
		bar          core.CalibrationBar
		status, want string
	}{
		{"short of labels", crit(9, f64(1)), bar, core.JudgeAdvisory, "criterion helpful: 9 of 10 held-out labels"},
		{"a low lower bound", crit(19, f64(0.42)), bar, core.JudgeAdvisory, "criterion helpful: kappa lower bound 0.42 under 0.60"},
		{"no kappa", crit(19, nil), bar, core.JudgeAdvisory, "criterion helpful: no kappa"},
		{"gate", crit(19, f64(1)), bar, core.JudgeGate, ""},
		{"the defaults: 30 labels", crit(29, f64(1)), core.CalibrationBar{}, core.JudgeAdvisory, "criterion helpful: 29 of 30 held-out labels"},
		{"the defaults: kappa 0.6", crit(30, f64(0.6)), core.CalibrationBar{}, core.JudgeGate, ""},
	} {
		status, reason := calibrationStatus(c.m, c.bar)
		if status != c.status || reason != c.want {
			t.Errorf("%s: %s %q, want %s %q", c.name, status, reason, c.status, c.want)
		}
	}
	// The first criterion that falls short gives the reason.
	two := core.CalibrationMetrics{Criteria: []core.CriterionMetrics{
		{Criterion: "helpful", HeldOut: 19, KappaLower: f64(0.5)}, {Criterion: "tone", HeldOut: 3, KappaLower: f64(1)}}}
	if _, reason := calibrationStatus(two, bar); reason != "criterion helpful: kappa lower bound 0.50 under 0.60" {
		t.Errorf("two criteria: %q", reason)
	}
	if !shortOfLabels(two, bar) || shortOfLabels(crit(19, f64(1)), bar) {
		t.Error("shortOfLabels is wrong")
	}
}

func TestDevCounts(t *testing.T) {
	var dev []calibItem
	for range 13 {
		dev = append(dev, calItemOf(core.SplitDev, "yes", "yes"))
	}
	dev = append(dev, calItemOf(core.SplitDev, "yes", "no"))                     // c14: a disagreement
	dev = append(dev, calItemOf(core.SplitDev, "", "yes"))                       // c05: a grader error
	dev = append(dev, calItemOf(core.SplitDev, "yes", "yes", "no"))              // a people's tie: no pair
	dev = append(dev, calibItem{split: core.SplitDev, labels: calLabels("yes")}) // no judge score
	got := devCounts(calRubric, dev)
	if got != (core.CalibrationDev{Pairs: 14, Disagreements: 1, GraderErrors: 1}) {
		t.Fatalf("dev %+v, want 14 pairs, 1 disagreement, 1 grader error", got)
	}

	m := calibrationMetrics(core.NewID(), calRubric, append(dev, calItemOf(core.SplitHoldout, "no", "no")))
	if m.Dev != got || len(m.Criteria) != 1 || m.Criteria[0].HeldOut != 1 || !slices.Equal(m.ChoiceKeys["helpful"], []string{"yes", "no"}) {
		t.Fatalf("metrics %+v", m)
	}
}

func TestLengthBiasAndAlpha(t *testing.T) {
	people := []string{"yes", "no", "yes", "no", "yes", "no"}
	var held []calibItem
	for i, p := range people {
		j := "no"
		if i >= 3 {
			j = "yes" // the judge likes the long ones
		}
		it := calItemOf(core.SplitHoldout, j, p)
		it.length = 10 * (i + 1)
		held = append(held, it)
	}
	diff := lengthBias(calRubric, held)
	if diff == nil || *diff <= 0.2 {
		t.Fatalf("length correlation difference %v, want above 0.2", diff)
	}
	if got := lengthBias(calRubric, held[:2]); got != nil {
		t.Errorf("2 examples: %v, want null", *got)
	}
	same := slices.Clone(held)
	for i := range same {
		same[i].length = 5
	}
	if got := lengthBias(calRubric, same); got != nil {
		t.Errorf("one length: %v, want null", *got)
	}

	panicking := func([][]float64, bool) (float64, bool) { panic("stats.Alpha is not built yet") }
	if got := safeAlpha(panicking, [][]float64{{0, 1}}, false); got != nil {
		t.Errorf("a panicking alpha: %v, want null", *got)
	}
	if got, n := peopleAlpha(stats.Alpha, calRubric, held); got != nil || n != 0 {
		t.Errorf("no example with two labels: %v over %d, want null over 0", got, n)
	}
	double := []calibItem{calItemOf(core.SplitDev, "yes", "yes", "no"), calItemOf(core.SplitHoldout, "no", "no", "no", "yes"), held[0]}
	if got, n := peopleAlpha(panicking, calRubric, double); got != nil || n != 2 {
		t.Errorf("a panicking alpha over two examples: %v over %d, want null over 2", got, n)
	}
	var units [][]float64
	var ordinal bool
	stub := func(u [][]float64, o bool) (float64, bool) { units, ordinal = u, o; return 0.5, true }
	if got, n := peopleAlpha(stub, calRubric, double); got == nil || *got != 0.5 || n != 2 {
		t.Fatalf("alpha %v over %d, want 0.5 over 2", got, n)
	}
	if fmt.Sprint(units) != "[[0 1] [1 1 0]]" || ordinal {
		t.Errorf("units %v, ordinal %v; want the choice indexes, nominal", units, ordinal)
	}
	if got := safeAlpha(func([][]float64, bool) (float64, bool) { return math.NaN(), true }, nil, false); got != nil {
		t.Errorf("a NaN alpha: %v, want null", *got)
	}
}

func TestCurrentStatusRules(t *testing.T) {
	keys := choiceKeys(calRubric)
	gate := &core.Calibration{JudgeModelVersion: 4, Status: core.JudgeGate, Metrics: core.CalibrationMetrics{ChoiceKeys: keys}}
	advisory := &core.Calibration{JudgeModelVersion: 4, Status: core.JudgeAdvisory, Reason: "criterion helpful: 9 of 10 held-out labels",
		Metrics: core.CalibrationMetrics{ChoiceKeys: keys}}
	for _, c := range []struct {
		name         string
		cal          *core.Calibration
		changed      bool
		keys         map[string][]string
		status, want string
	}{
		{"as measured", gate, false, keys, core.JudgeGate, ""},
		{"advisory keeps its reason", advisory, false, keys, core.JudgeAdvisory, advisory.Reason},
		{"the model answers differently", gate, true, keys, core.JudgeUncalibrated, ""},
		{"a choice was added", gate, false, map[string][]string{"helpful": {"yes", "no", "partly"}}, core.JudgeUncalibrated, ""},
		{"a criterion was added", gate, false, map[string][]string{"helpful": {"yes", "no"}, "tone": {"ok"}}, core.JudgeUncalibrated, ""},
		{"no calibration", nil, false, keys, core.JudgeUncalibrated, ""},
	} {
		status, reason := statusNow(c.cal, c.changed, c.keys)
		if status != c.status || reason != c.want {
			t.Errorf("%s: %s %q, want %s %q", c.name, status, reason, c.status, c.want)
		}
	}

	snap := &core.Snapshot{ModelVersion: map[string]int64{"judge-1": 4, "judge-2": 7}}
	if v := judgeModelVersion(core.JudgeSpec{Model: "judge-1"}, snap); v != 4 {
		t.Errorf("model judge: %d, want 4", v)
	}
	if v := judgeModelVersion(core.JudgeSpec{Panel: []string{"judge-1", "judge-2"}}, snap); v != 11 {
		t.Errorf("panel judge: %d, want 11", v)
	}
}
