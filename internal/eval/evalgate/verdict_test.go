// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evalgate_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

func verdicts(t *testing.T, st core.Store, run *core.EvalRun) []core.RunVerdict {
	t.Helper()
	if st == nil {
		st = &fakeStore{}
	}
	vs, err := evalgate.Verdicts(context.Background(), st, run)
	if err != nil {
		t.Fatalf("Verdicts: %v", err)
	}
	return vs
}

func texts(rs []core.VerdictReason) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Text)
	}
	return out
}

// firstWith answers the first reason of code, or nil.
func firstWith(rs []core.VerdictReason, code string) *core.VerdictReason {
	if i := slices.IndexFunc(rs, func(r core.VerdictReason) bool { return r.Code == code }); i >= 0 {
		return &rs[i]
	}
	return nil
}

func TestVerdictsPassAgainstBaseline(t *testing.T) {
	vs := verdicts(t, nil, baseRun())
	if len(vs) != 2 {
		t.Fatalf("%d verdicts, want one per candidate", len(vs))
	}
	b, c := vs[0], vs[1]
	if b.Candidate != base || b.Role != core.SideBaseline || b.Against != core.AgainstMin || b.Result != core.RunResultPassed ||
		b.N != 6 || *b.Score != 1 || *b.Low != 0.610 || *b.Min != 0.5 {
		t.Errorf("baseline verdict %+v", b)
	}
	if c.Candidate != cand || c.Role != core.SideCandidate || c.Against != core.AgainstBaseline || c.Baseline != base ||
		c.Result != core.RunResultPassed || c.Measure != core.MeasureScore || c.N != 6 || c.MinN != 6 ||
		*c.Diff != 0 || *c.MaxDrop != 0.05 || *c.CostPerItemUSD != 0.0001 || *c.LatencyP95MS != 200 || *c.BaselineScore != 1 {
		t.Errorf("candidate verdict %+v", c)
	}
	for _, v := range vs {
		if v.Sentence != evalgate.Sentence(v) || v.Sentence == "" {
			t.Errorf("%s: sentence %q, want its Sentence", v.Candidate, v.Sentence)
		}
	}
}

// TestVerdictsMatchGate: a candidate's verdict is the gate's answer, line for line.
func TestVerdictsMatchGate(t *testing.T) {
	atGate := &fakeStore{cals: gateCal(core.JudgeGate, "")}
	cost := baseRun()
	cost.Specs.Suite.Gate.MaxCostUSD = 0.00005
	running := baseRun()
	running.Status = core.RunRunning
	dev := baseRun()
	dev.Split = core.SplitDev
	none := baseRun()
	none.Summary = nil
	regress := baseRun()
	regress.Summary = summary(regressing, regressing)
	few := baseRun()
	n := passing
	n.n = 4
	few.Summary = summary(n, n)
	defaults := baseRun()
	defaults.Specs.Suite.Gate = core.GateSpec{}
	for _, tc := range []struct {
		name string
		st   core.Store
		run  *core.EvalRun
	}{
		{"pass", nil, baseRun()}, {"regress", nil, regress}, {"few", nil, few}, {"defaults", nil, defaults},
		{"judge uncalibrated", nil, judgeRun()}, {"judge at gate", atGate, judgeRun()},
		{"cost", nil, cost}, {"running", nil, running}, {"dev split", nil, dev}, {"no summary", nil, none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.st
			if st == nil {
				st = &fakeStore{}
			}
			d := decide(t, st, tc.run)
			v := verdicts(t, st, tc.run)[1]
			if got := texts(v.Reasons); !slices.Equal(got, d.Reasons) {
				t.Errorf("verdict reasons %q, gate reasons %q", got, d.Reasons)
			}
			wantResult := map[string]string{core.GatePass: core.RunResultPassed, core.GateRegression: core.RunResultFailed,
				core.GateUndecided: core.RunResultUndecided}[d.Answer]
			if v.Result != wantResult || v.NeedMore != d.NeedMore {
				t.Errorf("verdict %s need %d, gate %s need %d", v.Result, v.NeedMore, d.Answer, d.NeedMore)
			}
		})
	}
}

