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
	base, cand, err := pair(run, candidate)
	if err != nil {
		return core.GateDecision{}, err
	}
	d, err := decide(ctx, st, run, base, cand)
	if err != nil {
		return core.GateDecision{}, err
	}
	out := core.GateDecision{Answer: d.answer, NeedMore: d.needMore}
	for _, r := range d.reasons {
		out.Reasons = append(out.Reasons, r.Text)
	}
	return out, nil
}

// decision is what the gate found for a candidate against its baseline: the gate with its defaults, its lines in
// the gate's order, what it read, which score counts and its answer.
type decision struct {
	g                        core.GateSpec
	reasons                  []core.VerdictReason
	rd                       reading
	count, codeRead, noScore bool
	answer                   string
	needMore                 int
}

// measure is the score the gate reads: the full score when the judges count, the code score when it reads the code
// checks, "" when no score counts.
func (d decision) measure() string {
	switch {
	case d.count:
		return core.MeasureScore
	case d.codeRead:
		return core.MeasureCodeScore
	}
	return ""
}

// line is one line of the gate with its code and effect.
func line(code, effect, text string) core.VerdictReason {
	return core.VerdictReason{Code: code, Effect: effect, Text: text}
}

// countEffect counts the lines of effect.
func countEffect(rs []core.VerdictReason, effect string) int {
	n := 0
	for _, r := range rs {
		if r.Effect == effect {
			n++
		}
	}
	return n
}

