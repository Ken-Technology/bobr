// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evalgate

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Verdicts answers a verdict for each candidate of run, in the run's order: a candidate that is not the baseline
// against the baseline, as the gate decides it; the baseline (a lone candidate is one) on its own score against the
// suite's gate.min, or with no bar when the suite sets none. A calibration run has none. err is only a store failure
// other than not found.
// Each verdict carries its Sentence.
func Verdicts(ctx context.Context, st core.Store, run *core.EvalRun) ([]core.RunVerdict, error) {
	if run.Kind == core.RunKindCalibration || len(run.Candidates) == 0 {
		return nil, nil
	}
	base, _, _ := pair(run, "") // with no candidate named, pair answers no error
	out := make([]core.RunVerdict, 0, len(run.Candidates))
	for _, c := range run.Candidates {
		if c.Raw == base {
			v, err := baselineVerdict(ctx, st, run, base, len(run.Candidates) > 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		d, err := decide(ctx, st, run, base, c.Raw)
		if err != nil {
			return nil, err
		}
		out = append(out, candidateVerdict(run, d, base, c.Raw))
	}
	for i := range out {
		out[i].Sentence = Sentence(out[i])
	}
	return out, nil
}

// Headline answers the verdict a one-line list shows: the first whose role is candidate, else the first; nil for none.
func Headline(vs []core.RunVerdict) *core.RunVerdict {
	for i := range vs {
		if vs[i].Role == core.SideCandidate {
			return &vs[i]
		}
	}
	if len(vs) > 0 {
		return &vs[0]
	}
	return nil
}

// candidateVerdict is the verdict of cand from the gate's decision against base.
func candidateVerdict(run *core.EvalRun, d decision, base, cand string) core.RunVerdict {
	v := core.RunVerdict{Candidate: cand, Role: core.SideCandidate, Result: resultOf(d.answer), Against: core.AgainstBaseline,
		Baseline: base, Measure: d.measure(), N: d.rd.n, Diff: d.rd.d, DiffLow: d.rd.dlo, DiffHigh: d.rd.dhi,
		MaxDrop: new(d.g.MaxDrop), Min: d.g.Min, MinN: d.g.MinN, NeedMore: d.needMore, Reasons: d.reasons}
	cs, bs := summaryOf(run.Summary, cand), summaryOf(run.Summary, base)
	v.Score, v.Low, v.High = onMeasure(cs, v.Measure)
	v.BaselineScore, _, _ = onMeasure(bs, v.Measure)
	v.CostPerItemUSD, v.LatencyP95MS = generated(cs)
	v.BaselineCostPerItemUSD, v.BaselineLatencyP95MS = generated(bs)
	return finish(v)
}

// baselineVerdict is the verdict of the baseline: its own score against the suite's min, or no bar when the suite
// sets none. others is whether the run has other candidates. The run's own checks are the gate's, read with no
// candidate; then the baseline's own summary is read as the gate reads a side: its error shares, its cases against
// min_n, its score against min and its limits.
func baselineVerdict(ctx context.Context, st core.Store, run *core.EvalRun, base string, others bool) (core.RunVerdict, error) {
	d, err := decide(ctx, st, run, base, "")
	if err != nil {
		return core.RunVerdict{}, err
	}
	g := d.g
	reasons := slices.DeleteFunc(d.reasons, func(r core.VerdictReason) bool { return r.Code == core.ReasonNoCandidate })
	v := core.RunVerdict{Candidate: base, Role: core.SideBaseline, Result: core.RunResultUndecided, Against: core.AgainstNone,
		Measure: d.measure(), Min: g.Min, MinN: g.MinN}
	if g.Min != nil {
		v.Against = core.AgainstMin
	}
	cs := summaryOf(run.Summary, base)
	v.Score, v.Low, v.High = onMeasure(cs, v.Measure)
	v.CostPerItemUSD, v.LatencyP95MS = generated(cs)
	// The summary keeps no cases per side: its items over the repeats, exact with one repeat. A side with no score
	// reads as 0 cases scored.
	scored := v.Score != nil && v.Low != nil && v.High != nil
	if scored {
		n := cs.Scored
		if v.Measure == core.MeasureCodeScore {
			n = cs.CodeScored
		}
		v.N = n / max(run.Repeats, 1)
	}

	tooFew := false
	switch {
	case d.noScore:
	case run.Summary == nil:
		reasons = append(reasons, line(core.ReasonNoSummary, core.EffectBlocks, "the run has no summary yet"))
	default:
		if cs != nil && cs.N > 0 {
			reasons = append(reasons, errorLines(cs, g, d.count)...)
		}
		if v.Against == core.AgainstMin && (v.N < g.MinN || !scored) {
			r := line(core.ReasonTooFewCases, core.EffectBlocks, fmt.Sprintf("%d cases scored, fewer than min_n %d", v.N, g.MinN))
			r.Count, r.Limit = new(v.N), new(float64(g.MinN))
			reasons, tooFew = append(reasons, r), true
		}
	}
	if v.Against == core.AgainstNone {
		if others {
			reasons = append(reasons, line(core.ReasonIsBaseline, core.EffectInfo, base+" is the baseline: the other candidates are compared with it"))
		} else {
			reasons = append(reasons, line(core.ReasonNoBar, core.EffectBlocks, "the run has no other candidate to compare it with, and the suite sets no minimum score"))
		}
		v.Reasons = reasons
		return finish(v), nil
	}

	if scored {
		r := line(core.ReasonScoreVsMin, core.EffectInfo, fmt.Sprintf("%s %s [%s, %s], min %s", base, num(*v.Score), num(*v.Low), num(*v.High), num(*g.Min)))
		r.Value, r.Limit = new(*v.Score), new(*g.Min)
		reasons = append(reasons, r)
	}
	if n := countEffect(reasons, core.EffectBlocks); n > 0 {
		if n == 1 && tooFew {
			v.NeedMore = needMoreAlone(v, g)
		}
		v.Reasons = reasons
		return finish(v), nil
	}

	// No line blocks, so the score is read: the limits are measured, and only the interval decides.
	limits, limitFailed := limitLines(cs, g)
	reasons = append(reasons, limits...)
	below := *v.High < *g.Min
	switch {
	case below || limitFailed:
		v.Result = core.RunResultFailed
		for i := range reasons {
			if reasons[i].Code == core.ReasonScoreVsMin && below {
				reasons[i].Effect = core.EffectFails
			}
		}
	case *v.Low >= *g.Min:
		v.Result = core.RunResultPassed
	default:
		v.NeedMore = needMoreAlone(v, g)
	}
	v.Reasons = reasons
	return finish(v), nil
}

// needMoreAlone estimates the cases that would settle one side against min, as needMore does for a diff: the cases
// min_n still asks for, or ceil(n * (h / gap)^2) - n, h the half width of the score's interval and gap its distance
// to min, whichever is more. Nothing is estimated with no case.
func needMoreAlone(v core.RunVerdict, g core.GateSpec) int {
	if v.N == 0 {
		return 0
	}
	need := g.MinN - v.N
	if v.Score != nil && v.Low != nil && v.High != nil && g.Min != nil {
		h := (*v.High - *v.Low) / 2
		if gap := math.Abs(*v.Score - *g.Min); gap > 0 {
			ratio := h / gap
			need = max(need, int(math.Ceil(float64(v.N)*ratio*ratio-1e-9))-v.N)
		}
	}
	return max(need, 0)
}

// finish gives the verdict an empty list for no reasons, so the answer always holds reasons.
func finish(v core.RunVerdict) core.RunVerdict {
	if v.Reasons == nil {
		v.Reasons = []core.VerdictReason{}
	}
	return v
}

// resultOf maps the gate's answer to a verdict's result.
func resultOf(answer string) string {
	switch answer {
	case core.GatePass:
		return core.RunResultPassed
	case core.GateRegression:
		return core.RunResultFailed
	}
	return core.RunResultUndecided
}

// onMeasure answers a side's score with its interval on measure; nils for none.
func onMeasure(cs *core.CandidateSummary, measure string) (score, low, high *float64) {
	switch {
	case cs == nil:
	case measure == core.MeasureScore:
		return cs.Score, cs.Low, cs.High
	case measure == core.MeasureCodeScore:
		return cs.CodeScore, cs.CodeLow, cs.CodeHigh
	}
	return nil, nil, nil
}

// generated answers a side's cost per generated item and p95 latency; nils when it generated nothing in this run.
func generated(cs *core.CandidateSummary) (cost *float64, p95 *int64) {
	if cs == nil || cs.Generated == 0 {
		return nil, nil
	}
	return new(cs.GenCostPerItemUSD), new(cs.LatencyP95MS)
}
