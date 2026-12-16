// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evalgate_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// lone is baseRun with only its baseline, and min as the suite's gate.min.
func lone(min *float64) *core.EvalRun {
	r := baseRun()
	r.Candidates = r.Candidates[:1]
	r.Summary = &core.RunSummary{Candidates: r.Summary.Candidates[:1]}
	r.Specs.Suite.Gate.Min = min
	return r
}

// TestSentencesOfRuns: Verdicts words each verdict of a run as its sentence.
func TestSentencesOfRuns(t *testing.T) {
	regress := baseRun()
	regress.Summary = summary(regressing, regressing)
	few := baseRun()
	n := passing
	n.n = 4
	few.Summary = summary(n, n)
	wide := baseRun()
	w := nums{score: 0.9, lo: 0.6, hi: 1, d: -0.10, dlo: -0.30, dhi: 0.10, n: 6}
	wide.Summary = summary(w, w)
	cheaper := baseRun()
	cheaper.Summary.Candidates[1].GenCostPerItemUSD = 0.000092
	pricier := baseRun()
	pricier.Summary.Candidates[1].GenCostPerItemUSD = 0.00012
	even := baseRun()
	even.Summary.Candidates[1].GenCostPerItemUSD = 0.0001006 // 0.6% more: under 1%, left out
	noMin := baseRun()
	noMin.Specs.Suite.Gate.Min = nil
	for _, tc := range []struct {
		name string
		run  *core.EvalRun
		i    int
		want string
	}{
		{"baseline against min", baseRun(), 0, "variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500."},
		{"passed", baseRun(), 1, "model:small-2 passed: as good as variant:default (1.000 vs 1.000, +0.000; a drop of at most 0.050 is allowed)."},
		{"failed", regress, 1, "model:small-2 failed: 0.667 worse than variant:default (0.333 vs 1.000; a drop of at most 0.050 is allowed)."},
		{"too few", few, 1, "model:small-2 is undecided: only 4 cases were scored by both sides; the gate needs 6."},
		{"interval", wide, 1, "model:small-2 is undecided: the difference -0.100 [-0.300, +0.100] on 6 cases could still be a drop of more than 0.050; about 90 more cases would settle it."},
		{"cheaper", cheaper, 1, "model:small-2 passed: as good as variant:default (1.000 vs 1.000, +0.000; a drop of at most 0.050 is allowed). It costs 8% less per item."},
		{"pricier", pricier, 1, "model:small-2 passed: as good as variant:default (1.000 vs 1.000, +0.000; a drop of at most 0.050 is allowed). It costs 20% more per item."},
		{"under 1%", even, 1, "model:small-2 passed: as good as variant:default (1.000 vs 1.000, +0.000; a drop of at most 0.050 is allowed)."},
		{"lone, no min", lone(nil), 0, "variant:default has no result: the run has no other candidate to compare it with, and the suite sets no minimum score."},
		{"lone, min 0.8", lone(p(0.8)), 0, "variant:default is undecided: its score 1.000 [0.610, 1.000] could still be below the suite's min 0.800."},
		{"baseline, no min", noMin, 0, "variant:default is the baseline the other candidates are compared with."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := verdicts(t, nil, tc.run)[tc.i]
			if v.Sentence != tc.want {
				t.Errorf("sentence %q, want %q", v.Sentence, tc.want)
			}
			if got := evalgate.Sentence(v); got != v.Sentence {
				t.Errorf("Sentence %q, the verdict's %q", got, v.Sentence)
			}
		})
	}

	running := baseRun()
	running.Status = core.RunRunning
	for _, v := range verdicts(t, nil, running) {
		if !strings.HasSuffix(v.Sentence, " is undecided: the run is still running.") {
			t.Errorf("running: %q", v.Sentence)
		}
	}
	cheaper.Summary.Candidates[1].Generated = 0
	if s := verdicts(t, nil, cheaper)[1].Sentence; strings.Contains(s, "costs") {
		t.Errorf("nothing generated: %q", s)
	}
}

