// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"math"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// The run's summary. The case is the unit: a case's score is the mean of its scored repeats, a
// candidate's score the mean of its case scores, and every interval and diff resamples cases, since
// the repeats of one case share an input and are not independent. With one repeat it changes nothing.

// bootstrapResamples is how many resamples every bootstrap of a summary draws.
const bootstrapResamples = 2000

// summarize computes the run's summary from x.Finished(): one CandidateSummary per candidate, in run
// order, then the paired diffs of each other candidate against the baseline, on the score and on the
// code score.
func summarize(x *Exec) *core.RunSummary {
	itemPass := 0.5
	if suite := x.Run.Specs.Suite; suite != nil {
		itemPass = suite.ItemPassOrDefault()
	}
	seed := runSeed(x.Run.ID)
	byCandidate := map[string][]Outcome{}
	for _, o := range x.Finished() {
		byCandidate[o.Result.Candidate] = append(byCandidate[o.Result.Candidate], o)
	}
	sum := &core.RunSummary{Candidates: make([]core.CandidateSummary, 0, len(x.Run.Candidates))}
	scores, codeScores := map[string]caseTable{}, map[string]caseTable{}
	anyCode := false
	for _, c := range x.Run.Candidates {
		cs := core.CandidateSummary{Candidate: c.Raw}
		items, codeItems := caseTable{}, caseTable{}
		var genCost float64
		var latencies []int64
		for _, o := range byCandidate[c.Raw] {
			r := o.Result
			cs.N++
			cs.CostUSD += r.CostUSD
			switch r.Status {
			case core.ResultSkipped:
				cs.Skipped++
				continue
			case core.ResultError:
				cs.Errors++
				continue
			case core.ResultReused:
				cs.Reused++
			}
			switch r.State {
			case core.StateScored:
				cs.Scored++
				if r.Score != nil {
					items.add(r, *r.Score)
					if *r.Score >= itemPass {
						cs.Passed++
					}
				}
			case core.StateGraderError:
				cs.GraderErrors++
			case core.StateUnscored:
				cs.Unscored++
			}
			if r.CodeScore != nil {
				codeItems.add(r, *r.CodeScore)
				cs.CodeScored++
			}
			if generatedHere(o) {
				cs.Generated++
				genCost += r.GenCostUSD
				latencies = append(latencies, r.LatencyMS)
			}
		}
		cs.Score, cs.Low, cs.High, cs.Interval = scoreWithInterval(items.caseScores(), seed)
		noise := items.noise()
		cs.Noise = &noise
		cs.CodeScore, cs.CodeLow, cs.CodeHigh, _ = scoreWithInterval(codeItems.caseScores(), seed)
		anyCode = anyCode || cs.CodeScored > 0
		if cs.Generated > 0 {
			cs.GenCostPerItemUSD = genCost / float64(cs.Generated)
			slices.Sort(latencies)
			cs.LatencyP50MS, cs.LatencyP95MS = nearestRank(latencies, 0.5), nearestRank(latencies, 0.95)
		}
		sum.Candidates = append(sum.Candidates, cs)
		scores[c.Raw], codeScores[c.Raw] = items, codeItems
	}
	sum.Diffs = pairedDiffs(x.Run, scores, itemPass, seed)
	if anyCode {
		sum.CodeDiffs = pairedDiffs(x.Run, codeScores, itemPass, seed)
	}
	return sum
}

// runSeed is the seed of a run's bootstraps: the first 8 bytes of sha256 of the run id, big-endian.
func runSeed(runID string) uint64 {
	sum := sha256.Sum256([]byte(runID))
	return binary.BigEndian.Uint64(sum[:8])
}

// caseItems is one case of one candidate: its split and the item scores of its scored repeats.
type caseItems struct {
	split  string
	scores []float64
}

// score is the case's score: the mean of its scored repeats.
func (c *caseItems) score() float64 { return mean(c.scores) }

// caseTable holds one candidate's scored items by case id. A case is in it only with a scored repeat.
type caseTable map[string]*caseItems

// add puts one result's item score (or code score) under its case.
func (t caseTable) add(r core.EvalResult, v float64) {
	c := t[r.CaseID]
	if c == nil {
		c = &caseItems{split: r.Split}
		t[r.CaseID] = c
	}
	c.scores = append(c.scores, v)
}

// ids answers the case ids in order, so every bootstrap sees its values in the same order.
func (t caseTable) ids() []string { return slices.Sorted(maps.Keys(t)) }

// caseScores answers the case scores in case id order.
func (t caseTable) caseScores() []float64 {
	out := make([]float64, 0, len(t))
	for _, id := range t.ids() {
		out = append(out, t[id].score())
	}
	return out
}