// TestVerdictsMatchGateEveryCase: the runs the gate's own tests build give the same lines and answer as a verdict.
func TestVerdictsMatchGateEveryCase(t *testing.T) {
	resume := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	runs := map[string]func() (*fakeStore, *core.EvalRun){
		"min": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			low := nums{score: 0.3, lo: 0.1, hi: 0.45, d: 0, dlo: -0.04, dhi: 0.04, n: 6}
			r.Summary = summary(low, low)
			return nil, r
		},
		"interval gap 0": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			n := nums{score: 0.9, lo: 0.6, hi: 1, d: -0.05, dlo: -0.25, dhi: 0.15, n: 6}
			r.Summary = summary(n, n)
			return nil, r
		},
		"advisory": func() (*fakeStore, *core.EvalRun) {
			return &fakeStore{cals: gateCal(core.JudgeAdvisory, "model judge-1 changed")}, judgeRun()
		},
		"no code scorer": func() (*fakeStore, *core.EvalRun) {
			r := judgeRun()
			r.Specs.Suite.Scorers = r.Specs.Suite.Scorers[1:]
			r.Summary.CodeDiffs = nil
			return nil, r
		},
		"grader errors": func() (*fakeStore, *core.EvalRun) {
			r := judgeRun()
			r.Summary = summary(passing, passing)
			r.Summary.Candidates[1].GraderErrors = 1
			return &fakeStore{cals: gateCal(core.JudgeGate, "")}, r
		},
		"generation errors": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Summary.Candidates[0].Errors = 1
			return nil, r
		},
		"latency": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Specs.Suite.Gate.MaxLatencyMS = 500
			r.Summary.Candidates[1].LatencyP95MS = 800
			return nil, r
		},
		"not measured": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Specs.Suite.Gate.MaxCostUSD, r.Specs.Suite.Gate.MaxLatencyMS = 0.001, 500
			r.Summary.Candidates[1].Generated = 0
			return nil, r
		},
		"paused by the daily cap": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Status, r.StopReason, r.ResumeAt = core.RunPaused, core.StopDailyCap, &resume
			return nil, r
		},
		"cap reached": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Status, r.StopReason = core.RunStopped, core.StopBudget
			return nil, r
		},
		"failed": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Status = core.RunFailed
			return nil, r
		},
		"imported": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Kind = core.RunKindImport
			return nil, r
		},
		"no suite": func() (*fakeStore, *core.EvalRun) {
			r := baseRun()
			r.Specs.Suite = nil
			return nil, r
		},
		"no code diff": func() (*fakeStore, *core.EvalRun) {
			r := judgeRun()
			r.Summary.CodeDiffs = nil
			return nil, r
		},
	}
	for name, build := range runs {
		t.Run(name, func(t *testing.T) {
			st, r := build()
			if st == nil {
				st = &fakeStore{}
			}
			d := decide(t, st, r)
			v := verdicts(t, st, r)[1]
			if got := texts(v.Reasons); !slices.Equal(got, d.Reasons) {
				t.Errorf("verdict reasons %q, gate reasons %q", got, d.Reasons)
			}
			wantResult := map[string]string{core.GatePass: core.RunResultPassed, core.GateRegression: core.RunResultFailed,
				core.GateUndecided: core.RunResultUndecided}[d.Answer]
			if v.Result != wantResult || v.NeedMore != d.NeedMore {
				t.Errorf("verdict %s need %d, gate %s need %d", v.Result, v.NeedMore, d.Answer, d.NeedMore)
			}
			// What blocks or fails matches the answer.
			blocks, fails := countOf(v.Reasons, core.EffectBlocks), countOf(v.Reasons, core.EffectFails)
			switch v.Result {
			case core.RunResultPassed:
				if blocks+fails > 0 {
					t.Errorf("passed with %d lines that block and %d that fail: %+v", blocks, fails, v.Reasons)
				}
			case core.RunResultFailed:
				if blocks > 0 || fails == 0 {
					t.Errorf("failed with %d lines that block and %d that fail: %+v", blocks, fails, v.Reasons)
				}
			}
		})
	}
}