// decide is DecideCandidate for base and cand; cand is "" when the run has no candidate besides its baseline, and
// then only the run's own checks are read. Each line that keeps the answer undecided blocks; the judges' lines,
// the diff and the min explain, and the diff, the min and the limits fail the answer that is a regression. err is
// only a store failure other than not found.
func decide(ctx context.Context, st core.Store, run *core.EvalRun, base, cand string) (decision, error) {
	var suite core.SuiteSpec
	if run.Specs.Suite != nil {
		suite = *run.Specs.Suite
	}
	d := decision{g: GateOf(suite.Gate), answer: core.GateUndecided}
	g := d.g
	// add appends a line and answers it, so the caller can set its fields.
	add := func(code, effect, format string, args ...any) *core.VerdictReason {
		d.reasons = append(d.reasons, line(code, effect, fmt.Sprintf(format, args...)))
		return &d.reasons[len(d.reasons)-1]
	}

	// The run has ended well.
	switch run.Status {
	case core.RunDone:
	case core.RunRunning:
		add(core.ReasonRunRunning, core.EffectBlocks, "the run is still running")
	case core.RunPaused:
		if run.StopReason == core.StopDailyCap && run.ResumeAt != nil {
			add(core.ReasonRunPausedDailyCap, core.EffectBlocks, "the run is paused by the daily test cap until %s",
				run.ResumeAt.UTC().Format(time.RFC3339)).Until = new(run.ResumeAt.UTC())
		} else {
			add(core.ReasonRunPaused, core.EffectBlocks, "the run is paused")
		}
	case core.RunStopped:
		if run.StopReason == core.StopBudget {
			add(core.ReasonRunCapReached, core.EffectBlocks, "the run's cap was reached before it finished")
		} else {
			add(core.ReasonRunStopped, core.EffectBlocks, "the run was stopped: %s", run.StopReason).Why = run.StopReason
		}
	case core.RunFailed:
		add(core.ReasonRunFailed, core.EffectBlocks, "the run failed")
	default:
		add(core.ReasonRunStatus, core.EffectBlocks, "the run is %s", run.Status).Why = run.Status
	}

	// An imported score never decides a gate.
	if run.Kind == core.RunKindImport {
		add(core.ReasonImportedRun, core.EffectBlocks, "an imported run never decides a gate")
	}
	if c := candidateOf(run, base); c.Kind == core.CandidateRecordedRun {
		rec, err := st.GetEvalRun(ctx, run.Project, c.RecordedRun)
		switch {
		case errors.Is(err, core.ErrNotFound):
		case err != nil:
			return decision{}, err
		case rec.Kind == core.RunKindImport:
			add(core.ReasonBaselineImported, core.EffectBlocks, "the baseline %s is an imported run", base).Candidate = base
		}
	}

	if run.Split != g.Split {
		r := add(core.ReasonWrongSplit, core.EffectBlocks, "the run is on split %s; the gate reads %s", run.Split, g.Split)
		r.Split, r.WantSplit = run.Split, g.Split
	}
	if run.Specs.Suite == nil {
		add(core.ReasonNoSuite, core.EffectBlocks, "the run has no suite")
	}

	// Which score counts: the judges at status gate, else the code score.
	count, judges, err := judgeLines(ctx, st, run)
	if err != nil {
		return decision{}, err
	}
	d.reasons = append(d.reasons, judges...)
	d.count, d.codeRead, d.noScore = count, !count && HasCodeScorer(suite), !count && !HasCodeScorer(suite)
	if d.noScore {
		add(core.ReasonNoScoreCounts, core.EffectBlocks, "no score counts: the judges are not at status gate and the suite has no code scorer")
	}
	if cand == "" {
		add(core.ReasonNoCandidate, core.EffectBlocks, "the run has no candidate besides its baseline")
	}

	// The summary: the error shares of both sides, then the diff's cases.
	minNFailed := false
	switch sum := run.Summary; {
	case cand == "" || d.noScore:
	case sum == nil:
		add(core.ReasonNoSummary, core.EffectBlocks, "the run has no summary yet")
	default:
		cs, bs := summaryOf(sum, cand), summaryOf(sum, base)
		for _, side := range []*core.CandidateSummary{cs, bs} {
			if side != nil && side.N > 0 {
				d.reasons = append(d.reasons, errorLines(side, g, d.count)...)
			}
		}
		// A summary with no diff of the pair (every case of a side errored) reads as 0 cases scored by both.
		if d.rd = read(sum, cs, cand, base, d.codeRead); d.rd.n < g.MinN || d.rd.d == nil {
			r := add(core.ReasonTooFewCases, core.EffectBlocks, "%d cases scored by both sides, fewer than min_n %d", d.rd.n, g.MinN)
			r.Count, r.Limit = new(d.rd.n), new(float64(g.MinN))
			minNFailed = true
		}
	}
	rd := d.rd
	if rd.d != nil {
		r := add(core.ReasonDiff, core.EffectInfo, "diff %s [%s, %s] on %d cases, max_drop %s", num(*rd.d), num(*rd.dlo), num(*rd.dhi), rd.n, num(g.MaxDrop))
		r.Value, r.Limit = new(*rd.d), new(g.MaxDrop)
		if g.Min != nil && rd.score != nil {
			r := add(core.ReasonScoreVsMin, core.EffectInfo, "candidate %s [%s, %s], min %s", num(*rd.score), num(*rd.clo), num(*rd.chi), num(*g.Min))
			r.Value, r.Limit = new(*rd.score), new(*g.Min)
		}
	}
	if d.codeRead {
		d.reasons = append([]core.VerdictReason{line(core.ReasonCodeChecks, core.EffectInfo, CodeChecks)}, d.reasons...)
	}
	if n := countEffect(d.reasons, core.EffectBlocks); n > 0 {
		if n == 1 && minNFailed {
			d.needMore = needMore(rd, g)
		}
		return d, nil
	}

	// The answer: the limits are measured, and only the intervals decide.
	limits, limitFailed := limitLines(summaryOf(run.Summary, cand), g)
	d.reasons = append(d.reasons, limits...)
	dropped := *rd.dhi < -g.MaxDrop
	belowMin := g.Min != nil && rd.chi != nil && *rd.chi < *g.Min
	clearsMin := g.Min == nil || (rd.clo != nil && *rd.clo >= *g.Min)
	switch {
	case dropped || belowMin || limitFailed:
		d.answer = core.GateRegression
		for i := range d.reasons {
			if r := &d.reasons[i]; (r.Code == core.ReasonDiff && dropped) || (r.Code == core.ReasonScoreVsMin && belowMin) {
				r.Effect = core.EffectFails
			}
		}
	case *rd.dlo >= -g.MaxDrop && clearsMin:
		d.answer = core.GatePass
	default:
		d.needMore = needMore(rd, g)
	}
	return d, nil
}

