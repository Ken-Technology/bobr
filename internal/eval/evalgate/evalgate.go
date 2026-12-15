// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package evalgate turns an eval run into the gate's answer: pass, regression or undecided. The gateRun
// route, bobr eval gate, the catalog's move evaluator and the promotion checks all ask it, so the answer
// is computed in one place. It imports internal/core and the standard library only.
package evalgate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// CodeChecks is the first reason when the gate read the code score, the judges not counting.
const CodeChecks = "decided on the code checks"

// Decide answers the gate of the suite copied on run for its first candidate that is not the baseline,
// against the baseline (the run's baseline, else its first candidate). The answer does not depend on the
// operation's eval_gate: each caller applies that setting itself. An error is only a store failure other
// than not found; every other problem is an undecided answer with its reason.
func Decide(ctx context.Context, st core.Store, run *core.EvalRun) (core.GateDecision, error) {
	return DecideCandidate(ctx, st, run, "")
}

// DecideCandidate is Decide for the named candidate; "" names the first candidate that is not the
// baseline. A candidate the run does not have, or its baseline, is an error wrapping core.ErrInvalid.
func DecideCandidate(ctx context.Context, st core.Store, run *core.EvalRun, candidate string) (core.GateDecision, error) {
	var suite core.SuiteSpec
	if run.Specs.Suite != nil {
		suite = *run.Specs.Suite
	}
	g := GateOf(suite.Gate)
	base, cand, err := pair(run, candidate)
	if err != nil {
		return core.GateDecision{}, err
	}
	var reasons, failed []string
	fail := func(format string, args ...any) {
		r := fmt.Sprintf(format, args...)
		reasons, failed = append(reasons, r), append(failed, r)
	}

	// The run has ended well.
	switch run.Status {
	case core.RunDone:
	case core.RunRunning:
		fail("the run is still running")
	case core.RunPaused:
		if run.StopReason == core.StopDailyCap && run.ResumeAt != nil {
			fail("the run is paused by the daily test cap until %s", run.ResumeAt.UTC().Format(time.RFC3339))
		} else {
			fail("the run is paused")
		}
	case core.RunStopped:
		if run.StopReason == core.StopBudget {
			fail("the run's cap was reached before it finished")
		} else {
			fail("the run was stopped: %s", run.StopReason)
		}
	case core.RunFailed:
		fail("the run failed")
	default:
		fail("the run is %s", run.Status)
	}

	// An imported score never decides a gate.
	if run.Kind == core.RunKindImport {
		fail("an imported run never decides a gate")
	}
	if c := candidateOf(run, base); c.Kind == core.CandidateRecordedRun {
		rec, err := st.GetEvalRun(ctx, run.Project, c.RecordedRun)
		switch {
		case errors.Is(err, core.ErrNotFound):
		case err != nil:
			return core.GateDecision{}, err
		case rec.Kind == core.RunKindImport:
			fail("the baseline %s is an imported run", base)
		}
	}

	if run.Split != g.Split {
		fail("the run is on split %s; the gate reads %s", run.Split, g.Split)
	}
	if run.Specs.Suite == nil {
		fail("the run has no suite")
	}

	// Which score counts: the judges at status gate, else the code score.
	count, judgeReasons, err := JudgesCount(ctx, st, run)
	if err != nil {
		return core.GateDecision{}, err
	}
	reasons = append(reasons, judgeReasons...)
	codeRead, noScore := !count && HasCodeScorer(suite), !count && !HasCodeScorer(suite)
	if noScore {
		fail("no score counts: the judges are not at status gate and the suite has no code scorer")
	}
	if cand == "" {
		fail("the run has no candidate besides its baseline")
	}

	// The summary: the error shares of both sides, then the diff's cases.
	var rd reading
	minNFailed := false
	switch sum := run.Summary; {
	case cand == "" || noScore:
	case sum == nil:
		fail("the run has no summary yet")
	default:
		cs, bs := summaryOf(sum, cand), summaryOf(sum, base)
		for _, side := range []*core.CandidateSummary{cs, bs} {
			if side == nil || side.N == 0 {
				continue
			}
			if count && share(side.GraderErrors, side.N) > *g.MaxGraderErrors {
				fail("grader errors on %s: %d of %d, above max_grader_errors %s", side.Candidate, side.GraderErrors, side.N, num(*g.MaxGraderErrors))
			}
			if share(side.Errors, side.N) > *g.MaxErrors {
				fail("generation errors on %s: %d of %d, above max_errors %s", side.Candidate, side.Errors, side.N, num(*g.MaxErrors))
			}
		}
		// A summary with no diff of the pair (every case of a side errored) reads as 0 cases scored by both.
		if rd = read(sum, cs, cand, base, codeRead); rd.n < g.MinN || rd.d == nil {
			fail("%d cases scored by both sides, fewer than min_n %d", rd.n, g.MinN)
			minNFailed = true
		}
	}
	if rd.d != nil {
		reasons = append(reasons, fmt.Sprintf("diff %s [%s, %s] on %d cases, max_drop %s", num(*rd.d), num(*rd.dlo), num(*rd.dhi), rd.n, num(g.MaxDrop)))
		if g.Min != nil && rd.score != nil {
			reasons = append(reasons, fmt.Sprintf("candidate %s [%s, %s], min %s", num(*rd.score), num(*rd.clo), num(*rd.chi), num(*g.Min)))
		}
	}
	if codeRead {
		reasons = append([]string{CodeChecks}, reasons...)
	}

	d := core.GateDecision{Answer: core.GateUndecided, Reasons: reasons}
	if len(failed) > 0 {
		if len(failed) == 1 && minNFailed {
			d.NeedMore = needMore(rd, g)
		}
		return d, nil
	}

	// The answer: the limits are measured, and only the intervals decide.
	limitFailed := false
	if cs := summaryOf(run.Summary, cand); g.MaxCostUSD > 0 || g.MaxLatencyMS > 0 {
		switch {
		case cs.Generated == 0:
			d.Reasons = append(d.Reasons, "cost and latency not measured: no output was generated in this run")
		default:
			if g.MaxCostUSD > 0 && cs.GenCostPerItemUSD > g.MaxCostUSD {
				d.Reasons = append(d.Reasons, fmt.Sprintf("cost per item %s above max_cost_usd %s", usd(cs.GenCostPerItemUSD), usd(g.MaxCostUSD)))
				limitFailed = true
			}
			if g.MaxLatencyMS > 0 && cs.LatencyP95MS > g.MaxLatencyMS {
				d.Reasons = append(d.Reasons, fmt.Sprintf("latency p95 %d ms above max_latency_ms %d", cs.LatencyP95MS, g.MaxLatencyMS))
				limitFailed = true
			}
		}
	}
	belowMin := g.Min != nil && rd.chi != nil && *rd.chi < *g.Min
	clearsMin := g.Min == nil || (rd.clo != nil && *rd.clo >= *g.Min)
	switch {
	case *rd.dhi < -g.MaxDrop || belowMin || limitFailed:
		d.Answer = core.GateRegression
	case *rd.dlo >= -g.MaxDrop && clearsMin:
		d.Answer = core.GatePass
	default:
		d.NeedMore = needMore(rd, g)
	}
	return d, nil
}

