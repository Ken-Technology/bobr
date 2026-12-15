// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// runTested answers what run tested, for GET /admin/v1/eval/runs/{id}.
func (a *API) runTested(ctx context.Context, run *core.EvalRun) (*core.RunTested, error) {
	return testedOf(ctx, a.p.Store, run)
}

// testedOf answers what run tested: the operation, the data, each check in words and each side. st reads the
// judges' calibrations and the case counts. A dataset deleted since the run leaves DatasetCases nil. An error is a
// store failure.
func testedOf(ctx context.Context, st core.Store, run *core.EvalRun) (*core.RunTested, error) {
	t := &core.RunTested{
		Dataset: run.Dataset, DatasetAsOf: run.DatasetAsOf, Split: run.Split, SampleN: run.SampleN, Repeats: run.Repeats,
		ItemPass: 0.5, SuiteVersion: run.SuiteVersion, Checks: []core.RunCheck{}, Sides: testedSides(run),
	}
	if s := run.Specs.Suite; s != nil {
		t.Operation, t.Subject, t.ItemPass = s.Operation, s.Subject, s.ItemPassOrDefault()
		g := evalgate.GateOf(s.Gate)
		t.Gate = &g
		checks, err := testedChecks(ctx, st, run)
		if err != nil {
			return nil, err
		}
		t.Checks = checks
	}
	n, err := st.CountRunCases(ctx, run.Project, run.ID)
	if err != nil {
		return nil, err
	}
	t.Cases = n
	if run.Dataset != "" {
		total, err := st.CountDatasetCases(ctx, run.Project, run.Dataset, "", run.DatasetAsOf)
		switch {
		case errors.Is(err, core.ErrNotFound):
		case err != nil:
			return nil, err
		default:
			t.DatasetCases = &total
		}
	}
	return t, nil
}

// testedChecks answers the suite's checks in suite order. A judge check counts when the gate counts the judges
// (every judge of the suite at status gate); a pairwise check never counts; a code check always does.
func testedChecks(ctx context.Context, st core.Store, run *core.EvalRun) ([]core.RunCheck, error) {
	judgesCount, _, err := evalgate.JudgesCount(ctx, st, run)
	if err != nil {
		return nil, err
	}
	status := map[string]string{}
	checks := make([]core.RunCheck, 0, len(run.Specs.Suite.Scorers))
	for _, sc := range run.Specs.Suite.Scorers {
		c := core.RunCheck{Name: sc.Name, Type: sc.Type, Kind: core.CheckKindCode, Required: sc.Required,
			Sufficient: sc.Sufficient, Weight: sc.Weight, Counts: true}
		var rj *core.RunJudge
		if sc.Type == core.ScorerJudge || sc.Type == core.ScorerPairwise {
			if j, ok := run.Specs.Judges[sc.Judge]; ok {
				rj = &j
				c.JudgeVersion, c.Criteria = j.Version, j.Rubric.Criteria
				if j.Spec.Model != "" {
					c.JudgeModels = []string{j.Spec.Model}
				} else if len(j.Spec.Panel) > 0 {
					c.JudgeModels = append([]string(nil), j.Spec.Panel...)
				}
			}
			if _, ok := status[sc.Judge]; !ok {
				s, _, err := evalgate.JudgeStatus(ctx, st, run, sc.Judge)
				if err != nil {
					return nil, err
				}
				status[sc.Judge] = s
			}
			c.Kind, c.Judge, c.JudgeStatus = core.CheckKindJudge, sc.Judge, status[sc.Judge]
			c.Counts = sc.Type == core.ScorerJudge && judgesCount
		}
		c.Says = checkSays(sc, rj)
		checks = append(checks, c)
	}
	return checks, nil
}

// testedSides answers one side per candidate in run order; the baseline is the run's, else its first candidate.
func testedSides(run *core.EvalRun) []core.RunSide {
	sides := make([]core.RunSide, 0, len(run.Candidates))
	if len(run.Candidates) == 0 {
		return sides
	}
	base := cmp.Or(run.Baseline, run.Candidates[0].Raw)
	for _, c := range run.Candidates {
		role := core.SideCandidate
		if c.Raw == base {
			role = core.SideBaseline
		}
		sides = append(sides, core.RunSide{Candidate: c.Raw, Role: role, Kind: c.Kind, Ran: c.Ran})
	}
	return sides
}

