// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The trajectory checks: code scorers over a trace or session case's transcript (it.Case.Trace), 1 or 0, with no
// text read. trace_tools compares the tools that ran with a list, trace_loops looks for a step run too often, and
// trace_limits checks the step, call, error, cost and duration limits. A reason names steps and tools only.

func init() {
	for typ, check := range map[string]func(core.ScorerSpec, *core.TraceTranscript) (bool, string){
		core.ScorerTraceTools: traceTools, core.ScorerTraceLoops: traceLoops, core.ScorerTraceLimits: traceLimits,
	} {
		RegisterScorer(typ, func(_ *Exec, spec core.ScorerSpec) (Scorer, error) { return traceScorer{spec, check}, nil })
	}
}

type traceScorer struct {
	spec  core.ScorerSpec
	check func(core.ScorerSpec, *core.TraceTranscript) (bool, string)
}

func (s traceScorer) Score(_ context.Context, _ *Exec, it *Item, _ *core.Response) (Scored, error) {
	if it.Case.Trace == nil {
		return Scored{State: core.StateUnscored, Scores: []core.Score{{Name: s.spec.Name, Source: core.ScoreSourceCode,
			State: core.StateUnscored, Reason: "no transcript"}}}, nil
	}
	pass, reason := s.check(s.spec, it.Case.Trace)
	v := 0.0
	if pass {
		v = 1
	}
	value := v
	return Scored{State: core.StateScored, Value: v, Scores: []core.Score{{Name: s.spec.Name, Source: core.ScoreSourceCode,
		State: core.StateScored, Value: &value, Reason: reason}}}, nil
}

