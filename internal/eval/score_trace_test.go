// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// tShape is the transcript shape of examples/traces/agent-run.json's trace $T: a model call, lookup_order, a
// retrieval, a failed refund and the gateway call merged with its span.
func tShape() *core.TraceTranscript {
	const root = "b7ad6b7169203331"
	step := func(id, typ, name, tool, status string) core.TranscriptStep {
		return core.TranscriptStep{SpanID: id, ParentSpanID: root, Depth: 1, Type: typ, Name: name, Tool: tool, Status: status}
	}
	return &core.TraceTranscript{TraceID: "0af7651916cd43dd8448eb211c80319c", Name: "invoke_agent support-bot", DurationMS: 2000, CostUSD: 0.5,
		Steps: []core.TranscriptStep{
			step("00f067aa0ba90201", core.SpanTypeGeneration, "chat", "", "ok"),
			step("00f067aa0ba90202", core.SpanTypeTool, "execute_tool lookup_order", "lookup_order", "ok"),
			step("00f067aa0ba90203", "retrieval", "retrieval", "", "ok"),
			step("00f067aa0ba90204", core.SpanTypeTool, "execute_tool refund", "refund", "error"),
			step("00f067aa0ba90205", core.SpanTypeGeneration, "support.reply", "", "ok"),
		}}
}

// lShape is the shape of examples/traces/agent-loop.json's trace $L: chat then lookup_order, twelve times.
func lShape() *core.TraceTranscript {
	tr := &core.TraceTranscript{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Name: "invoke_agent loop-bot", DurationMS: 13000}
	for range 12 {
		tr.Steps = append(tr.Steps,
			core.TranscriptStep{SpanID: "c", ParentSpanID: "a3ce929d0e0e4736", Depth: 1, Type: core.SpanTypeGeneration, Name: "chat", Status: "ok"},
			core.TranscriptStep{SpanID: "t", ParentSpanID: "a3ce929d0e0e4736", Depth: 1, Type: core.SpanTypeTool,
				Name: "execute_tool lookup_order", Tool: "lookup_order", Status: "ok"})
	}
	return tr
}