// checkSays answers what a check checks, in one plain sentence. rj is the judge the run copied for a judge or
// pairwise check, nil when there is none.
func checkSays(sc core.ScorerSpec, rj *core.RunJudge) string {
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	quote := func(s string) string { return `"` + s + `"` }
	switch sc.Type {
	case core.ScorerRegex:
		return "the answer matches " + quote(sc.Pattern)
	case core.ScorerExact:
		if sc.Value != "" {
			return "the answer is " + quote(sc.Value) + ", ignoring spaces at either end"
		}
		return "the answer is the case's expected answer, ignoring spaces at either end"
	case core.ScorerContains:
		if sc.Value != "" {
			return "the answer contains " + quote(sc.Value)
		}
		return "the answer contains the case's expected answer"
	case core.ScorerJSONValid:
		return "the answer is valid JSON"
	case core.ScorerJSONSchema:
		return "the answer is JSON that matches the check's schema"
	case core.ScorerJSONFields:
		if len(sc.Fields) > 0 {
			return "the answer's JSON has the expected values of " + strings.Join(sc.Fields, ", ") + "; it scores the share that match"
		}
		return "the answer's JSON has the expected value of every field of the expected answer; it scores the share that match"
	case core.ScorerNumeric:
		switch {
		case sc.Min != nil && sc.Max != nil:
			return "the answer is a number from " + num(*sc.Min) + " to " + num(*sc.Max)
		case sc.Min != nil:
			return "the answer is a number of at least " + num(*sc.Min)
		case sc.Max != nil:
			return "the answer is a number of at most " + num(*sc.Max)
		}
		return "the answer is a number"
	case core.ScorerLength:
		switch {
		case sc.Min != nil && sc.Max != nil:
			return "the answer is from " + num(*sc.Min) + " to " + num(*sc.Max) + " characters long"
		case sc.Min != nil:
			return "the answer is at least " + num(*sc.Min) + " characters long"
		case sc.Max != nil:
			return "the answer is at most " + num(*sc.Max) + " characters long"
		}
		return "the answer's length is counted, with no bound"
	case core.ScorerJudge:
		if q := firstQuestion(rj); q != "" {
			return "judge " + sc.Judge + " asks: " + q
		}
		return "judge " + sc.Judge + " grades the answer"
	case core.ScorerPairwise:
		if q := firstQuestion(rj); q != "" {
			return "judge " + sc.Judge + " compares the answer with the baseline's, asking: " + q
		}
		return "judge " + sc.Judge + " compares the answer with the baseline's"
	case core.ScorerTraceTools:
		tools := strings.Join(sc.Tools, ", ")
		switch cmp.Or(sc.Match, core.ToolMatchSuperset) {
		case core.ToolMatchSubset:
			return "no tool ran outside these: " + tools
		case core.ToolMatchUnordered:
			return "the tools that ran are exactly these, in any order: " + tools
		case core.ToolMatchStrict:
			return "the tools that ran are exactly these, in this order: " + tools
		case core.ToolMatchInOrder:
			return "these tools ran in this order, others allowed between: " + tools
		case core.ToolMatchNone:
			return "none of these tools ran: " + tools
		}
		return "every one of these tools ran: " + tools
	case core.ScorerTraceLoops:
		inParent, inARow := core.LoopMaxInParent, core.LoopMaxInARow
		if l := sc.Limits; l != nil {
			if l.MaxInParent != nil {
				inParent = *l.MaxInParent
			}
			if l.MaxInARow != nil {
				inARow = *l.MaxInARow
			}
		}
		return fmt.Sprintf("no step ran more than %d times under one parent or more than %d times in a row", inParent, inARow)
	case core.ScorerTraceLimits:
		var parts []string
		if l := sc.Limits; l != nil {
			if l.MaxSteps != nil {
				parts = append(parts, fmt.Sprintf("at most %d steps", *l.MaxSteps))
			}
			if l.MaxCalls != nil {
				parts = append(parts, fmt.Sprintf("at most %d calls", *l.MaxCalls))
			}
			if l.MaxErrors != nil {
				parts = append(parts, fmt.Sprintf("at most %d failed steps", *l.MaxErrors))
			}
			if l.MaxCostUSD != nil {
				parts = append(parts, "a cost of at most $"+num(*l.MaxCostUSD))
			}
			if l.MaxDurationMS != nil {
				parts = append(parts, fmt.Sprintf("a duration of at most %d ms", *l.MaxDurationMS))
			}
		}
		switch len(parts) {
		case 0:
			return "the trace is held to no limit"
		case 1:
			return "the trace has " + parts[0]
		}
		return "the trace has " + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
	}
	return "a " + sc.Type + " check"
}

// firstQuestion answers the copied rubric's first question, with " (and N more question[s])" when it has more;
// "" when there is no rubric or no question.
func firstQuestion(rj *core.RunJudge) string {
	if rj == nil || len(rj.Rubric.Criteria) == 0 || rj.Rubric.Criteria[0].Question == "" {
		return ""
	}
	q := rj.Rubric.Criteria[0].Question
	switch more := len(rj.Rubric.Criteria) - 1; more {
	case 0:
	case 1:
		q += " (and 1 more question)"
	default:
		q += fmt.Sprintf(" (and %d more questions)", more)
	}
	return q
}