// ranTools is the tools that ran, in order: the steps of type tool, each named by its tool, else its name.
func ranTools(tr *core.TraceTranscript) []string {
	var ran []string
	for _, s := range tr.Steps {
		if s.Type == core.SpanTypeTool {
			ran = append(ran, firstOf(s.Tool, s.Name))
		}
	}
	return ran
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// names joins at most 10 names with sep, then "and N more".
func names(list []string, sep string) string {
	if len(list) <= 10 {
		return strings.Join(list, sep)
	}
	return strings.Join(list[:10], sep) + fmt.Sprintf("%sand %d more", sep, len(list)-10)
}

func traceTools(spec core.ScorerSpec, tr *core.TraceTranscript) (bool, string) {
	ran, mode := ranTools(tr), firstOf(spec.Match, core.ToolMatchSuperset)
	count := func(list []string, t string) int {
		n := 0
		for _, x := range list {
			if x == t {
				n++
			}
		}
		return n
	}
	fail := ""
	switch mode {
	case core.ToolMatchSuperset:
		if i := slices.IndexFunc(spec.Tools, func(t string) bool { return !slices.Contains(ran, t) }); i >= 0 {
			fail = spec.Tools[i] + " did not run"
		}
	case core.ToolMatchSubset:
		if i := slices.IndexFunc(ran, func(t string) bool { return !slices.Contains(spec.Tools, t) }); i >= 0 {
			fail = ran[i] + " ran and is not listed"
		}
	case core.ToolMatchUnordered:
		for _, t := range slices.Concat(spec.Tools, ran) {
			if r, l := count(ran, t), count(spec.Tools, t); r != l {
				fail = fmt.Sprintf("%s ran %d times, listed %d", t, r, l)
				break
			}
		}
	case core.ToolMatchStrict:
		if !slices.Equal(ran, spec.Tools) {
			fail = "ran " + names(ran, ", ") + "; listed " + names(spec.Tools, ", ")
		}
	case core.ToolMatchInOrder:
		at := 0
		for i, t := range spec.Tools {
			j := slices.Index(ran[min(at, len(ran)):], t)
			if j < 0 {
				fail = t + " did not run"
				if i > 0 {
					fail += " after " + spec.Tools[i-1]
				}
				break
			}
			at += j + 1
		}
	case core.ToolMatchNone:
		if i := slices.IndexFunc(spec.Tools, func(t string) bool { return slices.Contains(ran, t) }); i >= 0 {
			fail = spec.Tools[i] + " ran"
		}
	default:
		fail = "unknown match " + mode
	}
	if fail != "" {
		return false, fail
	}
	return true, "tools match (" + mode + ")"
}

func traceLoops(spec core.ScorerSpec, tr *core.TraceTranscript) (bool, string) {
	inParent, inARow := core.LoopMaxInParent, core.LoopMaxInARow
	if l := spec.Limits; l != nil {
		inParent, inARow = intOr(l.MaxInParent, inParent), intOr(l.MaxInARow, inARow)
	}
	nameOf := map[string]string{}
	for _, s := range tr.Steps {
		nameOf[s.SpanID] = s.Name
	}
	type group struct {
		keys          []string // in the order they first appear
		count, maxRow map[string]int
		last          string
		row           int
	}
	groups, parents := map[string]*group{}, []string{}
	for _, s := range tr.Steps {
		g := groups[s.ParentSpanID]
		if g == nil {
			g = &group{count: map[string]int{}, maxRow: map[string]int{}}
			groups[s.ParentSpanID] = g
			parents = append(parents, s.ParentSpanID)
		}
		key := s.Type + ":" + s.Name
		if g.count[key] == 0 {
			g.keys = append(g.keys, key)
		}
		g.count[key]++
		if key == g.last {
			g.row++
		} else {
			g.last, g.row = key, 1
		}
		g.maxRow[key] = max(g.maxRow[key], g.row)
	}
	var fails []string
	for _, p := range parents {
		g, parent := groups[p], firstOf(nameOf[p], tr.Name)
		for _, key := range g.keys {
			_, name, _ := strings.Cut(key, ":")
			if n := g.count[key]; n > inParent {
				fails = append(fails, fmt.Sprintf("%s ran %d times under %s", name, n, parent))
			} else if n := g.maxRow[key]; n > inARow {
				fails = append(fails, fmt.Sprintf("%s ran %d times in a row under %s", name, n, parent))
			}
		}
	}
	if len(fails) > 0 {
		return false, names(fails, "; ")
	}
	return true, "no loop"
}

func traceLimits(spec core.ScorerSpec, tr *core.TraceTranscript) (bool, string) {
	l := core.TraceLimits{}
	if spec.Limits != nil {
		l = *spec.Limits
	}
	calls, errs := 0, 0
	for _, s := range tr.Steps {
		if s.Type == core.SpanTypeGeneration {
			calls++
		}
		if s.Status == core.SpanStatusError {
			errs++
		}
	}
	var fails []string
	for _, c := range []struct {
		limit  *int
		n      int
		format string
	}{{l.MaxSteps, len(tr.Steps) + tr.StepsDropped, "%d steps, at most %d"}, {l.MaxCalls, calls, "%d calls, at most %d"},
		{l.MaxErrors, errs, "%d failed steps, at most %d"}} {
		if c.limit != nil && c.n > *c.limit {
			fails = append(fails, fmt.Sprintf(c.format, c.n, *c.limit))
		}
	}
	if l.MaxCostUSD != nil && tr.CostUSD > *l.MaxCostUSD {
		fails = append(fails, fmt.Sprintf("cost $%g, at most $%g", tr.CostUSD, *l.MaxCostUSD))
	}
	if l.MaxDurationMS != nil && tr.DurationMS > *l.MaxDurationMS {
		fails = append(fails, fmt.Sprintf("%d ms, at most %d ms", tr.DurationMS, *l.MaxDurationMS))
	}
	if len(fails) > 0 {
		return false, strings.Join(fails, "; ")
	}
	return true, "within limits"
}

// intOr answers *v, or def when v is nil.
func intOr(v *int, def int) int {
	if v == nil {
		return def
	}
	return *v
}
