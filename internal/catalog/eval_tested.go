// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// printTested writes what the run tested, after the run's first line and its result: the data, each side, each
// check and the bar. Nothing when t is nil.
func printTested(w io.Writer, t *core.RunTested) error {
	if t == nil {
		return nil
	}
	var b strings.Builder
	b.WriteString("tested: " + testedLine(t) + "\n")
	if len(t.Sides) > 0 {
		b.WriteString("sides:\n")
		for _, s := range t.Sides {
			fmt.Fprintf(&b, "  %s %s: %s\n", s.Role, s.Candidate, testedRan(s.Ran))
		}
	}
	if len(t.Checks) > 0 {
		b.WriteString("checks:\n")
		for _, c := range t.Checks {
			fmt.Fprintf(&b, "  %s (%s): %s\n", c.Name, testedCheckNote(c), c.Says)
		}
	}
	if t.Gate != nil {
		b.WriteString(testedBar(t) + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// testedLine is the data a run tested: "operation support.reply, dataset gold, 33 of 120 cases, split dev, ...".
func testedLine(t *core.RunTested) string {
	var parts []string
	if t.Operation != "" {
		parts = append(parts, "operation "+t.Operation)
	}
	if t.Subject != "" && t.Subject != core.SubjectCall {
		parts = append(parts, "subject "+t.Subject)
	}
	if t.Dataset != "" {
		parts = append(parts, "dataset "+t.Dataset)
	}
	if t.DatasetCases != nil {
		parts = append(parts, fmt.Sprintf("%d of %s", t.Cases, plural(*t.DatasetCases, "case")))
	} else {
		parts = append(parts, plural(t.Cases, "case"))
	}
	if t.Split != "" {
		parts = append(parts, "split "+t.Split)
	}
	if t.SampleN > 0 {
		parts = append(parts, fmt.Sprintf("a sample of %d", t.SampleN))
	}
	if t.DatasetAsOf != nil {
		parts = append(parts, "as of "+t.DatasetAsOf.UTC().Format(time.DateOnly))
	}
	if t.Repeats > 0 {
		parts = append(parts, plural(t.Repeats, "repeat"))
	}
	return strings.Join(parts, ", ")
}

// testedRan is what one side ran, in words; "not recorded" for a run started before bobr recorded it.
func testedRan(r *core.CandidateRan) string {
	switch {
	case r == nil:
		return "not recorded"
	case r.Error != "":
		return "could not be resolved at start: " + r.Error
	case r.Source == core.RanRecorded && r.RecordedRun != "":
		return "the answers recorded in run " + r.RecordedRun
	case r.Source == core.RanRecorded:
		return "the answers recorded on each case"
	case r.Source == core.RanRunner && r.Model != "":
		return "runner " + r.Runner + ", model " + r.Model
	case r.Source == core.RanRunner:
		return "runner " + r.Runner
	}
	var parts []string
	if r.Variant != "" {
		parts = append(parts, "variant "+r.Variant)
	}
	if r.Model != "" {
		m := r.Model
		if r.ModelVersion > 0 {
			m += fmt.Sprintf(" v%d", r.ModelVersion)
		}
		parts = append(parts, m)
	}
	switch {
	case r.Thinking != "" && r.ThinkingSent != "" && r.ThinkingSent != r.Thinking:
		parts = append(parts, fmt.Sprintf("thinking %s (sent %s)", r.Thinking, r.ThinkingSent))
	// The model has no thinking control: nothing was sent. Asking none of it is what its calls get anyway.
	case r.Thinking != "" && r.Thinking != core.ThinkingNone && r.ThinkingSent == "":
		parts = append(parts, fmt.Sprintf("thinking %s (not sent)", r.Thinking))
	case r.Thinking != "":
		parts = append(parts, "thinking "+string(r.Thinking))
	case r.ThinkingSent != "":
		parts = append(parts, "thinking sent "+string(r.ThinkingSent))
	}
	if r.Prompt != "" {
		p := "prompt " + r.Prompt
		if r.PromptVersion > 0 {
			p += fmt.Sprintf(" v%d", r.PromptVersion)
		}
		if r.PromptLabel != "" {
			p += " (label " + r.PromptLabel + ")"
		}
		parts = append(parts, p)
	}
	if r.MaxTokens > 0 {
		parts = append(parts, fmt.Sprintf("max tokens %d", r.MaxTokens))
	}
	if r.Temperature != nil {
		parts = append(parts, "temperature "+strconv.FormatFloat(*r.Temperature, 'f', -1, 64))
	}
	if len(r.Vendors) > 0 {
		parts = append(parts, "vendors "+strings.Join(r.Vendors, " then "))
	}
	if len(parts) == 0 {
		return "the operation's settings"
	}
	return strings.Join(parts, ", ")
}

// testedCheckNote is what goes in a check's brackets: its kind (a judge with its version and models), required,
// sufficient, a weight other than 1, and for a judge whether its scores count.
func testedCheckNote(c core.RunCheck) string {
	parts := []string{"code"}
	if c.Kind == core.CheckKindJudge {
		j := fmt.Sprintf("judge %s v%d", c.Judge, c.JudgeVersion)
		if len(c.JudgeModels) > 0 {
			j += " on " + strings.Join(c.JudgeModels, " and ")
		}
		parts[0] = j
	}
	if c.Required {
		parts = append(parts, "required")
	}
	if c.Sufficient {
		parts = append(parts, "sufficient")
	}
	if c.Weight != 0 && c.Weight != 1 {
		parts = append(parts, "weight "+strconv.FormatFloat(c.Weight, 'f', -1, 64))
	}
	if c.Kind == core.CheckKindJudge {
		switch {
		case c.Type == core.ScorerPairwise:
			parts = append(parts, "shown, never counted")
		case c.Counts:
			parts = append(parts, "counts")
		case c.JudgeStatus == core.JudgeGate:
			parts = append(parts, "at gate, but not counted while another judge is below gate")
		default:
			parts = append(parts, cmp.Or(c.JudgeStatus, core.JudgeUncalibrated)+": shown, not counted")
		}
	}
	return strings.Join(parts, ", ")
}

// testedBar is the bar to pass: what a case needs, and what the gate reads with its defaults filled.
func testedBar(t *core.RunTested) string {
	g := t.Gate
	drop := fmt.Sprintf("a drop of at most %.3f", g.MaxDrop)
	if g.MaxDrop == 0 {
		drop = "no drop allowed"
	}
	parts := []string{"split " + g.Split, "at least " + plural(g.MinN, "case"), drop}
	if g.Min != nil {
		parts = append(parts, fmt.Sprintf("min %.3f", *g.Min))
	}
	if g.MaxGraderErrors != nil && g.MaxErrors != nil {
		parts = append(parts, fmt.Sprintf("at most %s grader errors and %s errors", testedShare(*g.MaxGraderErrors), testedShare(*g.MaxErrors)))
	}
	if g.MaxCostUSD > 0 {
		parts = append(parts, "cost per item at most "+usd(g.MaxCostUSD))
	}
	if g.MaxLatencyMS > 0 {
		parts = append(parts, fmt.Sprintf("p95 latency at most %d ms", g.MaxLatencyMS))
	}
	return fmt.Sprintf("bar: a case passes at %.3f; the gate reads %s", t.ItemPass, strings.Join(parts, ", "))
}

// testedShare writes a share as a percent with at most one decimal: 0.1 is "10%".
func testedShare(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/10, 'f', -1, 64) + "%"
}