func countOf(rs []core.VerdictReason, effect string) int {
	n := 0
	for _, r := range rs {
		if r.Effect == effect {
			n++
		}
	}
	return n
}

func TestVerdictFailedOnTheDiff(t *testing.T) {
	r := baseRun()
	r.Summary = summary(regressing, regressing)
	c := verdicts(t, nil, r)[1]
	if c.Result != core.RunResultFailed || *c.Score != 0.333 || *c.BaselineScore != 1 {
		t.Errorf("verdict %+v, want failed at 0.333 against 1", c)
	}
	if d := firstWith(c.Reasons, core.ReasonDiff); d == nil || d.Effect != core.EffectFails || *d.Value != -0.667 || *d.Limit != 0.05 {
		t.Errorf("diff reason %+v, want effect fails, value -0.667, limit 0.05", c.Reasons)
	}
	// The score of 0.333 [0.097, 0.700] is not below min 0.5 for sure: its line explains, it does not fail.
	if m := firstWith(c.Reasons, core.ReasonScoreVsMin); m == nil || m.Effect != core.EffectInfo {
		t.Errorf("min reason %+v, want effect info", m)
	}
}

func TestVerdictFailedOnTheMin(t *testing.T) {
	r := baseRun()
	low := nums{score: 0.3, lo: 0.1, hi: 0.45, d: 0, dlo: -0.04, dhi: 0.04, n: 6}
	r.Summary = summary(low, low)
	c := verdicts(t, nil, r)[1]
	if c.Result != core.RunResultFailed {
		t.Errorf("verdict %+v, want failed", c)
	}
	if m := firstWith(c.Reasons, core.ReasonScoreVsMin); m == nil || m.Effect != core.EffectFails || *m.Value != 0.3 || *m.Limit != 0.5 {
		t.Errorf("min reason %+v, want effect fails, value 0.3, limit 0.5", m)
	}
	if d := firstWith(c.Reasons, core.ReasonDiff); d == nil || d.Effect != core.EffectInfo {
		t.Errorf("diff reason %+v, want effect info", d)
	}
}

func TestVerdictUndecided(t *testing.T) {
	r := baseRun()
	n := passing
	n.n = 4
	r.Summary = summary(n, n)
	c := verdicts(t, nil, r)[1]
	few := firstWith(c.Reasons, core.ReasonTooFewCases)
	if c.Result != core.RunResultUndecided || c.NeedMore < 2 || few == nil || few.Effect != core.EffectBlocks ||
		*few.Count != 4 || *few.Limit != 6 {
		t.Errorf("too few: %+v", c)
	}

	r = baseRun()
	wide := nums{score: 0.9, lo: 0.6, hi: 1, d: -0.10, dlo: -0.30, dhi: 0.10, n: 6}
	r.Summary = summary(wide, wide)
	c = verdicts(t, nil, r)[1]
	if c.Result != core.RunResultUndecided || c.NeedMore != 90 || *c.Diff != -0.10 || *c.DiffLow != -0.30 || *c.DiffHigh != 0.10 {
		t.Errorf("interval: %+v", c)
	}
	if slices.ContainsFunc(c.Reasons, func(r core.VerdictReason) bool { return r.Effect != core.EffectInfo }) {
		t.Errorf("interval: reasons %+v, want only info lines", c.Reasons)
	}

	r = baseRun()
	r.Status = core.RunRunning
	for _, v := range verdicts(t, nil, r) {
		if v.Result != core.RunResultUndecided || v.Reasons[0].Code != core.ReasonRunRunning || v.Reasons[0].Effect != core.EffectBlocks {
			t.Errorf("running: %+v", v)
		}
	}
}

