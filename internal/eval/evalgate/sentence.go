// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evalgate

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Sentence says a verdict in one sentence: passed, failed or undecided, against what and by how much, and the
// first reason when it did not pass. It reads only the verdict's own fields and reasons. Numbers have 3 decimals,
// a difference its sign, money a $, a share a percent and a time minutes in UTC. A verdict that read the code score
// (the judges not counting) says its score or difference is on the code checks. A gate with max_drop 0 says it allows
// no drop, and a tie it can never settle says to allow a small drop.
func Sentence(v core.RunVerdict) string {
	c := v.Candidate
	on := onChecks(v)
	var s string
	switch {
	case v.Against == core.AgainstNone && hasReason(v, core.ReasonIsBaseline):
		return c + " is the baseline the other candidates are compared with."
	case v.Against == core.AgainstNone:
		return c + " has no result: the run has no other candidate to compare it with, and the suite sets no minimum score."
	case v.Result == core.RunResultPassed && v.Against == core.AgainstBaseline:
		s = fmt.Sprintf("%s passed: as good as %s%s (%s%s; %s).", c, v.Baseline, on, versus(v, ", "), signed(v.Diff), allowed(v))
	case v.Result == core.RunResultPassed:
		s = fmt.Sprintf("%s passed: its score %s clears the suite's min %s%s.", c, scoreRange(v), plain(v.Min), on)
	case v.Result == core.RunResultFailed:
		s = c + " failed: " + failedWhy(v)
	default:
		s = c + " is undecided: " + undecidedWhy(v)
	}
	if v.Against == core.AgainstBaseline {
		s += costClause(v)
	}
	return s
}

// failedWhy words the first line that failed the verdict.
func failedWhy(v core.RunVerdict) string {
	for _, r := range v.Reasons {
		if r.Effect != core.EffectFails {
			continue
		}
		switch r.Code {
		case core.ReasonDiff:
			d := r.Value
			if d == nil {
				d = v.Diff
			}
			if d != nil {
				return fmt.Sprintf("%s worse than %s%s (%s%s).", num(math.Abs(*d)), v.Baseline, onChecks(v), versus(v, "; "), allowed(v))
			}
		case core.ReasonScoreVsMin:
			return fmt.Sprintf("its score %s is below the suite's min %s%s.", scoreRange(v), plain(v.Min), onChecks(v))
		case core.ReasonCostOver:
			if r.Value != nil && r.Limit != nil {
				return fmt.Sprintf("its cost per item $%s is above the limit $%s.", usd(*r.Value), usd(*r.Limit))
			}
		case core.ReasonLatencyOver:
			if r.Value != nil && r.Limit != nil {
				return fmt.Sprintf("its p95 latency %d ms is above the limit %d ms.", int64(*r.Value), int64(*r.Limit))
			}
		}
	}
	return "it did not clear the suite's bar."
}

// undecidedWhy words the first line that blocked the verdict, else why its interval does not settle it and how
// many more cases would.
func undecidedWhy(v core.RunVerdict) string {
	for _, r := range v.Reasons {
		if r.Effect == core.EffectBlocks {
			return blockedWhy(v, r)
		}
	}
	var s string
	switch {
	case v.Against == core.AgainstBaseline && v.DiffLow != nil && v.MaxDrop != nil && *v.DiffLow < -*v.MaxDrop:
		if *v.MaxDrop == 0 {
			s = fmt.Sprintf("the difference %s [%s, %s] on %s%s could still be a drop, and this suite's gate allows no drop",
				signed(v.Diff), signed(v.DiffLow), signed(v.DiffHigh), cases(v.N), onChecks(v))
			// With no drop allowed no number of cases settles a tie: the gate estimates none (needMore: the gap is 0). A
			// tie is a level difference, rounding aside, not NeedMore 0: a candidate off level whose interval is skewed
			// below 0 gets no estimate either, and a mean with rounding left in it gets a wild one.
			if v.Diff != nil && math.Abs(*v.Diff) < 1e-9 {
				return s + "; more cases will not settle a tie: allow a small drop with max_drop in the suite's gate, such as 0.02."
			}
			break
		}
		s = fmt.Sprintf("the difference %s [%s, %s] on %s could still be a drop of more than %s%s",
			signed(v.Diff), signed(v.DiffLow), signed(v.DiffHigh), cases(v.N), plain(v.MaxDrop), onChecks(v))
	case v.Min != nil && v.Score != nil:
		s = fmt.Sprintf("its score %s could still be below the suite's min %s%s", scoreRange(v), plain(v.Min), onChecks(v))
	default:
		s = "the numbers do not settle it yet"
	}
	if v.NeedMore > 0 {
		noun := "cases"
		if v.NeedMore == 1 {
			noun = "case"
		}
		return fmt.Sprintf("%s; about %d more %s would settle it.", s, v.NeedMore, noun)
	}
	return s + "."
}

// fixedWhy words the blocking lines that carry no field and whose gate text does not read well after "is
// undecided:".
var fixedWhy = map[string]string{
	core.ReasonRunCapReached: "the run reached its spending cap before it finished.",
	core.ReasonImportedRun:   "the run is imported, and imported scores never decide a result.",
	core.ReasonNoSuite:       "the run has no suite, so there are no checks to read.",
	core.ReasonNoScoreCounts: "no score counts: no judge is trusted yet and the suite has no code check.",
	core.ReasonNoSummary:     "the run has no numbers yet.",
}