// traceScore scores tr with spec through its registered factory.
func traceScore(t *testing.T, spec core.ScorerSpec, tr *core.TraceTranscript) Scored {
	t.Helper()
	f, ok := scorerFor(spec.Type)
	if !ok {
		t.Fatalf("scorer type %s has no factory", spec.Type)
	}
	sc, err := f(testExec(0), spec)
	if err != nil {
		t.Fatal(err)
	}
	ans, err := sc.Score(context.Background(), testExec(0), &Item{ResultID: "res-1", Case: core.Case{ID: "c01", Trace: tr}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// wantScore checks one scored item: its value and its one score's value, source and reason.
func wantScore(t *testing.T, label string, got Scored, value float64, reason string) {
	t.Helper()
	if got.State != core.StateScored || got.Value != value || len(got.Scores) != 1 || got.Scores[0].Value == nil ||
		*got.Scores[0].Value != value || got.Scores[0].Source != core.ScoreSourceCode || got.Scores[0].Reason != reason {
		t.Errorf("%s: %+v (score %+v), want %v with reason %q", label, got, got.Scores, value, reason)
	}
}

// Acceptance step 33's trace_tools and order scores: each match mode over the tools $T ran (lookup_order, refund).
func TestTraceToolsModes(t *testing.T) {
	for _, c := range []struct {
		match      string
		pass, fail []string
		reason     string
	}{
		{"", []string{"lookup_order", "refund"}, []string{"lookup_order", "send_email"}, "send_email did not run"},
		{core.ToolMatchSuperset, []string{"refund"}, []string{"send_email"}, "send_email did not run"},
		{core.ToolMatchSubset, []string{"lookup_order", "refund", "send_email"}, []string{"lookup_order"}, "refund ran and is not listed"},
		{core.ToolMatchUnordered, []string{"refund", "lookup_order"}, []string{"lookup_order", "lookup_order", "refund"}, "lookup_order ran 1 times, listed 2"},
		{core.ToolMatchStrict, []string{"lookup_order", "refund"}, []string{"refund", "lookup_order"}, "ran lookup_order, refund; listed refund, lookup_order"},
		{core.ToolMatchInOrder, []string{"lookup_order", "refund"}, []string{"refund", "lookup_order"}, "lookup_order did not run after refund"},
		{core.ToolMatchNone, []string{"send_email"}, []string{"send_email", "refund"}, "refund ran"},
	} {
		mode := c.match
		if mode == "" {
			mode = core.ToolMatchSuperset
		}
		spec := core.ScorerSpec{Name: "tools", Type: core.ScorerTraceTools, Tools: c.pass, Match: c.match}
		wantScore(t, mode+" pass", traceScore(t, spec, tShape()), 1, "tools match ("+mode+")")
		spec.Tools = c.fail
		wantScore(t, mode+" fail", traceScore(t, spec, tShape()), 0, c.reason)
	}
	both := []string{"lookup_order", "refund"}
	wantScore(t, "$L superset", traceScore(t, core.ScorerSpec{Name: "tools", Type: core.ScorerTraceTools, Tools: both}, lShape()),
		0, "refund did not run")
	wantScore(t, "$L order", traceScore(t, core.ScorerSpec{Name: "order", Type: core.ScorerTraceTools, Tools: both, Match: core.ToolMatchInOrder}, lShape()),
		0, "refund did not run after lookup_order")
	// A reason names at most 10 tools.
	wantScore(t, "$L strict", traceScore(t, core.ScorerSpec{Name: "s", Type: core.ScorerTraceTools, Tools: []string{"lookup_order"}, Match: core.ToolMatchStrict}, lShape()),
		0, "ran lookup_order, lookup_order, lookup_order, lookup_order, lookup_order, lookup_order, lookup_order, lookup_order, lookup_order, lookup_order, and 2 more; listed lookup_order")
}

// Acceptance step 33's trace_loops and trace_limits scores, the limits' defaults and overrides, and no transcript.
func TestTraceLoopsAndLimits(t *testing.T) {
	loops := core.ScorerSpec{Name: "loops", Type: core.ScorerTraceLoops}
	zero := 0
	noErrors := core.ScorerSpec{Name: "limits", Type: core.ScorerTraceLimits, Limits: &core.TraceLimits{MaxErrors: &zero}}

	wantScore(t, "$T loops", traceScore(t, loops, tShape()), 1, "no loop")
	wantScore(t, "$T limits", traceScore(t, noErrors, tShape()), 0, "1 failed steps, at most 0")
	wantScore(t, "$L loops", traceScore(t, loops, lShape()), 0,
		"chat ran 12 times under invoke_agent loop-bot; execute_tool lookup_order ran 12 times under invoke_agent loop-bot")
	wantScore(t, "$L limits", traceScore(t, noErrors, lShape()), 1, "within limits")
	twelve := 12
	wantScore(t, "$L max_in_parent 12", traceScore(t, core.ScorerSpec{Name: "loops", Type: core.ScorerTraceLoops,
		Limits: &core.TraceLimits{MaxInParent: &twelve}}, lShape()), 1, "no loop")

	// Five lookups in a row under one parent: over max_in_a_row 4, within max_in_parent 9.
	row := &core.TraceTranscript{Name: "invoke_agent loop-bot"}
	for range 5 {
		row.Steps = append(row.Steps, lShape().Steps[1])
	}
	wantScore(t, "in a row", traceScore(t, loops, row), 0, "execute_tool lookup_order ran 5 times in a row under invoke_agent loop-bot")
	// A step's parent is named by that step.
	nested := tShape()
	nested.Steps = append(nested.Steps[:1], row.Steps...)
	for i := range nested.Steps[1:] {
		nested.Steps[i+1].ParentSpanID, nested.Steps[i+1].Depth = nested.Steps[0].SpanID, 2
	}
	wantScore(t, "nested", traceScore(t, loops, nested), 0, "execute_tool lookup_order ran 5 times in a row under chat")
	// Failures are listed in the order their keys first appear, across parents.
	mixed := tShape()
	under := func(parent string, st core.TranscriptStep, n int) {
		for range n {
			st.ParentSpanID = parent
			mixed.Steps = append(mixed.Steps, st)
		}
	}
	mixed.Steps = mixed.Steps[:2]
	under(mixed.Steps[0].SpanID, lShape().Steps[1], 5)                                         // lookup_order under chat
	under(mixed.Steps[1].SpanID, lShape().Steps[0], 5)                                         // chat under lookup_order
	under(mixed.Steps[0].SpanID, core.TranscriptStep{Type: "retrieval", Name: "retrieval"}, 5) // retrieval under chat
	wantScore(t, "across parents", traceScore(t, loops, mixed), 0, "execute_tool lookup_order ran 5 times in a row under chat; "+
		"chat ran 5 times in a row under execute_tool lookup_order; retrieval ran 5 times in a row under chat")

	one, four := 1, 4
	cost, ms := 0.1, int64(1000)
	all := core.ScorerSpec{Name: "limits", Type: core.ScorerTraceLimits, Limits: &core.TraceLimits{MaxSteps: &four, MaxCalls: &one,
		MaxErrors: &zero, MaxCostUSD: &cost, MaxDurationMS: &ms}}
	wantScore(t, "every limit", traceScore(t, all, tShape()), 0,
		"5 steps, at most 4; 2 calls, at most 1; 1 failed steps, at most 0; cost $0.5, at most $0.1; 2000 ms, at most 1000 ms")
	dropped := tShape()
	dropped.Steps, dropped.StepsDropped = dropped.Steps[:4], 1
	five := 5
	wantScore(t, "steps dropped count", traceScore(t, core.ScorerSpec{Name: "limits", Type: core.ScorerTraceLimits,
		Limits: &core.TraceLimits{MaxSteps: &four}}, dropped), 0, "5 steps, at most 4")
	wantScore(t, "at the limit", traceScore(t, core.ScorerSpec{Name: "limits", Type: core.ScorerTraceLimits,
		Limits: &core.TraceLimits{MaxSteps: &five}}, tShape()), 1, "within limits")

	for _, spec := range []core.ScorerSpec{loops, noErrors, {Name: "tools", Type: core.ScorerTraceTools, Tools: []string{"refund"}}} {
		got := traceScore(t, spec, nil)
		if got.State != core.StateUnscored || len(got.Scores) != 1 || got.Scores[0].State != core.StateUnscored ||
			got.Scores[0].Reason != "no transcript" || got.Scores[0].Value != nil || got.Scores[0].Name != spec.Name {
			t.Errorf("%s with no transcript: %+v", spec.Type, got)
		}
	}
}