// errorLines are a side's grader and generation error shares above the gate's; grader errors count only when the
// judges do.
func errorLines(side *core.CandidateSummary, g core.GateSpec, count bool) []core.VerdictReason {
	var out []core.VerdictReason
	if count && share(side.GraderErrors, side.N) > *g.MaxGraderErrors {
		r := line(core.ReasonGraderErrors, core.EffectBlocks, fmt.Sprintf("grader errors on %s: %d of %d, above max_grader_errors %s",
			side.Candidate, side.GraderErrors, side.N, num(*g.MaxGraderErrors)))
		r.Candidate, r.Count, r.Of = side.Candidate, new(side.GraderErrors), new(side.N)
		r.Value, r.Limit = new(share(side.GraderErrors, side.N)), new(*g.MaxGraderErrors)
		out = append(out, r)
	}
	if share(side.Errors, side.N) > *g.MaxErrors {
		r := line(core.ReasonGenerationErrors, core.EffectBlocks, fmt.Sprintf("generation errors on %s: %d of %d, above max_errors %s",
			side.Candidate, side.Errors, side.N, num(*g.MaxErrors)))
		r.Candidate, r.Count, r.Of = side.Candidate, new(side.Errors), new(side.N)
		r.Value, r.Limit = new(share(side.Errors, side.N)), new(*g.MaxErrors)
		out = append(out, r)
	}
	return out
}

// limitLines measure a side against the gate's cost and latency limits; failed reports a limit it is over. A side
// that generated nothing in this run is not measured.
func limitLines(cs *core.CandidateSummary, g core.GateSpec) (out []core.VerdictReason, failed bool) {
	if cs == nil || (g.MaxCostUSD <= 0 && g.MaxLatencyMS <= 0) {
		return nil, false
	}
	if cs.Generated == 0 {
		return []core.VerdictReason{line(core.ReasonLimitsNotMeasured, core.EffectInfo, "cost and latency not measured: no output was generated in this run")}, false
	}
	if g.MaxCostUSD > 0 && cs.GenCostPerItemUSD > g.MaxCostUSD {
		r := line(core.ReasonCostOver, core.EffectFails, fmt.Sprintf("cost per item %s above max_cost_usd %s", usd(cs.GenCostPerItemUSD), usd(g.MaxCostUSD)))
		r.Candidate, r.Value, r.Limit = cs.Candidate, new(cs.GenCostPerItemUSD), new(g.MaxCostUSD)
		out, failed = append(out, r), true
	}
	if g.MaxLatencyMS > 0 && cs.LatencyP95MS > g.MaxLatencyMS {
		r := line(core.ReasonLatencyOver, core.EffectFails, fmt.Sprintf("latency p95 %d ms above max_latency_ms %d", cs.LatencyP95MS, g.MaxLatencyMS))
		r.Candidate, r.Value, r.Limit = cs.Candidate, new(float64(cs.LatencyP95MS)), new(float64(g.MaxLatencyMS))
		out, failed = append(out, r), true
	}
	return out, failed
}

// JudgesCount reports whether the judges count toward the gate: every scorer of type judge in the suite
// copied on run names a judge version at status gate. A suite with no judge scorer counts its score.
// reasons holds one line per judge below gate. Pairwise scorers are advisory only and are skipped. A
// judge version with no calibration, or one taken on another judge model version or rubric version
// than the run's copy, is uncalibrated. err is only a store failure other than not found.
func JudgesCount(ctx context.Context, st core.Store, run *core.EvalRun) (count bool, reasons []string, err error) {
	count, lines, err := judgeLines(ctx, st, run)
	if err != nil {
		return false, nil, err
	}
	for _, l := range lines {
		reasons = append(reasons, l.Text)
	}
	return count, reasons, nil
}