// JudgesCount reports whether the judges count toward the gate: every scorer of type judge in the suite
// copied on run names a judge version at status gate. A suite with no judge scorer counts its score.
// reasons holds one line per judge below gate. Pairwise scorers are advisory only and are skipped. A
// judge version with no calibration, or one taken on another judge model version or rubric version
// than the run's copy, is uncalibrated. err is only a store failure other than not found.
func JudgesCount(ctx context.Context, st core.Store, run *core.EvalRun) (count bool, reasons []string, err error) {
	count = true
	if run.Specs.Suite == nil {
		return count, nil, nil
	}
	seen := map[string]bool{}
	for _, sc := range run.Specs.Suite.Scorers {
		if sc.Type != core.ScorerJudge || seen[sc.Judge] {
			continue
		}
		seen[sc.Judge] = true
		rj := run.Specs.Judges[sc.Judge]
		status, why, err := JudgeStatus(ctx, st, run, sc.Judge)
		if err != nil {
			return false, nil, err
		}
		switch status {
		case core.JudgeGate:
			continue
		case core.JudgeAdvisory:
			if why != "" {
				why = " (" + why + ")"
			}
			reasons = append(reasons, fmt.Sprintf("judge %s v%d is advisory%s: its scores are shown, not counted", sc.Judge, rj.Version, why))
		default:
			reasons = append(reasons, fmt.Sprintf("judge %s v%d is uncalibrated: its scores are shown, not counted", sc.Judge, rj.Version))
		}
		count = false
	}
	return count, reasons, nil
}

