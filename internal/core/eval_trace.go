// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"slices"
	"time"
)

// Evals on whole traces and sessions: the trace_tools match modes, the online settle range, the answer of a
// dataset write from traces, and the subject rules of a rubric or suite spec.

// trace_tools' match modes.
const (
	ToolMatchSuperset  = "superset"  // every listed tool ran (the default)
	ToolMatchSubset    = "subset"    // no tool outside the list ran
	ToolMatchUnordered = "unordered" // the tools that ran are the list, as a multiset
	ToolMatchStrict    = "strict"    // the tools that ran, in order, are the list
	ToolMatchInOrder   = "in_order"  // the list appears in order, other tools allowed between
	ToolMatchNone      = "none"      // no listed tool ran
)

// ToolMatchModes lists trace_tools' match modes.
var ToolMatchModes = []string{ToolMatchSuperset, ToolMatchSubset, ToolMatchUnordered, ToolMatchStrict, ToolMatchInOrder, ToolMatchNone}

// How long after its end a trace (or a session's last trace) is scored online.
const (
	MinSettle            = 10 * time.Second // the shortest settle a suite may set
	MaxSettle            = 24 * time.Hour   // the longest settle a suite may set
	DefaultTraceSettle   = 2 * time.Minute  // a trace suite's settle when it sets none
	DefaultSessionSettle = 10 * time.Minute // a session suite's settle when it sets none
)

// maxSuiteWhere is the longest where a trace or session suite may set, in bytes.
const maxSuiteWhere = 2048

// TraceCaseCounts is addCasesFromTraces' answer: the case counts and the skipped traces or sessions by reason.
type TraceCaseCounts struct {
	Added     int            `json:"added"`
	Changed   int            `json:"changed"`
	Unchanged int            `json:"unchanged"`
	Skipped   map[string]int `json:"skipped"` // never null; keys are the Skip* reasons
}

// traceScorers are the scorer types that read a trace.
var traceScorers = []string{ScorerTraceTools, ScorerTraceLoops, ScorerTraceLimits}

// ValidateEvalSubject adds the subject rules of a rubric or suite spec to p. spec is a *RubricSpec or a
// *SuiteSpec; any other value adds nothing. Task 75 calls it from evals' validation.
func ValidateEvalSubject(p *problems, spec any) {
	switch s := spec.(type) {
	case *RubricSpec:
		if s != nil {
			validSubject(p, s.Subject)
		}
	case *SuiteSpec:
		if s != nil {
			validateSuiteSubject(p, s)
		}
	}
}

// validSubject adds a problem and answers false when subject is not "", call, trace or session.
func validSubject(p *problems, subject string) bool {
	if subject == "" || slices.Contains(EvalSubjects, subject) {
		return true
	}
	p.add("subject", "must be call, trace or session, got %q", subject)
	return false
}

func validateSuiteSubject(p *problems, s *SuiteSpec) {
	if !validSubject(p, s.Subject) {
		return
	}
	subject := s.Subject
	if subject == "" {
		subject = SubjectCall
	}
	var settle string
	if s.Online != nil {
		settle = s.Online.Settle
	}
	if subject == SubjectCall {
		if s.Operation == "" {
			p.add("operation", "required on a call suite")
		}
		if s.Where != "" {
			p.add("where", "only a trace or session suite takes where")
		}
		if settle != "" {
			p.add("online.settle", "only a trace or session suite takes settle")
		}
	} else {
		if s.Operation != "" {
			p.add("operation", "a %s suite names no operation", subject)
		}
		if len(s.Where) > maxSuiteWhere {
			p.add("where", "takes at most %d bytes", maxSuiteWhere)
		}
	}
	if settle != "" {
		if d, err := time.ParseDuration(settle); err != nil {
			p.add("online.settle", "must be a Go duration such as 2m, got %q", settle)
		} else if d < MinSettle || d > MaxSettle {
			p.add("online.settle", "must be from 10s to 24h, got %s", settle)
		}
	}
	for i := range s.Scorers {
		validateTraceScorer(p, fmt.Sprintf("scorers[%d]", i), &s.Scorers[i], subject)
	}
}