// judgeLines is JudgesCount with its lines as reasons of code judge_not_counted.
func judgeLines(ctx context.Context, st core.Store, run *core.EvalRun) (count bool, lines []core.VerdictReason, err error) {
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
		var text string
		switch status {
		case core.JudgeGate:
			continue
		case core.JudgeAdvisory:
			paren := ""
			if why != "" {
				paren = " (" + why + ")"
			}
			text = fmt.Sprintf("judge %s v%d is advisory%s: its scores are shown, not counted", sc.Judge, rj.Version, paren)
		default:
			status, why = core.JudgeUncalibrated, ""
			text = fmt.Sprintf("judge %s v%d is uncalibrated: its scores are shown, not counted", sc.Judge, rj.Version)
		}
		r := line(core.ReasonJudgeNotCounted, core.EffectInfo, text)
		r.Judge, r.JudgeVersion, r.JudgeStatus, r.Why = sc.Judge, rj.Version, status, why
		lines = append(lines, r)
		count = false
	}
	return count, lines, nil
}

// JudgeStatus answers the status of judge's version copied on run (core.JudgeGate, core.JudgeAdvisory or
// core.JudgeUncalibrated) and its calibration's reason. A run reads its judge version's newest calibration, which
// counts only when taken on the judge model version and rubric version of the run's copy. When it is not, a finished
// run reads the newest calibration taken on exactly what it ran (CalibrationFor), so a later rewording, model change
// or rename does not change its result; a run still going reads it as uncalibrated, with reason "". err is only a
// store failure other than not found.
func JudgeStatus(ctx context.Context, st core.Store, run *core.EvalRun, judge string) (status, why string, err error) {
	rj := run.Specs.Judges[judge]
	ran := func(c *core.Calibration) bool {
		return c != nil && c.JudgeModelVersion == judgeModelVersion(rj) && c.RubricVersion == rj.RubricVersion
	}
	c, err := st.LatestCalibration(ctx, run.Project, judge, rj.Version)
	switch {
	case errors.Is(err, core.ErrNotFound):
		c = nil
	case err != nil:
		return "", "", err
	}
	if ran(c) {
		return c.Status, c.Reason, nil
	}
	if run.FinishedAt == nil {
		return core.JudgeUncalibrated, "", nil
	}
	c, err = st.CalibrationFor(ctx, run.Project, judge, rj.Version, rj.RubricVersion, judgeModelVersion(rj))
	switch {
	case errors.Is(err, core.ErrNotFound):
		return core.JudgeUncalibrated, "", nil
	case err != nil:
		return "", "", err
	}
	return c.Status, c.Reason, nil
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

// maxNeedMore is the most cases an estimate names. Past it a reading sits so close to its line that no run would
// settle it, and as the gap nears 0 the estimate would overflow an int.
const maxNeedMore = 1_000_000

// moreCases is ceil(n * (h / gap)^2) - n: the cases that would narrow an interval of half width h, around a reading
// gap from its line, until it clears the line. ok is false when that passes maxNeedMore. A gap of 0 gives no
// estimate: 0, ok.
func moreCases(n int, h, gap float64) (int, bool) {
	if gap <= 0 {
		return 0, true
	}
	ratio := h / gap
	// The small step down keeps a product that is whole on paper from rounding up by one.
	want := math.Ceil(float64(n)*ratio*ratio-1e-9) - float64(n)
	if math.IsNaN(want) || want > maxNeedMore {
		return 0, false
	}
	return int(want), true
}

// needMore estimates how many more cases would settle an undecided answer: the cases min_n still asks for, or
// moreCases with h the half width of the diff's interval and gap the distance from the diff to the line it must
// clear, whichever is more. Nothing is estimated with no case, or when moreCases passes maxNeedMore: the cases
// min_n asks for would not settle it either.
func needMore(rd reading, g core.GateSpec) int {
	if rd.n == 0 {
		return 0
	}
	need := g.MinN - rd.n
	if rd.d != nil {
		more, ok := moreCases(rd.n, (*rd.dhi-*rd.dlo)/2, math.Abs(*rd.d+g.MaxDrop))
		if !ok {
			return 0
		}
		need = max(need, more)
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