func TestVerdictWithoutBaseline(t *testing.T) {
	// A lone candidate and no min: no bar.
	r := baseRun()
	r.Candidates = r.Candidates[:1]
	r.Summary = &core.RunSummary{Candidates: r.Summary.Candidates[:1]}
	r.Specs.Suite.Gate.Min = nil
	vs := verdicts(t, nil, r)
	if len(vs) != 1 || vs[0].Against != core.AgainstNone || vs[0].Result != core.RunResultUndecided || vs[0].Role != core.SideBaseline {
		t.Fatalf("lone, no min: %+v", vs)
	}
	if last := vs[0].Reasons[len(vs[0].Reasons)-1]; last.Code != core.ReasonNoBar || last.Effect != core.EffectBlocks {
		t.Errorf("lone, no min: last reason %+v, want no_bar blocks", last)
	}
	if firstWith(vs[0].Reasons, core.ReasonNoCandidate) != nil {
		t.Errorf("lone, no min: a verdict carries no_candidate: %+v", vs[0].Reasons)
	}
	// It still reads its own score, on its cases.
	if v := vs[0]; v.Measure != core.MeasureScore || v.N != 6 || *v.Score != 1 || v.Min != nil || v.MaxDrop != nil || v.Baseline != "" {
		t.Errorf("lone, no min: %+v", v)
	}

	// The same lone candidate with a min: judged on its own score.
	r.Specs.Suite.Gate.Min = p(0.5)
	v := verdicts(t, nil, r)[0]
	if v.Against != core.AgainstMin || v.Result != core.RunResultPassed || *v.Min != 0.5 || v.N != 6 {
		t.Errorf("lone, min 0.5: %+v", v)
	}
	if got := texts(v.Reasons); !slices.Equal(got, []string{"variant:default 1.000 [0.610, 1.000], min 0.500"}) {
		t.Errorf("lone, min 0.5: reasons %q", got)
	}
	r.Specs.Suite.Gate.Min = p(0.8)
	v = verdicts(t, nil, r)[0]
	if m := firstWith(v.Reasons, core.ReasonScoreVsMin); v.Result != core.RunResultUndecided || m == nil ||
		m.Effect != core.EffectInfo || *m.Value != 1 || *m.Limit != 0.8 {
		t.Errorf("lone, min 0.8: %+v", v)
	}
	// An interval across min asks for more cases: h 0.2, gap 0.1, so ceil(6 * 4) - 6.
	r.Summary.Candidates[0].Score, r.Summary.Candidates[0].Low, r.Summary.Candidates[0].High = p(0.7), p(0.5), p(0.9)
	r.Specs.Suite.Gate.Min = p(0.6)
	if v := verdicts(t, nil, r)[0]; v.Result != core.RunResultUndecided || v.NeedMore != 18 {
		t.Errorf("lone, 0.700 [0.500, 0.900] against min 0.6: %s, NeedMore %d, want undecided and 18", v.Result, v.NeedMore)
	}

	// The baseline of a run with others, and no min.
	r = baseRun()
	r.Specs.Suite.Gate.Min = nil
	b := verdicts(t, nil, r)[0]
	if last := b.Reasons[len(b.Reasons)-1]; b.Against != core.AgainstNone || last.Code != core.ReasonIsBaseline || last.Effect != core.EffectInfo ||
		last.Text != "variant:default is the baseline: the other candidates are compared with it" {
		t.Errorf("baseline, no min: %+v", b)
	}
	if b.Result != core.RunResultUndecided || len(b.Reasons) != 1 {
		t.Errorf("baseline, no min: %+v, want undecided with is_baseline alone", b)
	}
}