func TestSentenceWordings(t *testing.T) {
	until := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	blocked := func(against string, r core.VerdictReason) core.RunVerdict {
		r.Effect = core.EffectBlocks
		return core.RunVerdict{Candidate: "variant:concise", Against: against, Baseline: "stable",
			Result: core.RunResultUndecided, Reasons: []core.VerdictReason{r}}
	}
	share, two, ten := 0.1, 2, 10
	for _, tc := range []struct {
		v    core.RunVerdict
		want string
	}{
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunPausedDailyCap, Until: &until}), "the run is paused by the daily test cap until 2026-11-27 00:00 UTC."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunPaused, Text: "the run is paused"}), "the run is paused."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunCapReached}), "the run reached its spending cap before it finished."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunStopped, Why: "person"}), "the run was stopped (person)."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunStopped}), "the run was stopped."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunFailed, Text: "the run failed"}), "the run failed."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonRunStatus, Why: "queued", Text: "the run is queued"}), "the run is queued."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonImportedRun}), "the run is imported, and imported scores never decide a result."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonBaselineImported, Candidate: "recorded:r1/x"}), "the baseline recorded:r1/x is an imported run, and imported scores never decide a result."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonWrongSplit, Split: "dev", WantSplit: "holdout"}), "the run is on the dev split, and the result reads the holdout split."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonNoSuite}), "the run has no suite, so there are no checks to read."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonNoScoreCounts}), "no score counts: no judge is trusted yet and the suite has no code check."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonNoSummary}), "the run has no numbers yet."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonGraderErrors, Candidate: "stable", Count: &two, Of: &ten, Limit: &share}), "the checks could not score 2 of 10 items of stable, more than the 10% allowed."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonGenerationErrors, Candidate: "stable", Count: &two, Of: &ten, Limit: &share}), "stable failed to answer 2 of 10 items, more than the 10% allowed."},
		{blocked("baseline", core.VerdictReason{Code: core.ReasonGenerationErrors, Candidate: "stable", Count: &two, Of: &ten, Limit: p(0.125)}), "stable failed to answer 2 of 10 items, more than the 12.5% allowed."},
		{blocked("min", core.VerdictReason{Code: core.ReasonTooFewCases, Count: &two, Limit: p(20)}), "only 2 cases were scored; the gate needs 20."},
	} {
		if got := evalgate.Sentence(tc.v); got != "variant:concise is undecided: "+tc.want {
			t.Errorf("%s: %q, want %q", tc.v.Reasons[0].Code, got, "variant:concise is undecided: "+tc.want)
		}
	}

	failed := func(r core.VerdictReason) core.RunVerdict {
		r.Effect = core.EffectFails
		return core.RunVerdict{Candidate: "variant:concise", Against: core.AgainstBaseline, Baseline: "stable", Result: core.RunResultFailed,
			Score: p(0.41), Low: p(0.30), High: p(0.48), Min: p(0.5), Reasons: []core.VerdictReason{r}}
	}
	for _, tc := range []struct {
		v    core.RunVerdict
		want string
	}{
		{failed(core.VerdictReason{Code: core.ReasonScoreVsMin, Value: p(0.41), Limit: p(0.5)}), "its score 0.410 [0.300, 0.480] is below the suite's min 0.500."},
		{failed(core.VerdictReason{Code: core.ReasonCostOver, Value: p(0.0031), Limit: p(0.002)}), "its cost per item $0.0031 is above the limit $0.002."},
		{failed(core.VerdictReason{Code: core.ReasonLatencyOver, Value: p(800), Limit: p(500)}), "its p95 latency 800 ms is above the limit 500 ms."},
		{failed(core.VerdictReason{Code: core.ReasonLimitsNotMeasured}), "it did not clear the suite's bar."},
	} {
		if got := evalgate.Sentence(tc.v); got != "variant:concise failed: "+tc.want {
			t.Errorf("%s: %q, want %q", tc.v.Reasons[0].Code, got, "variant:concise failed: "+tc.want)
		}
	}
}