// JudgeStatus answers the status of judge's version copied on run (core.JudgeGate, core.JudgeAdvisory or
// core.JudgeUncalibrated) and its calibration's reason. A version with no calibration, or one taken on another
// judge model version or rubric version than the run's copy, is uncalibrated with reason "". err is only a store
// failure other than not found.
func JudgeStatus(ctx context.Context, st core.Store, run *core.EvalRun, judge string) (status, why string, err error) {
	rj := run.Specs.Judges[judge]
	c, err := st.LatestCalibration(ctx, run.Project, judge, rj.Version)
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return "", "", err
	case c != nil && c.JudgeModelVersion == judgeModelVersion(rj) && c.RubricVersion == rj.RubricVersion:
		return c.Status, c.Reason, nil
	}
	return core.JudgeUncalibrated, "", nil
}

// judgeModelVersion is the model version a judge's scores carry, as the judge scorer writes it: its
// model's version, or the sum of its panel models' versions.
func judgeModelVersion(rj core.RunJudge) int64 {
	if len(rj.Spec.Panel) == 0 {
		return rj.ModelVersions[rj.Spec.Model]
	}
	var v int64
	for _, m := range rj.Spec.Panel {
		v += rj.ModelVersions[m]
	}
	return v
}

// GateOf fills the gate's defaults: split holdout, min_n 20, max_grader_errors and max_errors 0.1. A
// max_drop of 0 allows no drop, a nil min sets no minimum, and the limits and the sample at 0 are off.
func GateOf(spec core.GateSpec) core.GateSpec {
	spec.Split = cmp.Or(spec.Split, core.SplitHoldout)
	if spec.MinN <= 0 {
		spec.MinN = 20
	}
	if spec.MaxGraderErrors == nil {
		spec.MaxGraderErrors = new(0.1)
	}
	if spec.MaxErrors == nil {
		spec.MaxErrors = new(0.1)
	}
	return spec
}

// pair answers the baseline and the candidate the gate compares: the run's baseline, else its first
// candidate, and want, else the first candidate that is not the baseline ("" when there is none).
func pair(run *core.EvalRun, want string) (base, cand string, err error) {
	if len(run.Candidates) > 0 {
		base = cmp.Or(run.Baseline, run.Candidates[0].Raw)
	}
	for _, c := range run.Candidates {
		switch {
		case want != "" && c.Raw == want && c.Raw == base:
			return "", "", core.Errorf(core.ErrInvalid, "candidate %s is the baseline of run %s", want, run.ID)
		case want != "" && c.Raw == want, want == "" && c.Raw != base:
			return base, c.Raw, nil
		}
	}
	if want != "" {
		return "", "", core.Errorf(core.ErrInvalid, "run %s has no candidate %s", run.ID, want)
	}
	return base, "", nil
}