// TestVerdictBaselineAgainstMin: the baseline held to min fails below it, waits on too few cases, and is held to the
// run's own blockers, its error shares and its limits.
func TestVerdictBaselineAgainstMin(t *testing.T) {
	r := baseRun()
	r.Summary.Candidates[0].Score, r.Summary.Candidates[0].Low, r.Summary.Candidates[0].High = p(0.3), p(0.1), p(0.45)
	b := verdicts(t, nil, r)[0]
	m := firstWith(b.Reasons, core.ReasonScoreVsMin)
	if b.Result != core.RunResultFailed || m == nil || m.Effect != core.EffectFails || m.Text != "variant:default 0.300 [0.100, 0.450], min 0.500" {
		t.Errorf("below min: %+v", b)
	}

	// n is the cases scored over the repeats, floored: 6 scored over 4 repeats is 1 case.
	r = baseRun()
	r.Repeats = 4
	b = verdicts(t, nil, r)[0]
	few := firstWith(b.Reasons, core.ReasonTooFewCases)
	if b.N != 1 || b.Result != core.RunResultUndecided || few == nil || few.Text != "1 cases scored, fewer than min_n 6" ||
		*few.Count != 1 || *few.Limit != 6 || b.NeedMore != 5 {
		t.Errorf("repeats 4: %+v", b)
	}

	// The code score's cases when the gate reads the code checks.
	r = judgeRun()
	r.Summary.Candidates[0].Scored, r.Summary.Candidates[0].CodeScored = 2, 6
	b = verdicts(t, nil, r)[0]
	if b.Measure != core.MeasureCodeScore || b.N != 6 || b.Result != core.RunResultPassed || b.Reasons[0].Code != core.ReasonCodeChecks {
		t.Errorf("code score: %+v", b)
	}

	// Its own generation errors block; its own cost fails.
	r = baseRun()
	r.Summary.Candidates[0].Errors = 1
	b = verdicts(t, nil, r)[0]
	if e := firstWith(b.Reasons, core.ReasonGenerationErrors); b.Result != core.RunResultUndecided || e == nil || e.Candidate != base {
		t.Errorf("generation errors: %+v", b)
	}
	r = baseRun()
	r.Specs.Suite.Gate.MaxCostUSD = 0.00005
	b = verdicts(t, nil, r)[0]
	if c := firstWith(b.Reasons, core.ReasonCostOver); b.Result != core.RunResultFailed || c == nil || c.Effect != core.EffectFails ||
		c.Candidate != base || *c.Value != 0.0001 || *c.Limit != 0.00005 {
		t.Errorf("cost: %+v", b)
	}

	// No summary blocks with a min and without one.
	for _, min := range []*float64{p(0.5), nil} {
		r = baseRun()
		r.Summary, r.Specs.Suite.Gate.Min = nil, min
		b = verdicts(t, nil, r)[0]
		if b.Result != core.RunResultUndecided || firstWith(b.Reasons, core.ReasonNoSummary) == nil || b.Score != nil {
			t.Errorf("no summary, min %v: %+v", min, b)
		}
	}

	// No score counts: nothing read, and nothing to hold to min.
	r = judgeRun()
	r.Specs.Suite.Scorers = r.Specs.Suite.Scorers[1:]
	b = verdicts(t, nil, r)[0]
	if b.Measure != "" || b.Score != nil || b.Low != nil || b.High != nil || b.Result != core.RunResultUndecided ||
		firstWith(b.Reasons, core.ReasonNoScoreCounts) == nil || firstWith(b.Reasons, core.ReasonScoreVsMin) != nil {
		t.Errorf("no score counts: %+v", b)
	}
	if c := verdicts(t, nil, r)[1]; c.Measure != "" || c.Score != nil || c.BaselineScore != nil {
		t.Errorf("no score counts, candidate: %+v", c)
	}
}