// TestSentencesOfGateShapes: the run shapes the gate's own tests build read as the right sentence for both sides, the
// baseline's own limits and a candidate below the suite's min included.
func TestSentencesOfGateShapes(t *testing.T) {
	cost := baseRun()
	cost.Specs.Suite.Gate.MaxCostUSD = 0.00005
	belowMin := baseRun()
	low := nums{score: 0.3, lo: 0.1, hi: 0.45, d: 0, dlo: -0.04, dhi: 0.04, n: 6}
	belowMin.Summary = summary(low, low)
	unsettledMin := baseRun()
	mid := nums{score: 0.6, lo: 0.45, hi: 0.8, d: 0, dlo: -0.02, dhi: 0.02, n: 6}
	unsettledMin.Summary = summary(mid, mid)
	resume := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	paused := baseRun()
	paused.Status, paused.StopReason, paused.ResumeAt = core.RunPaused, core.StopDailyCap, &resume
	imported := baseRun()
	imported.Kind = core.RunKindImport
	loneRunning := lone(nil)
	loneRunning.Status = core.RunRunning
	noDrop := baseRun()
	noDrop.Specs.Suite.Gate.MaxDrop = 0
	tie := baseRun()
	tie.Specs.Suite.Gate.MaxDrop = 0
	level := nums{score: 1, lo: 0.610, hi: 1, d: 0, dlo: -0.04, dhi: 0.04, n: 6}
	tie.Summary = summary(level, level)
	for _, tc := range []struct {
		name string
		run  *core.EvalRun
		want []string
	}{
		{"cost over on both sides", cost, []string{
			"variant:default failed: its cost per item $0.0001 is above the limit $0.00005.",
			"model:small-2 failed: its cost per item $0.0001 is above the limit $0.00005.",
		}},
		{"candidate below min", belowMin, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500.",
			"model:small-2 failed: its score 0.300 [0.100, 0.450] is below the suite's min 0.500.",
		}},
		{"min not settled", unsettledMin, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500.",
			"model:small-2 is undecided: its score 0.600 [0.450, 0.800] could still be below the suite's min 0.500.",
		}},
		{"daily cap", paused, []string{
			"variant:default is undecided: the run is paused by the daily test cap until 2026-11-27 00:00 UTC.",
			"model:small-2 is undecided: the run is paused by the daily test cap until 2026-11-27 00:00 UTC.",
		}},
		{"imported", imported, []string{
			"variant:default is undecided: the run is imported, and imported scores never decide a result.",
			"model:small-2 is undecided: the run is imported, and imported scores never decide a result.",
		}},
		{"lone and running, no min", loneRunning, []string{
			"variant:default has no result: the run has no other candidate to compare it with, and the suite sets no minimum score.",
		}},
		{"no drop allowed, passed", noDrop, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500.",
			"model:small-2 passed: as good as variant:default (1.000 vs 1.000, +0.000; this suite's gate allows no drop).",
		}},
		{"no drop allowed, a tie", tie, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500.",
			"model:small-2 is undecided: the difference +0.000 [-0.040, +0.040] on 6 cases could still be a drop, and this suite's gate allows no drop; more cases will not settle a tie: allow a small drop with max_drop in the suite's gate, such as 0.02.",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs := verdicts(t, nil, tc.run)
			if len(vs) != len(tc.want) {
				t.Fatalf("%d verdicts, want %d", len(vs), len(tc.want))
			}
			for i, v := range vs {
				if v.Sentence != tc.want[i] {
					t.Errorf("%s: sentence %q, want %q", v.Candidate, v.Sentence, tc.want[i])
				}
			}
		})
	}
}

