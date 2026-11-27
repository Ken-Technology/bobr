// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Spans and call nodes summed by (type, name), by total time: a call node is a generation named by its operation.
func TestSteps(t *testing.T) {
	spans, rows := callTrace()
	tool := func(id string, start, latency int, status string) core.SpanRecord {
		return core.SpanRecord{SpanID: id, ParentSpanID: cS1, Type: core.SpanTypeTool, Name: "execute_tool lookup_order",
			StartedAt: atMS(start), LatencyMS: int64(latency), Status: status}
	}
	spans[2] = tool(cS3, 50, 100, core.SpanStatusOK)
	spans = append(spans, tool("3000000000000004", 200, 300, core.SpanStatusOK), tool("3000000000000005", 600, 30, core.SpanStatusError))
	spans[5].Name = "execute_tool refund"
	ordered, _ := traces.Ordered(spans)
	nodes, spanRows := traces.CallNodes(ordered, rows, cS1)
	steps := traces.Steps(ordered, spanRows, nodes)

	var keys []string
	by := map[string]traces.TraceStep{}
	for _, s := range steps {
		keys = append(keys, s.Type+" "+s.Name)
		by[s.Type+" "+s.Name] = s
	}
	// Totals: the root 1000, the support.reply nodes 330 + 50 + 50 + 50, chat 100 + 400, lookup_order 400, refund 30.
	want := []string{"agent invoke_agent support-bot", "generation chat", "generation support.reply", "tool execute_tool lookup_order",
		"tool execute_tool refund"}
	if !slices.Equal(keys, want) {
		t.Fatalf("steps %v, want %v", keys, want)
	}
	if s := by["tool execute_tool lookup_order"]; s.Count != 2 || s.Errors != 0 || s.P95MS != 300 || s.TotalMS != 400 || s.CostUSD != 0 {
		t.Errorf("lookup_order %+v", s)
	}
	if s := by["tool execute_tool refund"]; s.Count != 1 || s.Errors != 1 || s.P95MS != 30 {
		t.Errorf("refund %+v", s)
	}
	if s := by["generation support.reply"]; s.Count != 4 || s.TotalMS != 480 || s.P95MS != 330 ||
		nanosOf(s.CostUSD) != nanosOf(0.0002)+nanosOf(0.003)+nanosOf(0.000001)+nanosOf(0.0002)+nanosOf(0.003) {
		t.Errorf("support.reply %+v", s)
	}
	if s := by["generation chat"]; s.Count != 2 || s.CostUSD != 0.000001 || s.TotalMS != 500 {
		t.Errorf("chat %+v: S2's row only", s)
	}
	// p95 by nearest rank over 20 latencies 1..20 ms: ceil(19) - 1 = index 18, 19 ms.
	var many []core.SpanRecord
	for i := range 20 {
		many = append(many, core.SpanRecord{SpanID: "a" + string(rune('a'+i)), Type: core.SpanTypeTool, Name: "t", LatencyMS: int64(20 - i), StartedAt: atMS(i)})
	}
	if s := traces.Steps(many, nil, nil); len(s) != 1 || s[0].P95MS != 19 || s[0].TotalMS != 210 {
		t.Errorf("p95 of 1..20: %+v", s)
	}
	if s := traces.Steps(nil, nil, nil); s == nil || len(s) != 0 {
		t.Errorf("no steps: %v", s)
	}
}

// Failed spans and call nodes, deepest first, then by start; a node whose last attempt answered is not failing.
func TestFailing(t *testing.T) {
	spans, rows := callTrace()
	fail := func(id, parent string, start int) core.SpanRecord {
		return core.SpanRecord{SpanID: id, ParentSpanID: parent, Type: core.SpanTypeTool, Name: "execute_tool " + id,
			StartedAt: atMS(start), Status: core.SpanStatusError, ErrorType: "PermissionDenied"}
	}
	spans = append(spans, fail("c000000000000001", cS1, 20), fail("c000000000000002", "c000000000000001", 30),
		fail("c000000000000003", cS1, 5))
	// A second gateway call under S6 whose only attempt failed.
	bad := rows[5]
	bad.ID, bad.CallID, bad.StartedAt = "0190a000-0000-7000-8000-0000000000f1", "0190a000-0000-7000-8000-0000000000f0", atMS(40)
	rows = append(rows, bad)
	ordered, depth := traces.Ordered(spans)
	nodes, _ := traces.CallNodes(ordered, rows, cS1)
	got := traces.Failing(ordered, depth, nodes)

	var order []string
	for _, f := range got {
		order = append(order, f.ID)
	}
	badNode := hexID(otel.CallSpanID(bad.CallID, 1))
	if want := []string{"c000000000000002", badNode, "c000000000000003", "c000000000000001"}; !slices.Equal(order, want) {
		t.Fatalf("failing %v, want %v", order, want)
	}
	if f := got[0]; f.Kind != "span" || f.Type != core.SpanTypeTool || f.Name != "execute_tool c000000000000002" ||
		f.ErrorType != "PermissionDenied" || f.Depth != 2 || f.ErrorText != "" {
		t.Errorf("grandchild %+v", f)
	}
	if f := got[1]; f.Kind != "call" || f.Type != core.SpanTypeGeneration || f.Name != "support.reply" ||
		f.ErrorType != string(core.ErrRateLimit) || f.Depth != 2 {
		t.Errorf("node under S6 %+v", f)
	}

	// With no span, a failed node is at depth 0.
	got = traces.Failing(nil, nil, []traces.CallNode{{NodeID: "n1", Status: "error", Attempts: []traces.CallAttempt{{ErrorKind: "server"}}}})
	if len(got) != 1 || got[0].Depth != 0 || got[0].ErrorType != "server" {
		t.Errorf("no spans: %+v", got)
	}
	if got := traces.Failing(nil, nil, nil); got == nil {
		t.Error("nothing failed: nil")
	}
}