// TestVerdictReasonFields: each line carries the fields a page words it from.
func TestVerdictReasonFields(t *testing.T) {
	resume := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	r := baseRun()
	r.Status, r.StopReason, r.ResumeAt = core.RunPaused, core.StopDailyCap, &resume
	r.Split = core.SplitDev
	c := verdicts(t, nil, r)[1]
	if p := firstWith(c.Reasons, core.ReasonRunPausedDailyCap); p == nil || p.Until == nil || !p.Until.Equal(resume) {
		t.Errorf("paused: %+v", c.Reasons)
	}
	if s := firstWith(c.Reasons, core.ReasonWrongSplit); s == nil || s.Split != core.SplitDev || s.WantSplit != core.SplitHoldout {
		t.Errorf("split: %+v", c.Reasons)
	}

	r = baseRun()
	r.Status, r.StopReason = core.RunStopped, "person"
	if s := firstWith(verdicts(t, nil, r)[1].Reasons, core.ReasonRunStopped); s == nil || s.Why != "person" || s.Effect != core.EffectBlocks {
		t.Errorf("stopped: %+v", s)
	}

	r = judgeRun()
	r.Summary = summary(passing, passing)
	r.Summary.Candidates[1].GraderErrors = 2
	c = verdicts(t, &fakeStore{cals: gateCal(core.JudgeGate, "")}, r)[1]
	if g := firstWith(c.Reasons, core.ReasonGraderErrors); g == nil || g.Candidate != cand || *g.Count != 2 || *g.Of != 6 ||
		*g.Value != 2.0/6 || *g.Limit != 0.1 || g.Effect != core.EffectBlocks {
		t.Errorf("grader errors: %+v", c.Reasons)
	}

	adv := verdicts(t, &fakeStore{cals: gateCal(core.JudgeAdvisory, "kappa 0.41 below 0.6")}, judgeRun())[1]
	if j := firstWith(adv.Reasons, core.ReasonJudgeNotCounted); j == nil || j.JudgeStatus != core.JudgeAdvisory ||
		j.Why != "kappa 0.41 below 0.6" || j.Text != "judge helpful v2 is advisory (kappa 0.41 below 0.6): its scores are shown, not counted" {
		t.Errorf("advisory: %+v", j)
	}

	r = baseRun()
	r.Specs.Suite.Gate.MaxLatencyMS = 150
	if l := firstWith(verdicts(t, nil, r)[1].Reasons, core.ReasonLatencyOver); l == nil || l.Candidate != cand ||
		*l.Value != 200 || *l.Limit != 150 || l.Effect != core.EffectFails {
		t.Errorf("latency: %+v", l)
	}

	imported := &core.EvalRun{ID: "22222222-2222-4222-8222-222222222222", Kind: core.RunKindImport}
	recorded := "recorded:" + imported.ID + "/x"
	r = baseRun()
	r.Baseline = recorded
	r.Candidates[0] = core.Candidate{Kind: core.CandidateRecordedRun, Raw: recorded, RecordedRun: imported.ID, RecordedCandidate: "x"}
	st := &fakeStore{runs: map[string]*core.EvalRun{imported.ID: imported}}
	for _, v := range verdicts(t, st, r) {
		if b := firstWith(v.Reasons, core.ReasonBaselineImported); b == nil || b.Candidate != recorded || v.Result != core.RunResultUndecided {
			t.Errorf("%s: imported baseline %+v", v.Candidate, v.Reasons)
		}
	}
}

func TestVerdictCost(t *testing.T) {
	r := baseRun()
	r.Summary.Candidates[1].GenCostPerItemUSD = 0.000092
	c := verdicts(t, nil, r)[1]
	if *c.CostPerItemUSD != 0.000092 || *c.BaselineCostPerItemUSD != 0.0001 || *c.BaselineLatencyP95MS != 200 {
		t.Errorf("verdict %+v", c)
	}
	r.Summary.Candidates[1].Generated = 0
	if c := verdicts(t, nil, r)[1]; c.CostPerItemUSD != nil || c.LatencyP95MS != nil {
		t.Errorf("nothing generated: cost %v, p95 %v", c.CostPerItemUSD, c.LatencyP95MS)
	}
}

func TestVerdictJudgeNotCounted(t *testing.T) {
	c := verdicts(t, nil, judgeRun())[1]
	if c.Measure != core.MeasureCodeScore || c.Reasons[0].Code != core.ReasonCodeChecks || c.Result != core.RunResultPassed {
		t.Errorf("verdict %+v, want the code score read and passed", c)
	}
	r := firstWith(c.Reasons, core.ReasonJudgeNotCounted)
	if r == nil {
		t.Fatalf("reasons %+v, want judge_not_counted", c.Reasons)
	}
	if r.Judge != "helpful" || r.JudgeVersion != 2 || r.JudgeStatus != core.JudgeUncalibrated || r.Effect != core.EffectInfo {
		t.Errorf("judge reason %+v", r)
	}
}

func TestVerdictsNoneForCalibration(t *testing.T) {
	r := baseRun()
	r.Kind = core.RunKindCalibration
	if vs := verdicts(t, nil, r); vs != nil {
		t.Errorf("a calibration run answered %+v", vs)
	}
}