// TestSentencesOfAGateThatAllowsNoDrop: a gate with max_drop 0 says so in words, passed, failed and undecided, and a tie
// that more cases cannot settle says to allow a small drop.
func TestSentencesOfAGateThatAllowsNoDrop(t *testing.T) {
	zero := 0.0
	vs := func(result string, score, baseScore, d, dlo, dhi float64, needMore int, reasons ...core.VerdictReason) core.RunVerdict {
		return core.RunVerdict{Candidate: "model:small-2", Against: core.AgainstBaseline, Baseline: "variant:default", Result: result,
			Score: p(score), BaselineScore: p(baseScore), Diff: p(d), DiffLow: p(dlo), DiffHigh: p(dhi), MaxDrop: &zero, N: 40,
			NeedMore: needMore, Reasons: reasons}
	}
	fails := core.VerdictReason{Code: core.ReasonDiff, Effect: core.EffectFails, Value: p(-0.05)}
	for _, tc := range []struct {
		name string
		v    core.RunVerdict
		want string
	}{
		{"passed", vs(core.RunResultPassed, 0.92, 0.9, 0.02, 0.005, 0.035, 0),
			"model:small-2 passed: as good as variant:default (0.920 vs 0.900, +0.020; this suite's gate allows no drop)."},
		{"failed", vs(core.RunResultFailed, 0.85, 0.9, -0.05, -0.08, -0.02, 0, fails),
			"model:small-2 failed: 0.050 worse than variant:default (0.850 vs 0.900; this suite's gate allows no drop)."},
		{"undecided, more cases settle it", vs(core.RunResultUndecided, 0.91, 0.9, 0.01, -0.02, 0.04, 120),
			"model:small-2 is undecided: the difference +0.010 [-0.020, +0.040] on 40 cases could still be a drop, and this suite's gate allows no drop; about 120 more cases would settle it."},
		{"undecided tie", vs(core.RunResultUndecided, 0.9, 0.9, 0, -0.03, 0.03, 0),
			"model:small-2 is undecided: the difference +0.000 [-0.030, +0.030] on 40 cases could still be a drop, and this suite's gate allows no drop; more cases will not settle a tie: allow a small drop with max_drop in the suite's gate, such as 0.02."},
	} {
		if got := evalgate.Sentence(tc.v); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSentenceOfANoDropGateCallsOnlyATieATie: under a gate with max_drop 0, a candidate ahead of its baseline whose
// interval is skewed below 0 gets no estimate of more cases from the gate either (the interval's half width is under
// its gap), and it is not a tie: the sentence says it could still be a drop, and gives no advice about a tie.
func TestSentenceOfANoDropGateCallsOnlyATieATie(t *testing.T) {
	run := baseRun()
	run.Specs.Suite.Gate.MaxDrop = 0
	ahead := nums{score: 1, lo: 0.610, hi: 1, d: 0.02, dlo: -0.005, dhi: 0.03, n: 40}
	run.Summary = summary(ahead, ahead)
	vs := verdicts(t, nil, run)
	if len(vs) != 2 {
		t.Fatalf("got %d verdicts, want 2", len(vs))
	}
	v := vs[1]
	if v.Result != core.RunResultUndecided || v.NeedMore != 0 {
		t.Fatalf("got result %s with need_more %d, want undecided with 0", v.Result, v.NeedMore)
	}
	want := "model:small-2 is undecided: the difference +0.020 [-0.005, +0.030] on 40 cases could still be a drop, and this suite's gate allows no drop."
	if v.Sentence != want {
		t.Errorf("sentence %q, want %q", v.Sentence, want)
	}
}

// TestSentenceOfANoDropGateKnowsATieWithRounding: a tie whose mean keeps a float's rounding (0.1 + 0.2 - 0.3 is not 0)
// is still a tie, whatever the gate estimates for it: more cases will not settle it.
func TestSentenceOfANoDropGateKnowsATieWithRounding(t *testing.T) {
	a, b, c := 0.1, 0.2, 0.3
	run := baseRun()
	run.Specs.Suite.Gate.MaxDrop = 0
	level := nums{score: 1, lo: 0.610, hi: 1, d: a + b - c, dlo: -0.03, dhi: 0.03, n: 40}
	run.Summary = summary(level, level)
	vs := verdicts(t, nil, run)
	if len(vs) != 2 || vs[1].Result != core.RunResultUndecided {
		t.Fatalf("got %+v, want 2 verdicts, the candidate's undecided", vs)
	}
	want := "model:small-2 is undecided: the difference +0.000 [-0.030, +0.030] on 40 cases could still be a drop, and this suite's gate allows no drop; more cases will not settle a tie: allow a small drop with max_drop in the suite's gate, such as 0.02."
	if vs[1].Sentence != want {
		t.Errorf("sentence %q, want %q", vs[1].Sentence, want)
	}
}

// TestSentenceOfADropGateKeepsItsWords: a gate with max_drop above 0 reads as it did before a gate with no drop had words
// of its own, a candidate exactly at the line it must clear (so no estimate of more cases) and one on the code checks
// included: no tie advice, no "allows no drop".
func TestSentenceOfADropGateKeepsItsWords(t *testing.T) {
	drop := 0.05
	vs := func(result string, d, dlo, dhi float64, needMore int, measure string, reasons ...core.VerdictReason) core.RunVerdict {
		return core.RunVerdict{Candidate: "model:small-2", Against: core.AgainstBaseline, Baseline: "variant:default", Result: result,
			Measure: measure, Score: p(0.9 + d), BaselineScore: p(0.9), Diff: p(d), DiffLow: p(dlo), DiffHigh: p(dhi), MaxDrop: &drop,
			N: 40, NeedMore: needMore, Reasons: reasons}
	}
	fails := core.VerdictReason{Code: core.ReasonDiff, Effect: core.EffectFails, Value: p(-0.1)}
	for _, tc := range []struct {
		name string
		v    core.RunVerdict
		want string
	}{
		{"at the line", vs(core.RunResultUndecided, -0.05, -0.08, -0.02, 0, core.MeasureScore),
			"model:small-2 is undecided: the difference -0.050 [-0.080, -0.020] on 40 cases could still be a drop of more than 0.050."},
		{"a tie", vs(core.RunResultUndecided, 0, -0.06, 0.06, 0, core.MeasureScore),
			"model:small-2 is undecided: the difference +0.000 [-0.060, +0.060] on 40 cases could still be a drop of more than 0.050."},
		{"on the code checks", vs(core.RunResultUndecided, 0, -0.06, 0.06, 0, core.MeasureCodeScore),
			"model:small-2 is undecided: the difference +0.000 [-0.060, +0.060] on 40 cases could still be a drop of more than 0.050 on the code checks."},
		{"passed", vs(core.RunResultPassed, 0, -0.01, 0.01, 0, core.MeasureScore),
			"model:small-2 passed: as good as variant:default (0.900 vs 0.900, +0.000; a drop of at most 0.050 is allowed)."},
		{"failed", vs(core.RunResultFailed, -0.1, -0.13, -0.07, 0, core.MeasureScore, fails),
			"model:small-2 failed: 0.100 worse than variant:default (0.800 vs 0.900; a drop of at most 0.050 is allowed)."},
	} {
		if got := evalgate.Sentence(tc.v); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSentenceOfANoDropTieOnTheCodeChecks: a tie under a gate with no drop that read the code checks says so where the
// difference is.
func TestSentenceOfANoDropTieOnTheCodeChecks(t *testing.T) {
	zero := 0.0
	v := core.RunVerdict{Candidate: "model:small-2", Against: core.AgainstBaseline, Baseline: "variant:default",
		Result: core.RunResultUndecided, Measure: core.MeasureCodeScore, Score: p(0.9), BaselineScore: p(0.9), Diff: p(0),
		DiffLow: p(-0.03), DiffHigh: p(0.03), MaxDrop: &zero, N: 40}
	want := "model:small-2 is undecided: the difference +0.000 [-0.030, +0.030] on 40 cases on the code checks could still be a drop, and this suite's gate allows no drop; more cases will not settle a tie: allow a small drop with max_drop in the suite's gate, such as 0.02."
	if got := evalgate.Sentence(v); got != want {
		t.Errorf("sentence %q, want %q", got, want)
	}
}

// TestSentenceKeepsTheGateLines: wording a verdict changes none of its fields; each reason keeps the gate's own text.
func TestSentenceKeepsTheGateLines(t *testing.T) {
	regress := baseRun()
	regress.Summary = summary(regressing, regressing)
	for _, run := range []*core.EvalRun{baseRun(), regress, lone(nil)} {
		for _, v := range verdicts(t, nil, run) {
			before := texts(v.Reasons)
			bare := v
			bare.Sentence = ""
			if got := evalgate.Sentence(bare); got != v.Sentence {
				t.Errorf("%s: Sentence of the bare verdict %q, the verdict's %q", v.Candidate, got, v.Sentence)
			}
			if got := texts(v.Reasons); !slices.Equal(got, before) {
				t.Errorf("%s: reasons %q after Sentence, were %q", v.Candidate, got, before)
			}
			for _, r := range v.Reasons {
				if strings.HasSuffix(r.Text, ".") {
					t.Errorf("%s: gate line %q ends with a full stop: the sentence's wording leaked into it", v.Candidate, r.Text)
				}
			}
		}
	}
}

// TestSentencesOnTheCodeChecks: while the judge does not count, the gate reads the code score, and each sentence that
// states a score or a difference says it is on the code checks; with the judge at gate, the same run says nothing of it.
func TestSentencesOnTheCodeChecks(t *testing.T) {
	failing := judgeRun()
	failing.Summary = summary(passing, regressing)
	wide := judgeRun()
	wide.Summary = summary(passing, nums{score: 0.9, lo: 0.6, hi: 1, d: -0.10, dlo: -0.30, dhi: 0.10, n: 6})
	belowMin := judgeRun()
	belowMin.Summary = summary(passing, nums{score: 0.3, lo: 0.1, hi: 0.45, d: 0, dlo: -0.04, dhi: 0.04, n: 6})
	unsettled := judgeRun()
	unsettled.Summary = summary(passing, nums{score: 0.6, lo: 0.45, hi: 0.8, d: 0, dlo: -0.02, dhi: 0.02, n: 6})
	for _, tc := range []struct {
		name string
		run  *core.EvalRun
		want []string
	}{
		{"passed", judgeRun(), []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500 on the code checks.",
			"model:small-2 passed: as good as variant:default on the code checks (1.000 vs 1.000, +0.000; a drop of at most 0.050 is allowed).",
		}},
		{"failed", failing, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500 on the code checks.",
			"model:small-2 failed: 0.667 worse than variant:default on the code checks (0.333 vs 1.000; a drop of at most 0.050 is allowed).",
		}},
		{"interval", wide, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500 on the code checks.",
			"model:small-2 is undecided: the difference -0.100 [-0.300, +0.100] on 6 cases could still be a drop of more than 0.050 on the code checks; about 90 more cases would settle it.",
		}},
		{"below min", belowMin, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500 on the code checks.",
			"model:small-2 failed: its score 0.300 [0.100, 0.450] is below the suite's min 0.500 on the code checks.",
		}},
		{"min not settled", unsettled, []string{
			"variant:default passed: its score 1.000 [0.610, 1.000] clears the suite's min 0.500 on the code checks.",
			"model:small-2 is undecided: its score 0.600 [0.450, 0.800] could still be below the suite's min 0.500 on the code checks.",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs := verdicts(t, nil, tc.run)
			if len(vs) != len(tc.want) {
				t.Fatalf("%d verdicts, want %d", len(vs), len(tc.want))
			}
			for i, v := range vs {
				if v.Measure != core.MeasureCodeScore || v.Sentence != tc.want[i] {
					t.Errorf("%s: measure %q, sentence %q, want code_score and %q", v.Candidate, v.Measure, v.Sentence, tc.want[i])
				}
			}
		})
	}

	// The judge at gate counts: the full score is read, and the sentence is the plain one.
	counted := verdicts(t, &fakeStore{cals: gateCal(core.JudgeGate, "")}, judgeRun())
	for _, v := range counted {
		if v.Measure != core.MeasureScore || strings.Contains(v.Sentence, "code checks") {
			t.Errorf("%s with the judge at gate: measure %q, sentence %q", v.Candidate, v.Measure, v.Sentence)
		}
	}
	// A blocked verdict on the code checks says only what blocks it.
	running := judgeRun()
	running.Status = core.RunRunning
	for _, v := range verdicts(t, nil, running) {
		if v.Sentence != v.Candidate+" is undecided: the run is still running." {
			t.Errorf("running on the code checks: %q", v.Sentence)
		}
	}
}