// candidateOf answers the run's candidate named raw, parsed from raw when the run does not hold it.
func candidateOf(run *core.EvalRun, raw string) core.Candidate {
	for _, c := range run.Candidates {
		if c.Raw == raw {
			return c
		}
	}
	c, _ := core.ParseCandidate(raw)
	return c
}

// HasCodeScorer reports whether the suite has a scorer whose score is a code score: any but judge and pairwise.
// When the judges do not count, the gate reads the code score of a suite that has one.
func HasCodeScorer(suite core.SuiteSpec) bool {
	for _, sc := range suite.Scorers {
		if sc.Type != core.ScorerJudge && sc.Type != core.ScorerPairwise {
			return true
		}
	}
	return false
}

// summaryOf answers the summary's numbers of candidate; nil when it has none.
func summaryOf(sum *core.RunSummary, candidate string) *core.CandidateSummary {
	if sum == nil {
		return nil
	}
	for i := range sum.Candidates {
		if sum.Candidates[i].Candidate == candidate {
			return &sum.Candidates[i]
		}
	}
	return nil
}

// reading is what the gate reads of a summary: the diff of the candidate against the baseline on n
// cases, and the candidate's score with its interval, on the score or on the code score.
type reading struct {
	n               int
	d, dlo, dhi     *float64
	score, clo, chi *float64
}

// read answers the reading of the candidate against the baseline; an empty reading (n 0, no diff) when
// the summary has no diff of that pair or no numbers of the candidate.
func read(sum *core.RunSummary, cs *core.CandidateSummary, cand, base string, code bool) (rd reading) {
	diffs := sum.Diffs
	if code {
		diffs = sum.CodeDiffs
	}
	if cs == nil {
		return rd
	}
	for _, d := range diffs {
		if d.Candidate != cand || d.Baseline != base {
			continue
		}
		rd = reading{n: d.N, score: cs.Score, clo: cs.Low, chi: cs.High}
		if code {
			rd.score, rd.clo, rd.chi = cs.CodeScore, cs.CodeLow, cs.CodeHigh
		}
		if d.Diff != nil && d.Low != nil && d.High != nil {
			rd.d, rd.dlo, rd.dhi = d.Diff, d.Low, d.High
		}
		if rd.score == nil || rd.clo == nil || rd.chi == nil {
			rd.score, rd.clo, rd.chi = nil, nil, nil
		}
		return rd
	}
	return rd
}

// needMore estimates how many more cases would settle an undecided answer: the cases min_n still asks
// for, or ceil(n * (h / gap)^2) - n, h being the half width of the diff's interval and gap the distance
// from the diff to the line it must clear, whichever is more. The interval gives no estimate when gap is
// 0; nothing is estimated with no case.
func needMore(rd reading, g core.GateSpec) int {
	if rd.n == 0 {
		return 0
	}
	need := g.MinN - rd.n
	if rd.d != nil {
		h := (*rd.dhi - *rd.dlo) / 2
		if gap := math.Abs(*rd.d + g.MaxDrop); gap > 0 {
			ratio := h / gap
			// The small step down keeps a product that is whole on paper from rounding up by one.
			need = max(need, int(math.Ceil(float64(rd.n)*ratio*ratio-1e-9))-rd.n)
		}
	}
	return max(need, 0)
}

// share answers k of n as a fraction; 0 when n is 0.
func share(k, n int) float64 {
	if n == 0 {
		return 0
	}
	return float64(k) / float64(n)
}

// num writes v with 3 decimals, never as -0.000.
func num(v float64) string {
	s := strconv.FormatFloat(v, 'f', 3, 64)
	if s == "-0.000" {
		return "0.000"
	}
	return s
}

// usd writes an amount with up to 6 decimals and no trailing zeros, so a cost per item stays readable.
func usd(v float64) string {
	s := strings.TrimRight(strconv.FormatFloat(v, 'f', 6, 64), "0")
	return strings.TrimSuffix(s, ".")
}