// blockedWhy words one blocking line. A line whose gate text already reads as a sentence (run_running, run_paused,
// run_failed, run_status), or one that lacks the fields its wording needs, is its text and a full stop.
func blockedWhy(v core.RunVerdict, r core.VerdictReason) string {
	if s, ok := fixedWhy[r.Code]; ok {
		return s
	}
	switch r.Code {
	case core.ReasonRunPausedDailyCap:
		if r.Until != nil {
			return "the run is paused by the daily test cap until " + r.Until.UTC().Format("2006-01-02 15:04 UTC") + "."
		}
	case core.ReasonRunStopped:
		if r.Why != "" {
			return "the run was stopped (" + r.Why + ")."
		}
		return "the run was stopped."
	case core.ReasonBaselineImported:
		return "the baseline " + r.Candidate + " is an imported run, and imported scores never decide a result."
	case core.ReasonWrongSplit:
		return fmt.Sprintf("the run is on the %s split, and the result reads the %s split.", r.Split, r.WantSplit)
	case core.ReasonGraderErrors:
		if r.Count != nil && r.Of != nil && r.Limit != nil {
			return fmt.Sprintf("the checks could not score %d of %d items of %s, more than the %s allowed.", *r.Count, *r.Of, r.Candidate, percent(*r.Limit))
		}
	case core.ReasonGenerationErrors:
		if r.Count != nil && r.Of != nil && r.Limit != nil {
			return fmt.Sprintf("%s failed to answer %d of %d items, more than the %s allowed.", r.Candidate, *r.Count, *r.Of, percent(*r.Limit))
		}
	case core.ReasonTooFewCases:
		if r.Count != nil && r.Limit != nil {
			if v.Against == core.AgainstBaseline {
				return fmt.Sprintf("only %s scored by both sides; the gate needs %d.", casesWere(*r.Count), int(*r.Limit))
			}
			return fmt.Sprintf("only %s scored; the gate needs %d.", casesWere(*r.Count), int(*r.Limit))
		}
	}
	return r.Text + "."
}

// costClause compares the two sides' cost per generated item as a whole percent; "" when a side generated nothing
// in the run, the baseline cost nothing, or the difference is under 1%.
func costClause(v core.RunVerdict) string {
	if v.CostPerItemUSD == nil || v.BaselineCostPerItemUSD == nil || *v.BaselineCostPerItemUSD <= 0 {
		return ""
	}
	diff := (*v.CostPerItemUSD / *v.BaselineCostPerItemUSD - 1) * 100
	switch pct := int(math.Round(math.Abs(diff))); {
	case math.Abs(diff) < 1:
		return ""
	case diff < 0:
		return fmt.Sprintf(" It costs %d%% less per item.", pct)
	default:
		return fmt.Sprintf(" It costs %d%% more per item.", pct)
	}
}

// versus writes "<score> vs <baseline score>" and sep, or "" when a side has no score.
func versus(v core.RunVerdict, sep string) string {
	if v.Score == nil || v.BaselineScore == nil {
		return ""
	}
	return num(*v.Score) + " vs " + num(*v.BaselineScore) + sep
}

// scoreRange writes "<score> [<low>, <high>]".
func scoreRange(v core.RunVerdict) string {
	return fmt.Sprintf("%s [%s, %s]", plain(v.Score), plain(v.Low), plain(v.High))
}

// plain writes a number with 3 decimals, or - for none.
func plain(p *float64) string {
	if p == nil {
		return "-"
	}
	return num(*p)
}

// signed writes a number with 3 decimals and its sign, or - for none.
func signed(p *float64) string {
	if p == nil {
		return "-"
	}
	s := num(*p)
	if !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return s
}

// percent writes a share as a percent with at most one decimal: 0.1 is 10%, 0.125 is 12.5%.
func percent(share float64) string {
	return strconv.FormatFloat(math.Round(share*1000)/10, 'f', -1, 64) + "%"
}

// cases writes "1 case" or "n cases".
func cases(n int) string {
	if n == 1 {
		return "1 case"
	}
	return strconv.Itoa(n) + " cases"
}

// casesWere writes "1 case was" or "n cases were".
func casesWere(n int) string {
	if n == 1 {
		return "1 case was"
	}
	return strconv.Itoa(n) + " cases were"
}

// onChecks is " on the code checks" for a verdict that read the code score, else "".
func onChecks(v core.RunVerdict) string {
	if v.Measure == core.MeasureCodeScore {
		return " on the code checks"
	}
	return ""
}

// allowed says the drop the gate allows: "a drop of at most 0.050 is allowed", or "this suite's gate allows no drop"
// for a max_drop of 0, under which a candidate level with its baseline passes only when it scores the same on every
// case.
func allowed(v core.RunVerdict) string {
	if v.MaxDrop != nil && *v.MaxDrop == 0 {
		return "this suite's gate allows no drop"
	}
	return "a drop of at most " + plain(v.MaxDrop) + " is allowed"
}

// hasReason reports whether the verdict has a line of code.
func hasReason(v core.RunVerdict, code string) bool {
	for _, r := range v.Reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}