func TestVerdictsStoreError(t *testing.T) {
	boom := errors.New("connection reset")
	if _, err := evalgate.Verdicts(context.Background(), &fakeStore{calErr: boom}, judgeRun()); !errors.Is(err, boom) {
		t.Fatalf("Verdicts answered %v, want the store's error", err)
	}
}

func TestVerdictReasonsWellFormed(t *testing.T) {
	codes := []string{core.ReasonRunRunning, core.ReasonRunPausedDailyCap, core.ReasonRunPaused, core.ReasonRunCapReached,
		core.ReasonRunStopped, core.ReasonRunFailed, core.ReasonRunStatus, core.ReasonImportedRun, core.ReasonBaselineImported,
		core.ReasonWrongSplit, core.ReasonNoSuite, core.ReasonJudgeNotCounted, core.ReasonNoScoreCounts, core.ReasonNoSummary,
		core.ReasonGraderErrors, core.ReasonGenerationErrors, core.ReasonTooFewCases, core.ReasonCodeChecks, core.ReasonDiff,
		core.ReasonScoreVsMin, core.ReasonLimitsNotMeasured, core.ReasonCostOver, core.ReasonLatencyOver, core.ReasonNoBar,
		core.ReasonIsBaseline}
	effects := []string{core.EffectBlocks, core.EffectFails, core.EffectInfo}
	runs := []*core.EvalRun{baseRun(), judgeRun()}
	r := baseRun()
	r.Status, r.StopReason = core.RunStopped, "person"
	runs = append(runs, r)
	for _, run := range runs {
		for _, v := range verdicts(t, nil, run) {
			for _, reason := range v.Reasons {
				if !slices.Contains(codes, reason.Code) || !slices.Contains(effects, reason.Effect) || reason.Text == "" {
					t.Errorf("%s: reason %+v", v.Candidate, reason)
				}
				if strings.Contains(reason.Text, "c09") {
					t.Errorf("a reason names a case id: %q", reason.Text)
				}
			}
		}
	}
}

func TestHeadline(t *testing.T) {
	vs := verdicts(t, nil, baseRun())
	if h := evalgate.Headline(vs); h == nil || h.Candidate != cand {
		t.Errorf("Headline %+v, want the candidate's", h)
	}
	if h := evalgate.Headline(vs[:1]); h == nil || h.Candidate != base {
		t.Errorf("Headline of the baseline alone %+v", h)
	}
	if evalgate.Headline(nil) != nil {
		t.Error("Headline(nil) is not nil")
	}
}

// TestVerdictsEveryCandidate: in a run of three, every candidate that is not the baseline gets the gate's answer for
// that candidate, line for line, in the run's order; the baseline is held to min.
func TestVerdictsEveryCandidate(t *testing.T) {
	const other = "model:large-1"
	r := baseRun()
	r.Candidates = append(r.Candidates, core.Candidate{Kind: core.CandidateSettings, Raw: other, Override: &core.Settings{Model: "large-1"}})
	reg := summary(regressing, regressing)
	side := reg.Candidates[1]
	side.Candidate, side.LatencyP95MS = other, 300
	r.Summary.Candidates = append(r.Summary.Candidates, side)
	d, cd := reg.Diffs[0], reg.CodeDiffs[0]
	d.Candidate, cd.Candidate = other, other
	r.Summary.Diffs, r.Summary.CodeDiffs = append(r.Summary.Diffs, d), append(r.Summary.CodeDiffs, cd)

	vs := verdicts(t, nil, r)
	if len(vs) != 3 || vs[0].Candidate != base || vs[1].Candidate != cand || vs[2].Candidate != other {
		t.Fatalf("verdicts %+v, want %s, %s and %s in the run's order", vs, base, cand, other)
	}
	results := map[string]string{core.GatePass: core.RunResultPassed, core.GateRegression: core.RunResultFailed,
		core.GateUndecided: core.RunResultUndecided}
	for _, v := range vs[1:] {
		g, err := evalgate.DecideCandidate(context.Background(), &fakeStore{}, r, v.Candidate)
		if err != nil {
			t.Fatalf("DecideCandidate %s: %v", v.Candidate, err)
		}
		if got := texts(v.Reasons); !slices.Equal(got, g.Reasons) || v.Result != results[g.Answer] || v.NeedMore != g.NeedMore {
			t.Errorf("%s: verdict %s %q need %d, gate %s %q need %d", v.Candidate, v.Result, got, v.NeedMore, g.Answer, g.Reasons, g.NeedMore)
		}
		if v.Baseline != base || v.Against != core.AgainstBaseline {
			t.Errorf("%s: against %s %s, want the baseline %s", v.Candidate, v.Against, v.Baseline, base)
		}
	}
	if vs[1].Result != core.RunResultPassed || vs[2].Result != core.RunResultFailed || *vs[2].Score != 0.333 || *vs[2].LatencyP95MS != 300 {
		t.Errorf("candidates %+v and %+v, want passed and failed at 0.333", vs[1], vs[2])
	}
	if vs[0].Against != core.AgainstMin || vs[0].Result != core.RunResultPassed {
		t.Errorf("baseline %+v, want passed against min", vs[0])
	}
}

