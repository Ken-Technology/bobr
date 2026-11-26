// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"math"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// The run's summary. Evals task 09 adds the bootstrap interval, the diffs and the repeats' noise.

// summarize computes the run's summary from x.Finished(): one CandidateSummary per candidate, in run order.
func summarize(x *Exec) *core.RunSummary {
	itemPass := 0.5
	if suite := x.Run.Specs.Suite; suite != nil {
		itemPass = suite.ItemPassOrDefault()
	}
	byCandidate := map[string][]Outcome{}
	for _, o := range x.Finished() {
		byCandidate[o.Result.Candidate] = append(byCandidate[o.Result.Candidate], o)
	}
	sum := &core.RunSummary{Candidates: make([]core.CandidateSummary, 0, len(x.Run.Candidates))}
	for _, c := range x.Run.Candidates {
		cs := core.CandidateSummary{Candidate: c.Raw}
		var scores, codeScores []float64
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
					scores = append(scores, *r.Score)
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
				codeScores = append(codeScores, *r.CodeScore)
			}
			if generatedHere(o) {
				cs.Generated++
				genCost += r.GenCostUSD
				latencies = append(latencies, r.LatencyMS)
			}
		}
		cs.Score, cs.Low, cs.High, cs.Interval = meanWithWilson(scores)
		cs.CodeScored = len(codeScores)
		cs.CodeScore, cs.CodeLow, cs.CodeHigh, _ = meanWithWilson(codeScores)
		if cs.Generated > 0 {
			cs.GenCostPerItemUSD = genCost / float64(cs.Generated)
			slices.Sort(latencies)
			cs.LatencyP50MS, cs.LatencyP95MS = nearestRank(latencies, 0.5), nearestRank(latencies, 0.95)
		}
		sum.Candidates = append(sum.Candidates, cs)
	}
	return sum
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

// meanWithWilson answers the mean of values, nil when there are none, and Wilson's 95% interval when
// every value is 0 or 1 (else the interval is left empty for the bootstrap).
func meanWithWilson(values []float64) (mean, low, high *float64, interval string) {
	if len(values) == 0 {
		return nil, nil, nil, ""
	}
	var total float64
	ones, binary := 0, true
	for _, v := range values {
		total += v
		switch v {
		case 1:
			ones++
		case 0:
		default:
			binary = false
		}
	}
	m := total / float64(len(values))
	if !binary {
		return &m, nil, nil, ""
	}
	lo, hi := stats.Wilson(ones, len(values))
	return &m, &lo, &hi, "wilson"
}

// nearestRank answers the p quantile of sorted by the nearest rank: the value at rank ceil(p*n).
func nearestRank(sorted []int64, p float64) int64 {
	rank := int(math.Ceil(p * float64(len(sorted))))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1]
}
