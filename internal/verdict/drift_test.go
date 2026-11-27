// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package verdict_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// driftToday is the last day every report here shows.
var driftToday = time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)

// driftRow is one verdict_daily row of operation lead.fit, back days before driftToday.
func driftRow(question, kind, vendor, model string, back int, choice string, n, abstained int64, sum float64) core.VerdictDaily {
	return core.VerdictDaily{Project: "drift-p1", Operation: "lead.fit", QuestionID: question, Kind: kind, Vendor: vendor,
		VendorModel: model, Day: driftToday.AddDate(0, 0, -back), Choice: choice, N: n, Abstained: abstained, SumNum: sum,
		SumNumSq: sum}
}

// driftHistory is a row of vendor fake-w1, model judge-1, for each of the days 1 to days before driftToday.
func driftHistory(question, kind string, days int, choice string, n, abstained int64, sum float64) []core.VerdictDaily {
	var out []core.VerdictDaily
	for back := 1; back <= days; back++ {
		out = append(out, driftRow(question, kind, "fake-w1", "judge-1", back, choice, n, abstained, sum))
	}
	return out
}

// driftOptions are the defaults the route uses, with min.
func driftOptions(min int64) verdict.DriftOptions {
	return verdict.DriftOptions{Today: driftToday, Days: 14, Min: min, Threshold: 0.15}
}

// driftReport is verdict.Drift's report, failing the test on an error.
func driftReport(t *testing.T, rows []core.VerdictDaily, o verdict.DriftOptions) []verdict.DriftRow {
	t.Helper()
	report, err := verdict.Drift(rows, o)
	if err != nil {
		t.Fatalf("Drift: %v", err)
	}
	return report
}