// noise is the mean, over the cases with at least two scored repeats, of the population standard
// deviation of their item scores; 0 when no case has two.
func (t caseTable) noise() float64 {
	var spreads []float64
	for _, id := range t.ids() {
		xs := t[id].scores
		if len(xs) < 2 {
			continue
		}
		m := mean(xs)
		var sq float64
		for _, v := range xs {
			sq += (v - m) * (v - m)
		}
		spreads = append(spreads, math.Sqrt(sq/float64(len(xs))))
	}
	if len(spreads) == 0 {
		return 0
	}
	return mean(spreads)
}

// mean answers the mean of xs, 0 for none.
func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var total float64
	for _, v := range xs {
		total += v
	}
	return total / float64(len(xs))
}

// interval answers the 95% interval of the mean of case scores and its method: Wilson's when every
// case score is 0 or 1, else a bootstrap seeded by seed; method "" when there is no case score.
func interval(caseScores []float64, seed uint64) (lo, hi float64, method string) {
	if len(caseScores) == 0 {
		return 0, 0, ""
	}
	ones := 0
	for _, v := range caseScores {
		switch v {
		case 1:
			ones++
		case 0:
		default:
			lo, hi = stats.Bootstrap(caseScores, bootstrapResamples, seed)
			return lo, hi, "bootstrap"
		}
	}
	lo, hi = stats.Wilson(ones, len(caseScores))
	return lo, hi, "wilson"
}

// candidateInterval answers a candidate's 95% interval over its case scores, as the summary computes
// it; ok is false when there is none. The precision stop rule reads it.
func candidateInterval(caseScores []float64, seed uint64) (lo, hi float64, ok bool) {
	lo, hi, method := interval(caseScores, seed)
	return lo, hi, method != ""
}

// scoreWithInterval answers the mean of the case scores with its interval and method; all nil and ""
// when there is no case score, never 0.
func scoreWithInterval(caseScores []float64, seed uint64) (score, low, high *float64, method string) {
	lo, hi, method := interval(caseScores, seed)
	if method == "" {
		return nil, nil, nil, ""
	}
	m := mean(caseScores)
	return &m, &lo, &hi, method
}

// pairedDiffs answers one paired diff per candidate other than the baseline (the run's baseline, else
// its first candidate), in run order; nil for a run with one candidate.
func pairedDiffs(run *core.EvalRun, tables map[string]caseTable, itemPass float64, seed uint64) []core.PairedDiff {
	if len(run.Candidates) < 2 {
		return nil
	}
	base := cmp.Or(run.Baseline, run.Candidates[0].Raw)
	var out []core.PairedDiff
	for _, c := range run.Candidates {
		if c.Raw != base {
			out = append(out, pairedDiff(c.Raw, base, tables[c.Raw], tables[base], itemPass, seed))
		}
	}
	return out
}

// pairedDiff is the candidate minus the baseline over the cases both scored, with a bootstrap interval
// over the per-case differences. A case flips when one side's case score reaches itemPass and the other's
// does not. It lists the dev flips only and counts the held-out ones: the stored summary is answered to
// every read key, so it names no held-out case.
func pairedDiff(cand, base string, a, b caseTable, itemPass float64, seed uint64) core.PairedDiff {
	d := core.PairedDiff{Candidate: cand, Baseline: base}
	var diffs []float64
	for _, id := range a.ids() {
		ca, cb := a[id], b[id]
		if cb == nil {
			continue
		}
		sa, sb := ca.score(), cb.score()
		diffs = append(diffs, sa-sb)
		passA, passB := sa >= itemPass, sb >= itemPass
		if passA == passB {
			continue
		}
		if ca.split == core.SplitHoldout || cb.split == core.SplitHoldout {
			d.HoldoutFlips++
			continue
		}
		passes := base
		if passA {
			passes = cand
		}
		d.Flips = append(d.Flips, core.Flip{CaseID: id, Split: ca.split, Passes: passes})
	}
	d.N = len(diffs)
	if d.N > 0 {
		m := mean(diffs)
		lo, hi := stats.Bootstrap(diffs, bootstrapResamples, seed)
		d.Diff, d.Low, d.High = &m, &lo, &hi
	}
	return d
}

// generatedHere reports whether an outcome's output came from a generation call of this run: status ok,
// not reused, not set by a planner and not a recorded candidate's.
func generatedHere(o Outcome) bool {
	if o.Result.Status != core.ResultOK {
		return false
	}
	if o.Item == nil {
		return o.Result.GenCallID != ""
	}
	switch o.Item.Candidate.Kind {
	case core.CandidateRecorded, core.CandidateRecordedRun:
		return false
	}
	return o.Item.Output == nil
}

// nearestRank answers the p quantile of sorted by the nearest rank: the value at rank ceil(p*n).
func nearestRank(sorted []int64, p float64) int64 {
	rank := int(math.Ceil(p * float64(len(sorted))))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1]
}