// TestDecideLinesUnchanged: the gate's lines stay word for word and in the order the gate has always written them.
func TestDecideLinesUnchanged(t *testing.T) {
	lone := baseRun()
	lone.Candidates = lone.Candidates[:1]
	lone.Summary = &core.RunSummary{Candidates: lone.Summary.Candidates[:1]}

	blocked := baseRun()
	blocked.Status, blocked.Split = core.RunRunning, core.SplitDev
	few := passing
	few.n = 4
	blocked.Summary = summary(few, few)

	errs := judgeRun()
	errs.Summary = summary(passing, passing)
	errs.Summary.Candidates[1].GraderErrors, errs.Summary.Candidates[1].Errors, errs.Summary.Candidates[0].Errors = 1, 1, 1

	limits := baseRun()
	limits.Specs.Suite.Gate.MaxCostUSD, limits.Specs.Suite.Gate.MaxLatencyMS = 0.00005, 150

	const diff, min = "diff 0.000 [0.000, 0.000] on 6 cases, max_drop 0.050", "candidate 1.000 [0.610, 1.000], min 0.500"
	for _, tc := range []struct {
		name    string
		st      core.Store
		run     *core.EvalRun
		answer  string
		need    int
		reasons []string
	}{
		{"lone", nil, lone, core.GateUndecided, 0, []string{"the run has no candidate besides its baseline"}},
		{"judge uncalibrated", nil, judgeRun(), core.GatePass, 0, []string{"decided on the code checks",
			"judge helpful v2 is uncalibrated: its scores are shown, not counted", diff, min}},
		{"blocked", nil, blocked, core.GateUndecided, 0, []string{"the run is still running",
			"the run is on split dev; the gate reads holdout", "4 cases scored by both sides, fewer than min_n 6",
			"diff 0.000 [0.000, 0.000] on 4 cases, max_drop 0.050", min}},
		{"error shares", &fakeStore{cals: gateCal(core.JudgeGate, "")}, errs, core.GateUndecided, 0, []string{
			"grader errors on model:small-2: 1 of 6, above max_grader_errors 0.100",
			"generation errors on model:small-2: 1 of 6, above max_errors 0.100",
			"generation errors on variant:default: 1 of 6, above max_errors 0.100", diff, min}},
		{"limits", nil, limits, core.GateRegression, 0, []string{diff, min,
			"cost per item 0.0001 above max_cost_usd 0.00005", "latency p95 200 ms above max_latency_ms 150"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.st
			if st == nil {
				st = &fakeStore{}
			}
			d := decide(t, st, tc.run)
			if d.Answer != tc.answer || d.NeedMore != tc.need || !slices.Equal(d.Reasons, tc.reasons) {
				t.Errorf("gate %s need %d %q, want %s need %d %q", d.Answer, d.NeedMore, d.Reasons, tc.answer, tc.need, tc.reasons)
			}
		})
	}
}