// driftFind returns the report's row of the question, kind and vendor back days before driftToday.
func driftFind(t *testing.T, rows []verdict.DriftRow, question, kind, vendor string, back int) verdict.DriftRow {
	t.Helper()
	day := driftToday.AddDate(0, 0, -back).Format(time.DateOnly)
	var found []verdict.DriftRow
	for _, r := range rows {
		if r.Question == question && r.Kind == kind && r.Vendor == vendor && r.Day == day {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d rows for %s/%s/%s on %s, want 1: %+v", len(found), question, kind, vendor, day, rows)
	}
	return found[0]
}

// driftNum is *p, failing the test when p is nil.
func driftNum(t *testing.T, what string, p *float64) float64 {
	t.Helper()
	if p == nil {
		t.Fatalf("%s is null", what)
	}
	return *p
}

// driftFlags checks a row's flags, in order.
func driftFlags(t *testing.T, r verdict.DriftRow, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if r.Flags == nil || !slices.Equal(r.Flags, want) {
		t.Errorf("%s/%s on %s: flags %#v, want %#v (row %+v)", r.Question, r.Vendor, r.Day, r.Flags, want, r)
	}
}

func TestDriftWindow(t *testing.T) {
	first, last := verdict.DriftWindow(driftOptions(50))
	if !last.Equal(driftToday) || !first.Equal(driftToday.AddDate(0, 0, -27)) {
		t.Fatalf("window %v to %v, want 27 days before %v to it", first, last, driftToday)
	}
	o := driftOptions(50)
	o.Days = 1
	if first, last = verdict.DriftWindow(o); !last.Equal(driftToday) || !first.Equal(driftToday.AddDate(0, 0, -14)) {
		t.Fatalf("one day: window %v to %v", first, last)
	}
}

// The acceptance numbers: a share of true that fell from 0.9 to 2 in 9, and the min rule.
func TestDriftBooleanShift(t *testing.T) {
	rows := append(driftHistory("b2b", core.EvalBoolean, 14, "", 100, 0, 90),
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 10, 1, 2))
	report := driftReport(t, rows, driftOptions(5))
	r := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 0)
	if driftNum(t, "baseline", r.Baseline) != 0.9 || driftNum(t, "value", r.Value) != 0.222222 || r.BaselineN != 1400 ||
		r.N != 10 || r.Abstained != 1 || r.AbstainRate != 0.1 || driftNum(t, "baseline_abstain_rate", r.BaselineAbstainRate) != 0 {
		t.Fatalf("today's row %+v", r)
	}
	if r.Operation != "lead.fit" || r.Day != "2026-11-25" || r.Distribution != nil || r.BaselineDistribution != nil {
		t.Fatalf("today's row %+v", r)
	}
	// One abstained answer in 10 against none in 1,400 is a rise of 0.1, which requirement 7 flags too.
	driftFlags(t, r, "shift", "abstain")
	// Each earlier day sits at 0.9 against its own baseline: no shift.
	for back := 1; back <= 13; back++ {
		driftFlags(t, driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", back))
	}
	if len(report) != 14 {
		t.Fatalf("%d rows, want 14 (the days shown)", len(report))
	}

	// 9 answers today is under min 50: no flag, though the values are the same.
	r = driftFind(t, driftReport(t, rows, driftOptions(50)), "b2b", core.EvalBoolean, "fake-w1", 0)
	if driftNum(t, "value", r.Value) != 0.222222 || driftNum(t, "baseline", r.Baseline) != 0.9 {
		t.Fatalf("min 50: %+v", r)
	}
	driftFlags(t, r)

	// Both sides of the min rule: 9 answers today flag at min 9; 100 answers in the baseline do not at min 101.
	driftFlags(t, driftFind(t, driftReport(t, rows, driftOptions(9)), "b2b", core.EvalBoolean, "fake-w1", 0), "shift", "abstain")
	o := driftOptions(9)
	o.Threshold = 0.7
	driftFlags(t, driftFind(t, driftReport(t, rows, o), "b2b", core.EvalBoolean, "fake-w1", 0), "abstain")
	twoDays := append(driftHistory("b2b", core.EvalBoolean, 1, "", 100, 0, 90),
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 200, 0, 20))
	driftFlags(t, driftFind(t, driftReport(t, twoDays, driftOptions(101)), "b2b", core.EvalBoolean, "fake-w1", 0))
	driftFlags(t, driftFind(t, driftReport(t, twoDays, driftOptions(100)), "b2b", core.EvalBoolean, "fake-w1", 0), "shift")
}