// validateTraceScorer checks the trace fields of one scorer of a suite of subject.
func validateTraceScorer(p *problems, field string, sc *ScorerSpec, subject string) {
	if subject == SubjectCall && slices.Contains(traceScorers, sc.Type) {
		p.add(field+".type", "%s reads a trace: the suite's subject must be trace or session", sc.Type)
	}
	if sc.Type != ScorerTraceTools {
		if len(sc.Tools) > 0 {
			p.add(field+".tools", "only trace_tools takes tools")
		}
		if sc.Match != "" {
			p.add(field+".match", "only trace_tools takes match")
		}
	}
	if sc.Limits != nil && sc.Type != ScorerTraceLoops && sc.Type != ScorerTraceLimits {
		p.add(field+".limits", "only trace_loops and trace_limits take limits")
	}
	switch sc.Type {
	case ScorerTraceTools:
		if len(sc.Tools) == 0 {
			p.add(field+".tools", "trace_tools needs at least one tool")
		}
		for j, tool := range sc.Tools {
			if tool == "" {
				p.add(fmt.Sprintf("%s.tools[%d]", field, j), "must not be empty")
			}
		}
		if sc.Match != "" && !slices.Contains(ToolMatchModes, sc.Match) {
			p.add(field+".match", "must be one of superset, subset, unordered, strict, in_order or none, got %q", sc.Match)
		}
	case ScorerTraceLoops:
		l := sc.Limits
		if l == nil {
			return
		}
		if l.MaxSteps != nil || l.MaxCalls != nil || l.MaxErrors != nil || l.MaxCostUSD != nil || l.MaxDurationMS != nil {
			p.add(field+".limits", "trace_loops takes only max_in_parent and max_in_a_row")
		}
		for _, f := range []struct {
			name string
			v    *int
		}{{"max_in_parent", l.MaxInParent}, {"max_in_a_row", l.MaxInARow}} {
			if f.v != nil && *f.v < 1 {
				p.add(field+".limits."+f.name, "must be 1 or more, got %d", *f.v)
			}
		}
	case ScorerTraceLimits:
		var l TraceLimits
		if sc.Limits != nil {
			l = *sc.Limits
		}
		if l.MaxSteps == nil && l.MaxCalls == nil && l.MaxErrors == nil && l.MaxCostUSD == nil && l.MaxDurationMS == nil {
			p.add(field+".limits", "trace_limits needs at least one of max_steps, max_calls, max_errors, max_cost_usd and max_duration_ms")
		}
		if l.MaxInParent != nil || l.MaxInARow != nil {
			p.add(field+".limits", "trace_limits takes no max_in_parent or max_in_a_row")
		}
		for _, f := range []struct {
			name string
			v    any
			neg  bool
		}{
			{"max_steps", deref(l.MaxSteps), l.MaxSteps != nil && *l.MaxSteps < 0},
			{"max_calls", deref(l.MaxCalls), l.MaxCalls != nil && *l.MaxCalls < 0},
			{"max_errors", deref(l.MaxErrors), l.MaxErrors != nil && *l.MaxErrors < 0},
			{"max_cost_usd", deref(l.MaxCostUSD), l.MaxCostUSD != nil && !(*l.MaxCostUSD >= 0)}, // written so NaN fails
			{"max_duration_ms", deref(l.MaxDurationMS), l.MaxDurationMS != nil && *l.MaxDurationMS < 0},
		} {
			if f.neg {
				p.add(field+".limits."+f.name, "must be 0 or more, got %v", f.v)
			}
		}
	}
}

// deref answers *v, or the zero value when v is nil.
func deref[T any](v *T) T {
	if v == nil {
		var zero T
		return zero
	}
	return *v
}