func TestDriftNoBaseline(t *testing.T) {
	rows := []core.VerdictDaily{
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 100, 0, 10),
		// Every answer abstained.
		driftRow("fit", core.EvalBoolean, "fake-w1", "judge-1", 1, "", 80, 0, 72),
		driftRow("fit", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 60, 60, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "", 70, 70, 0),
		// A day with no answer at all is no row.
		driftRow("empty", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 0, 0, 0),
	}
	report := driftReport(t, rows, driftOptions(5))
	r := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 0)
	if r.Baseline != nil || r.BaselineAbstainRate != nil || r.BaselineN != 0 || driftNum(t, "value", r.Value) != 0.1 {
		t.Fatalf("a first day: %+v", r)
	}
	driftFlags(t, r)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"baseline":null`, `"baseline_abstain_rate":null`, `"flags":[]`, `"baseline_n":0`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("JSON %s has no %s", b, want)
		}
	}
	for _, absent := range []string{"distribution", "disagree_with"} {
		if strings.Contains(string(b), absent) {
			t.Errorf("JSON %s has %s", b, absent)
		}
	}

	// All abstained: no value, an abstain rate of 1 and the abstain flag against yesterday's 0.
	r = driftFind(t, report, "fit", core.EvalBoolean, "fake-w1", 0)
	if r.Value != nil || r.AbstainRate != 1 || driftNum(t, "baseline", r.Baseline) != 0.9 || r.BaselineN != 80 {
		t.Fatalf("all abstained: %+v", r)
	}
	driftFlags(t, r, "abstain")
	r = driftFind(t, report, "size", core.EvalChoice, "fake-w1", 0)
	if r.Value != nil || r.Baseline != nil || r.Distribution != nil || r.AbstainRate != 1 {
		t.Fatalf("a choice all abstained: %+v", r)
	}
	driftFlags(t, r)
	for _, x := range report {
		if x.Question == "empty" {
			t.Fatalf("a day with n 0 has a row: %+v", x)
		}
	}
	// Four rows: fit's first day is shown too.
	if len(report) != 4 {
		t.Fatalf("%d rows, want 4: %+v", len(report), report)
	}
	if got := driftReport(t, nil, driftOptions(5)); got == nil || len(got) != 0 {
		t.Fatalf("no rows: %#v, want an empty slice", got)
	}
}

// The baseline pools the answers of its days: a quiet day weighs less.
func TestDriftPooledBaseline(t *testing.T) {
	rows := []core.VerdictDaily{
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 1, "", 100, 0, 90),
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 2, "", 10, 0, 0),
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 100, 0, 80),
		// 15 days back: outside today's baseline, inside yesterday's.
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 15, "", 1000, 0, 0),
	}
	report := driftReport(t, rows, driftOptions(5))
	r := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 0)
	if driftNum(t, "baseline", r.Baseline) != 0.818182 || r.BaselineN != 110 || driftNum(t, "value", r.Value) != 0.8 {
		t.Fatalf("today: %+v, want a baseline of 90/110", r)
	}
	driftFlags(t, r)
	r = driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 1)
	if driftNum(t, "baseline", r.Baseline) != 0 || r.BaselineN != 1010 {
		t.Fatalf("yesterday: %+v, want a baseline of 0 in 1,010", r)
	}
	driftFlags(t, r, "shift")
}

func TestDriftAbstain(t *testing.T) {
	// A baseline rate of 0.05 (5 in 100 a day) and a day at 0.15: a rise of 0.1, flagged.
	rows := append(driftHistory("rise", core.EvalBoolean, 14, "", 100, 5, 50),
		driftRow("rise", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 100, 15, 45))
	// The same baseline and a day at 0.14: not flagged.
	rows = append(rows, driftHistory("small", core.EvalBoolean, 14, "", 100, 5, 50)...)
	rows = append(rows, driftRow("small", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 100, 14, 45))
	report := driftReport(t, rows, driftOptions(50))
	r := driftFind(t, report, "rise", core.EvalBoolean, "fake-w1", 0)
	if r.AbstainRate != 0.15 || driftNum(t, "baseline_abstain_rate", r.BaselineAbstainRate) != 0.05 {
		t.Fatalf("rise: %+v", r)
	}
	driftFlags(t, r, "abstain")
	r = driftFind(t, report, "small", core.EvalBoolean, "fake-w1", 0)
	if r.AbstainRate != 0.14 {
		t.Fatalf("small: %+v", r)
	}
	driftFlags(t, r)

	// The min rule counts n, abstained answers included: today's 100 under min 101, then the baseline's 100 under min 101.
	driftFlags(t, driftFind(t, driftReport(t, rows, driftOptions(101)), "rise", core.EvalBoolean, "fake-w1", 0))
	oneDay := []core.VerdictDaily{
		driftRow("rise", core.EvalBoolean, "fake-w1", "judge-1", 1, "", 100, 5, 50),
		driftRow("rise", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 300, 45, 135),
	}
	driftFlags(t, driftFind(t, driftReport(t, oneDay, driftOptions(101)), "rise", core.EvalBoolean, "fake-w1", 0))
	driftFlags(t, driftFind(t, driftReport(t, oneDay, driftOptions(100)), "rise", core.EvalBoolean, "fake-w1", 0), "abstain")
}

func TestDriftChoice(t *testing.T) {
	// size: 70/20/10 the day before, 10/20/70 today, and 25 abstained answers today in the "" row.
	rows := []core.VerdictDaily{
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 1, "small", 70, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 1, "mid", 20, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 1, "large", 10, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "small", 10, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "mid", 20, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "large", 70, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "", 25, 25, 0),
		// segment: ent is seen only today.
		driftRow("segment", core.EvalChoice, "fake-w1", "judge-1", 1, "smb", 50, 0, 0),
		driftRow("segment", core.EvalChoice, "fake-w1", "judge-1", 1, "mid", 50, 0, 0),
		driftRow("segment", core.EvalChoice, "fake-w1", "judge-1", 0, "smb", 50, 0, 0),
		driftRow("segment", core.EvalChoice, "fake-w1", "judge-1", 0, "mid", 30, 0, 0),
		driftRow("segment", core.EvalChoice, "fake-w1", "judge-1", 0, "ent", 20, 0, 0),
	}
	report := driftReport(t, rows, driftOptions(50))
	r := driftFind(t, report, "size", core.EvalChoice, "fake-w1", 0)
	if driftNum(t, "value", r.Value) != 0.6 || driftNum(t, "baseline", r.Baseline) != 0 || r.N != 125 || r.Abstained != 25 ||
		r.AbstainRate != 0.2 || r.BaselineN != 100 {
		t.Fatalf("size today: %+v", r)
	}
	if want := map[string]float64{"small": 0.1, "mid": 0.2, "large": 0.7}; !driftMapsEqual(r.Distribution, want) {
		t.Fatalf("distribution %v, want %v (abstained answers are not in it)", r.Distribution, want)
	}
	if want := map[string]float64{"small": 0.7, "mid": 0.2, "large": 0.1}; !driftMapsEqual(r.BaselineDistribution, want) {
		t.Fatalf("baseline distribution %v, want %v", r.BaselineDistribution, want)
	}
	// The 25 abstained answers in 125 against none: the abstain flag too.
	driftFlags(t, r, "shift", "abstain")

	// The day before has no baseline: no value and no baseline, its distribution only.
	r = driftFind(t, report, "size", core.EvalChoice, "fake-w1", 1)
	if r.Value != nil || r.Baseline != nil || r.BaselineDistribution != nil || len(r.Distribution) != 3 {
		t.Fatalf("size the day before: %+v", r)
	}
	driftFlags(t, r)

	// ent, seen only today, counts in the distance: (0 + 0.2 + 0.2) / 2.
	r = driftFind(t, report, "segment", core.EvalChoice, "fake-w1", 0)
	if driftNum(t, "value", r.Value) != 0.2 || r.Distribution["ent"] != 0.2 {
		t.Fatalf("segment today: %+v", r)
	}
	if _, ok := r.BaselineDistribution["ent"]; ok {
		t.Fatalf("the baseline distribution names ent: %v", r.BaselineDistribution)
	}
	driftFlags(t, r, "shift")
	o := driftOptions(50)
	o.Threshold = 0.25
	driftFlags(t, driftFind(t, driftReport(t, rows, o), "segment", core.EvalChoice, "fake-w1", 0))
}

// driftMapsEqual reports whether two distributions have the same options and shares.
func driftMapsEqual(a, b map[string]float64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, x := range a {
		if y, ok := b[k]; !ok || x != y {
			return false
		}
	}
	return true
}

// A score's value is its mean level index, compared as is.
func TestDriftScore(t *testing.T) {
	rows := append(driftHistory("intent", core.EvalScore, 14, "", 100, 0, 100),
		driftRow("intent", core.EvalScore, "fake-w1", "judge-1", 0, "", 50, 0, 60))
	// A mean that moved 0.15 exactly (1.15 - 1 is 0.1499999... in floating point) is a shift of 0.15.
	rows = append(rows, driftHistory("urgency", core.EvalScore, 14, "", 100, 0, 100)...)
	rows = append(rows, driftRow("urgency", core.EvalScore, "fake-w1", "judge-1", 0, "", 100, 0, 115))
	// A mean that moved 0.1: no shift.
	rows = append(rows, driftHistory("budget", core.EvalScore, 14, "", 100, 0, 200)...)
	rows = append(rows, driftRow("budget", core.EvalScore, "fake-w1", "judge-1", 0, "", 100, 0, 210))
	report := driftReport(t, rows, driftOptions(50))
	r := driftFind(t, report, "intent", core.EvalScore, "fake-w1", 0)
	if driftNum(t, "value", r.Value) != 1.2 || driftNum(t, "baseline", r.Baseline) != 1 || r.Distribution != nil {
		t.Fatalf("intent: %+v", r)
	}
	driftFlags(t, r, "shift")
	r = driftFind(t, report, "urgency", core.EvalScore, "fake-w1", 0)
	if driftNum(t, "value", r.Value) != 1.15 || driftNum(t, "baseline", r.Baseline) != 1 {
		t.Fatalf("urgency: %+v", r)
	}
	driftFlags(t, r, "shift")
	r = driftFind(t, report, "budget", core.EvalScore, "fake-w1", 0)
	if driftNum(t, "value", r.Value) != 2.1 || driftNum(t, "baseline", r.Baseline) != 2 {
		t.Fatalf("budget: %+v", r)
	}
	driftFlags(t, r)
}

func TestDriftDisagree(t *testing.T) {
	rows := []core.VerdictDaily{
		// Today: fake-w1 at 0.9 over two models, fake-w2 at 0.6, fake-w3 at 0.85.
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 60, 0, 54),
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-2", 0, "", 40, 0, 36),
		driftRow("b2b", core.EvalBoolean, "fake-w2", "judge-1", 0, "", 100, 0, 60),
		driftRow("b2b", core.EvalBoolean, "fake-w3", "judge-1", 0, "", 100, 0, 85),
		// The same question id as a score: its own series, never compared with the boolean ones.
		driftRow("b2b", core.EvalScore, "fake-w1", "judge-1", 0, "", 100, 0, 0),
		// Yesterday: fake-w2 has 10 answers, under min 50.
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 1, "", 100, 0, 90),
		driftRow("b2b", core.EvalBoolean, "fake-w2", "judge-1", 1, "", 10, 0, 6),
		// A choice question: a distance of 0.3 between the two vendors' distributions.
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "small", 70, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "large", 30, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w2", "judge-1", 0, "small", 40, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w2", "judge-1", 0, "large", 60, 0, 0),
	}
	report := driftReport(t, rows, driftOptions(50))
	w1 := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 0)
	w2 := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w2", 0)
	w3 := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w3", 0)
	if w1.N != 100 || driftNum(t, "value", w1.Value) != 0.9 {
		t.Fatalf("fake-w1's two models are not one series: %+v", w1)
	}
	driftFlags(t, w1, "disagree")
	driftFlags(t, w2, "disagree")
	driftFlags(t, w3, "disagree")
	if !slices.Equal(w1.DisagreeWith, []string{"fake-w2"}) || !slices.Equal(w2.DisagreeWith, []string{"fake-w1", "fake-w3"}) ||
		!slices.Equal(w3.DisagreeWith, []string{"fake-w2"}) {
		t.Fatalf("disagree_with: w1 %v, w2 %v, w3 %v", w1.DisagreeWith, w2.DisagreeWith, w3.DisagreeWith)
	}
	// The score series of b2b disagrees with no boolean one.
	score := driftFind(t, report, "b2b", core.EvalScore, "fake-w1", 0)
	driftFlags(t, score)
	if score.DisagreeWith != nil {
		t.Fatalf("score: %+v", score)
	}
	// Yesterday, fake-w2 is under min: neither vendor gets the flag.
	driftFlags(t, driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 1))
	driftFlags(t, driftFind(t, report, "b2b", core.EvalBoolean, "fake-w2", 1))
	// With min 10 they disagree.
	low := driftReport(t, rows, driftOptions(10))
	driftFlags(t, driftFind(t, low, "b2b", core.EvalBoolean, "fake-w2", 1), "disagree")
	// The choice vendors disagree by their distributions.
	for _, vendor := range []string{"fake-w1", "fake-w2"} {
		r := driftFind(t, report, "size", core.EvalChoice, vendor, 0)
		driftFlags(t, r, "disagree")
		if len(r.DisagreeWith) != 1 || r.DisagreeWith[0] == vendor {
			t.Fatalf("%s: %+v", vendor, r)
		}
	}
	o := driftOptions(50)
	o.Threshold = 0.31
	driftFlags(t, driftFind(t, driftReport(t, rows, o), "size", core.EvalChoice, "fake-w1", 0))

	// Rows come sorted by question, kind, vendor and day.
	var got []string
	for _, r := range report {
		got = append(got, r.Question+"/"+r.Kind+"/"+r.Vendor+"/"+r.Day)
	}
	want := []string{
		"b2b/boolean/fake-w1/2026-11-24", "b2b/boolean/fake-w1/2026-11-25",
		"b2b/boolean/fake-w2/2026-11-24", "b2b/boolean/fake-w2/2026-11-25",
		"b2b/boolean/fake-w3/2026-11-25", "b2b/score/fake-w1/2026-11-25",
		"size/choice/fake-w1/2026-11-25", "size/choice/fake-w2/2026-11-25",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order:\n got  %v\n want %v", got, want)
	}
}

// Every number is rounded to 6 decimals.
func TestDriftRounding(t *testing.T) {
	rows := []core.VerdictDaily{
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 1, "", 3, 0, 1),
		driftRow("b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 7, 3, 3),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "a", 1, 0, 0),
		driftRow("size", core.EvalChoice, "fake-w1", "judge-1", 0, "b", 2, 0, 0),
	}
	report := driftReport(t, rows, driftOptions(1))
	r := driftFind(t, report, "b2b", core.EvalBoolean, "fake-w1", 0)
	if *r.Value != 0.75 || *r.Baseline != 0.333333 || r.AbstainRate != 0.428571 {
		t.Fatalf("b2b: %+v", r)
	}
	c := driftFind(t, report, "size", core.EvalChoice, "fake-w1", 0)
	if c.Distribution["a"] != 0.333333 || c.Distribution["b"] != 0.666667 {
		t.Fatalf("size: %+v", c)
	}
	for _, x := range report {
		for _, f := range []float64{x.AbstainRate, driftOr0(x.Value), driftOr0(x.Baseline), driftOr0(x.BaselineAbstainRate)} {
			if f != math.Round(f*1e6)/1e6 {
				t.Fatalf("%v is not rounded in %+v", f, x)
			}
		}
	}
}

func driftOr0(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// A report reads at most MaxDriftSeries series: question ids are the caller's, and each is its own series.
func TestDriftSeriesCap(t *testing.T) {
	var rows []core.VerdictDaily
	for i := range verdict.MaxDriftSeries {
		rows = append(rows, driftRow(fmt.Sprintf("q%d", i), core.EvalBoolean, "fake-w1", "judge-1", 0, "", 1, 0, 1))
	}
	if report := driftReport(t, rows, driftOptions(5)); len(report) != verdict.MaxDriftSeries {
		t.Fatalf("%d rows at the cap, want %d", len(report), verdict.MaxDriftSeries)
	}
	// Another day of a series it has is no new series; one more vendor is.
	rows = append(rows, driftRow("q0", core.EvalBoolean, "fake-w1", "judge-1", 1, "", 1, 0, 1))
	driftReport(t, rows, driftOptions(5))
	rows = append(rows, driftRow("q0", core.EvalBoolean, "fake-w2", "judge-2", 0, "", 1, 0, 1))
	if report, err := verdict.Drift(rows, driftOptions(5)); !errors.Is(err, verdict.ErrTooManySeries) || report != nil {
		t.Fatalf("over the cap: %d rows, err %v; want ErrTooManySeries", len(report), err)
	}
}
