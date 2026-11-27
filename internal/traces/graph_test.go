// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"encoding/hex"
	"fmt"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// gSpan is an ok span of a test trace: typ and name, starting at start ms and lasting latency ms.
func gSpan(id, parent, typ, name string, start, latency int) core.SpanRecord {
	return core.SpanRecord{SpanID: id, ParentSpanID: parent, Type: typ, Name: name, StartedAt: atMS(start),
		EndedAt: atMS(start + latency), LatencyMS: int64(latency), Status: core.SpanStatusOK}
}

// gRow is a sync gateway row of call callID, under span parent.
func gRow(id, callID, parent string, attempt, start int, status string, cost float64) core.CallRow {
	return core.CallRow{ID: id, CallID: callID, Attempt: attempt, ParentSpanID: parent, StartedAt: atMS(start), Operation: "support.reply",
		Status: status, CostUSD: cost, LatencyMS: 50, Lane: core.LaneSync, Usage: core.Usage{InputTokens: 10, OutputTokens: 5}}
}

// graphOf builds the graph of spans and rows as the route does: Ordered, Parents, CallNodes under the root, then Graph.
func graphOf(spans []core.SpanRecord, rows []core.CallRow, mode string) core.TraceGraph {
	ordered, depth := traces.Ordered(spans)
	root := ""
	if len(ordered) > 0 {
		root = ordered[0].SpanID
	}
	nodes, spanRows := traces.CallNodes(ordered, rows, root)
	return traces.Graph(ordered, traces.Parents(ordered, depth), spanRows, nodes, mode)
}

func nodeByID(g core.TraceGraph, id string) *core.GraphNode {
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}

func edgeOf(g core.TraceGraph, from, to, kind string) *core.GraphEdge {
	for i := range g.Edges {
		if e := g.Edges[i]; e.From == from && e.To == to && e.Kind == kind {
			return &g.Edges[i]
		}
	}
	return nil
}

func edgesOf(g core.TraceGraph, kind string) []core.GraphEdge {
	var out []core.GraphEdge
	for _, e := range g.Edges {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// The agent-run.json trace and its gateway call, as task 41's fixture holds them.
const (
	gS1, gS2, gS3, gS4, gS5, gS6 = "b7ad6b7169203331", "00f067aa0ba90201", "00f067aa0ba90202", "00f067aa0ba90203", "00f067aa0ba90204", "00f067aa0ba90205"
	gR2                          = "0190a000-0000-7000-8000-0000000000a2"
)

func agentRun() ([]core.SpanRecord, []core.CallRow) {
	s2 := gSpan(gS2, gS1, core.SpanTypeGeneration, "chat", 100, 800)
	s2.CallID = gR2
	s5 := gSpan(gS5, gS1, core.SpanTypeTool, "execute_tool refund", 1300, 100)
	s5.Status = core.SpanStatusError
	s6 := gSpan(gS6, gS1, core.SpanTypeGeneration, "chat", 1450, 500)
	s6.ViaGateway = true
	spans := []core.SpanRecord{gSpan(gS1, "", core.SpanTypeAgent, "invoke_agent support-bot", 0, 2000), s2,
		gSpan(gS3, gS1, core.SpanTypeTool, "execute_tool lookup_order", 950, 150),
		gSpan(gS4, gS1, core.SpanTypeRetriever, "retrieval", 1100, 200), s5, s6}
	r2 := gRow(gR2, gR2, gS1, 1, 100, "ok", 0.000001)
	r2.Source, r2.Operation = "otel", "chat"
	g1 := gRow("0190a000-0000-7000-8000-0000000000c1", "0190a000-0000-7000-8000-0000000000c0", gS6, 1, 1460, "error", 0.0002)
	g1.Vendor = "fake-a"
	g2 := gRow("0190a000-0000-7000-8000-0000000000c2", "0190a000-0000-7000-8000-0000000000c0", gS6, 2, 1600, "ok", 0.003)
	g2.Vendor = "fake-b"
	return spans, []core.CallRow{r2, g1, g2}
}

// Acceptance step 25: six nodes, S6 and its gateway call as one generation support.reply costing the call; five calls
// edges from the root, only refund's failing; four next edges in start order; no loop; the root's subtree costs every
// row to the nano-dollar.
func TestGraphAgentRun(t *testing.T) {
	spans, rows := agentRun()
	g := graphOf(spans, rows, core.GraphModeAggregated)
	const root = "agent:invoke_agent support-bot"
	want := []string{root, "generation:chat", "tool:execute_tool lookup_order", "retriever:retrieval", "tool:execute_tool refund",
		"generation:support.reply"}
	var got []string
	for _, n := range g.Nodes {
		got = append(got, n.ID)
		if n.Loop || n.Count != 1 {
			t.Errorf("node %s: count %d, loop %v", n.ID, n.Count, n.Loop)
		}
	}
	if !slices.Equal(got, want) || g.Mode != core.GraphModeAggregated || g.Truncated || g.Folded != 0 {
		t.Fatalf("nodes %v, want %v (mode %s, truncated %v)", got, want, g.Mode, g.Truncated)
	}
	if n := nodeByID(g, "tool:execute_tool refund"); n.Errors != 1 || n.Type != core.SpanTypeTool || n.Name != "execute_tool refund" {
		t.Errorf("refund %+v", n)
	}
	reply := nodeByID(g, "generation:support.reply")
	if nanosOf(reply.CostUSD) != nanosOf(0.0002)+nanosOf(0.003) || reply.Errors != 0 || reply.TotalMS != 500 || reply.P95MS != 500 ||
		!slices.Equal(reply.SpanIDs, []string{gS6}) || reply.InputTokens != 20 || reply.OutputTokens != 10 || !reply.FirstStartedAt.Equal(atMS(1450)) {
		t.Errorf("support.reply %+v", reply)
	}
	if chat := nodeByID(g, "generation:chat"); nanosOf(chat.CostUSD) != 1000 || !slices.Equal(chat.SpanIDs, []string{gS2}) {
		t.Errorf("chat %+v", chat)
	}
	if r := nodeByID(g, root); nanosOf(r.SubtreeCostUSD) != nanosOf(0.000001)+nanosOf(0.0002)+nanosOf(0.003) || r.MaxInParent != 1 || r.CostUSD != 0 {
		t.Errorf("root %+v", r)
	}
	calls := edgesOf(g, core.GraphEdgeCalls)
	if len(calls) != 5 {
		t.Fatalf("calls edges %+v", calls)
	}
	for i, e := range calls {
		if e.From != root || e.To != want[i+1] || e.Count != 1 || e.Back || e.Failing != (e.To == "tool:execute_tool refund") {
			t.Errorf("calls edge %d %+v", i, e)
		}
	}
	next := edgesOf(g, core.GraphEdgeNext)
	if len(next) != 4 {
		t.Fatalf("next edges %+v", next)
	}
	for i, e := range next {
		if e.From != want[i+1] || e.To != want[i+2] || e.Count != 1 || e.Back || e.Failing {
			t.Errorf("next edge %d %+v", i, e)
		}
	}
	// Without via_gateway, S6 stays a chat span and its call a node of its own under it.
	spans[5].ViaGateway = false
	g = graphOf(spans, rows, core.GraphModeAggregated)
	if chat := nodeByID(g, "generation:chat"); len(g.Nodes) != 6 || chat.Count != 2 || edgeOf(g, "generation:chat", "generation:support.reply", core.GraphEdgeCalls) == nil {
		t.Errorf("not via the gateway: %+v", g.Nodes)
	}
}

// loopTrace is a root and rounds rounds of chat then execute_tool lookup_order, each 10 ms after the last.
func loopTrace(rounds int) []core.SpanRecord {
	spans := []core.SpanRecord{gSpan("a3ce929d0e0e4736", "", core.SpanTypeAgent, "invoke_agent loop-bot", 0, 1000)}
	for r := 1; r <= rounds; r++ {
		spans = append(spans, gSpan(fmt.Sprintf("ca7c%012x", r), "a3ce929d0e0e4736", core.SpanTypeGeneration, "chat", 20*r-10, 5),
			gSpan(fmt.Sprintf("100c%012x", r), "a3ce929d0e0e4736", core.SpanTypeTool, "execute_tool lookup_order", 20*r, 5))
	}
	return spans
}

// Acceptance step 26: aggregated, the loop is a cycle of two steps closed by one back edge; expanded, it unrolls.
func TestGraphLoop(t *testing.T) {
	g := graphOf(loopTrace(12), nil, core.GraphModeAggregated)
	if len(g.Nodes) != 3 {
		t.Fatalf("nodes %+v", g.Nodes)
	}
	for _, id := range []string{"generation:chat", "tool:execute_tool lookup_order"} {
		if n := nodeByID(g, id); n.Count != 12 || n.MaxInParent != 12 || n.MaxInARow != 1 || !n.Loop || n.TotalMS != 60 || len(n.SpanIDs) != 12 {
			t.Errorf("%s %+v", id, n)
		}
	}
	if n := nodeByID(g, "agent:invoke_agent loop-bot"); n.Loop || n.MaxInParent != 1 || n.MaxInARow != 1 {
		t.Errorf("root %+v", n)
	}
	if e := edgeOf(g, "generation:chat", "tool:execute_tool lookup_order", core.GraphEdgeNext); e == nil || e.Count != 12 || e.Back {
		t.Errorf("chat -> lookup %+v", e)
	}
	if e := edgeOf(g, "tool:execute_tool lookup_order", "generation:chat", core.GraphEdgeNext); e == nil || e.Count != 11 || !e.Back {
		t.Errorf("lookup -> chat %+v", e)
	}
	if len(g.Edges) != 4 || g.Edges[0].Kind != core.GraphEdgeCalls || g.Edges[0].To != "generation:chat" {
		t.Errorf("edges %+v", g.Edges)
	}

	g = graphOf(loopTrace(12), nil, core.GraphModeExpanded)
	if len(g.Nodes) != 25 || len(edgesOf(g, core.GraphEdgeCalls)) != 24 || len(edgesOf(g, core.GraphEdgeNext)) != 23 || g.Truncated {
		t.Fatalf("expanded: %d nodes, %d edges", len(g.Nodes), len(g.Edges))
	}
	for _, n := range g.Nodes {
		if n.Loop || n.Count != 1 || !slices.Equal(n.SpanIDs, []string{n.ID}) {
			t.Errorf("expanded node %+v", n)
		}
	}
	for _, e := range g.Edges {
		if e.Back || e.Count != 1 {
			t.Errorf("expanded edge %+v", e)
		}
	}
	if n := g.Nodes[1]; n.ID != "ca7c000000000001" || n.Name != "chat" || n.Type != core.SpanTypeGeneration {
		t.Errorf("first run %+v", n)
	}
}

// The loop limits: more than 4 runs in a row, or more than 9 under one parent run.
func TestGraphLoopThresholds(t *testing.T) {
	inARow := func(n int) core.TraceGraph {
		spans := []core.SpanRecord{gSpan("1000000000000001", "", core.SpanTypeAgent, "invoke_agent", 0, 1000)}
		for i := range n {
			spans = append(spans, gSpan(fmt.Sprintf("20000000000000%02x", i), "1000000000000001", core.SpanTypeTool, "execute_tool retry", 10*i+1, 5))
		}
		return graphOf(spans, nil, core.GraphModeAggregated)
	}
	g := inARow(4)
	if n := nodeByID(g, "tool:execute_tool retry"); n.MaxInARow != 4 || n.MaxInParent != 4 || n.Loop {
		t.Errorf("4 in a row %+v", n)
	}
	if e := edgeOf(g, "tool:execute_tool retry", "tool:execute_tool retry", core.GraphEdgeNext); e == nil || e.Count != 3 || !e.Back {
		t.Errorf("self edge %+v", e)
	}
	if n := nodeByID(inARow(5), "tool:execute_tool retry"); n.MaxInARow != 5 || !n.Loop {
		t.Errorf("5 in a row %+v", n)
	}

	inParent := func(n int) core.TraceGraph {
		spans := []core.SpanRecord{gSpan("1000000000000001", "", core.SpanTypeAgent, "invoke_agent", 0, 1000)}
		for i := range n {
			spans = append(spans, gSpan(fmt.Sprintf("20000000000000%02x", i), "1000000000000001", core.SpanTypeTool, "execute_tool search", 10*i+1, 2),
				gSpan(fmt.Sprintf("30000000000000%02x", i), "1000000000000001", core.SpanTypeGeneration, "chat", 10*i+4, 2))
		}
		return graphOf(spans, nil, core.GraphModeAggregated)
	}
	if n := nodeByID(inParent(9), "tool:execute_tool search"); n.MaxInParent != 9 || n.MaxInARow != 1 || n.Loop {
		t.Errorf("9 under one parent %+v", n)
	}
	if n := nodeByID(inParent(10), "tool:execute_tool search"); n.MaxInParent != 10 || !n.Loop {
		t.Errorf("10 under one parent %+v", n)
	}
}

// Events are no nodes: a span of type event, and a span with no length and nothing under it. What an event holds
// hangs from the event's parent; a span with no length that holds something stays.
func TestGraphEvents(t *testing.T) {
	ev := gSpan("2000000000000002", "1000000000000001", core.SpanTypeEvent, "user_message", 10, 0)
	mark := gSpan("3000000000000003", "1000000000000001", core.SpanTypeSpan, "checkpoint", 20, 0)
	group := gSpan("4000000000000004", "1000000000000001", core.SpanTypeChain, "plan", 30, 0)
	spans := []core.SpanRecord{gSpan("1000000000000001", "", core.SpanTypeAgent, "invoke_agent", 0, 100), ev, mark, group,
		gSpan("5000000000000005", "2000000000000002", core.SpanTypeTool, "execute_tool under_event", 11, 5),
		gSpan("6000000000000006", "4000000000000004", core.SpanTypeTool, "execute_tool under_plan", 31, 5)}
	g := graphOf(spans, nil, core.GraphModeAggregated)
	var got []string
	for _, n := range g.Nodes {
		got = append(got, n.ID)
	}
	if want := []string{"agent:invoke_agent", "tool:execute_tool under_event", "chain:plan", "tool:execute_tool under_plan"}; !slices.Equal(got, want) {
		t.Fatalf("nodes %v, want %v", got, want)
	}
	if edgeOf(g, "agent:invoke_agent", "tool:execute_tool under_event", core.GraphEdgeCalls) == nil ||
		edgeOf(g, "chain:plan", "tool:execute_tool under_plan", core.GraphEdgeCalls) == nil || len(edgesOf(g, core.GraphEdgeCalls)) != 3 {
		t.Errorf("edges %+v", g.Edges)
	}
}

// A step nested inside itself adds its subtree once, at its outermost run.
func TestGraphNestedSubtree(t *testing.T) {
	spans := []core.SpanRecord{gSpan("1000000000000001", "", core.SpanTypeAgent, "invoke_agent planner", 0, 100),
		gSpan("2000000000000002", "1000000000000001", core.SpanTypeAgent, "invoke_agent planner", 10, 50)}
	rows := []core.CallRow{gRow("0190a000-0000-7000-8000-000000000001", "0190a000-0000-7000-8000-000000000011", "1000000000000001", 1, 5, "ok", 0.002),
		gRow("0190a000-0000-7000-8000-000000000002", "0190a000-0000-7000-8000-000000000012", "2000000000000002", 1, 15, "ok", 0.001)}
	g := graphOf(spans, rows, core.GraphModeAggregated)
	n := nodeByID(g, "agent:invoke_agent planner")
	if n == nil || n.Count != 2 || nanosOf(n.SubtreeCostUSD) != nanosOf(0.003) || n.CostUSD != 0 {
		t.Fatalf("planner %+v", n)
	}
	if r := nodeByID(g, "generation:support.reply"); r.Count != 2 || nanosOf(r.CostUSD) != nanosOf(0.003) || nanosOf(r.SubtreeCostUSD) != nanosOf(0.003) {
		t.Errorf("calls %+v", r)
	}
}

// The path from the root to a failure is failing, and nothing else is: a call that failed once and then answered ok
// did not fail.
func TestGraphFailingPath(t *testing.T) {
	bad := gSpan("4000000000000004", "2000000000000002", core.SpanTypeTool, "execute_tool refund", 20, 5)
	bad.Status = core.SpanStatusError
	spans := []core.SpanRecord{gSpan("1000000000000001", "", core.SpanTypeAgent, "invoke_agent", 0, 100),
		gSpan("2000000000000002", "1000000000000001", core.SpanTypeAgent, "invoke_agent helper", 10, 50), bad,
		gSpan("3000000000000003", "1000000000000001", core.SpanTypeTool, "execute_tool lookup", 70, 5)}
	rows := []core.CallRow{gRow("0190a000-0000-7000-8000-000000000001", "0190a000-0000-7000-8000-000000000011", "3000000000000003", 1, 71, "error", 0),
		gRow("0190a000-0000-7000-8000-000000000002", "0190a000-0000-7000-8000-000000000011", "3000000000000003", 2, 72, "ok", 0)}
	g := graphOf(spans, rows, core.GraphModeAggregated)
	want := map[[2]string]bool{
		{"agent:invoke_agent", "agent:invoke_agent helper"}:       true,
		{"agent:invoke_agent helper", "tool:execute_tool refund"}: true,
		{"agent:invoke_agent", "tool:execute_tool lookup"}:        false,
		{"tool:execute_tool lookup", "generation:support.reply"}:  false,
	}
	for k, failing := range want {
		if e := edgeOf(g, k[0], k[1], core.GraphEdgeCalls); e == nil || e.Failing != failing {
			t.Errorf("%s -> %s: %+v, want failing %v", k[0], k[1], e, failing)
		}
	}
	if len(edgesOf(g, core.GraphEdgeCalls)) != len(want) {
		t.Errorf("edges %+v", g.Edges)
	}
	if n := nodeByID(g, "generation:support.reply"); n.Errors != 0 {
		t.Errorf("a call that answered ok in the end %+v", n)
	}
}

// fanOut is a root with one tool span per name, in order, each 1 ms after the last.
func fanOut(names []string) []core.SpanRecord {
	spans := []core.SpanRecord{gSpan("f000000000000000", "", core.SpanTypeAgent, "invoke_agent", 0, 100000)}
	for i, name := range names {
		spans = append(spans, gSpan(fmt.Sprintf("%016x", i+1), "f000000000000000", core.SpanTypeTool, name, i+1, 1))
	}
	return spans
}

// Past 200 steps, the steps with the fewest runs fold into one "other <type>" node, their edges with them.
func TestGraphFold(t *testing.T) {
	var names []string
	for i := range 206 {
		names = append(names, fmt.Sprintf("tool %03d", i))
	}
	names = append(names, "tool 205", "tool 205") // the last tool runs 3 times
	g := graphOf(fanOut(names), nil, core.GraphModeAggregated)
	other := nodeByID(g, "tool:other tool")
	if len(g.Nodes) != core.GraphMaxNodes+1 || g.Folded != 7 || other == nil || other.Folded != 7 || other.Count != 7 ||
		other.Name != "other tool" || other.Type != core.SpanTypeTool || len(other.SpanIDs) != 7 {
		t.Fatalf("%d nodes, folded %d, other %+v", len(g.Nodes), g.Folded, other)
	}
	if n := nodeByID(g, "tool:tool 205"); n == nil || n.Count != 3 || n.Folded != 0 {
		t.Errorf("the 3-run tool %+v", n)
	}
	if nodeByID(g, "tool:tool 197") == nil || nodeByID(g, "tool:tool 198") != nil { // the root and 198 single runs by start
		t.Errorf("kept the wrong tools")
	}
	if e := edgeOf(g, "agent:invoke_agent", "tool:other tool", core.GraphEdgeCalls); e == nil || e.Count != 7 {
		t.Errorf("calls to the folded tools %+v", e)
	}
	// Seven different tools in a row are no loop: the fold repeats no step.
	if e := edgeOf(g, "tool:other tool", "tool:other tool", core.GraphEdgeNext); e == nil || e.Count != 6 || e.Back {
		t.Errorf("next among the folded tools %+v", e)
	}
	if other.MaxInARow != 7 || other.Loop {
		t.Errorf("the fold is no loop %+v", other)
	}
	if len(edgesOf(g, core.GraphEdgeCalls)) != core.GraphMaxNodes {
		t.Errorf("%d calls edges", len(edgesOf(g, core.GraphEdgeCalls)))
	}

	// A kept tool really named "other tool" shares the fold's key: it joins the fold and counts as folded.
	names = append(names[:206:206], "other tool", "other tool")
	g = graphOf(fanOut(names), nil, core.GraphModeAggregated)
	other = nodeByID(g, "tool:other tool")
	if len(g.Nodes) != core.GraphMaxNodes || g.Folded != 9 || other == nil || other.Folded != 9 || other.Count != 10 {
		t.Fatalf("a step named other tool: %d nodes, folded %d, other %+v", len(g.Nodes), g.Folded, other)
	}
}

// Expanded keeps the first 200 runs in tree order.
func TestGraphExpandedCap(t *testing.T) {
	names := make([]string, 250)
	for i := range names {
		names[i] = "execute_tool lookup"
	}
	g := graphOf(fanOut(names), nil, core.GraphModeExpanded)
	if len(g.Nodes) != core.GraphMaxRuns || !g.Truncated || g.Nodes[0].ID != "f000000000000000" || g.Nodes[199].ID != fmt.Sprintf("%016x", 199) {
		t.Fatalf("250 children: %d nodes, truncated %v", len(g.Nodes), g.Truncated)
	}
	if len(edgesOf(g, core.GraphEdgeCalls)) != 199 || len(edgesOf(g, core.GraphEdgeNext)) != 198 {
		t.Errorf("edges to dropped runs: %d", len(g.Edges))
	}
	if g = graphOf(fanOut(names[:199]), nil, core.GraphModeExpanded); len(g.Nodes) != core.GraphMaxRuns || g.Truncated {
		t.Fatalf("199 children: %d nodes, truncated %v", len(g.Nodes), g.Truncated)
	}
	// Aggregated, a step of 250 runs names its first 20 in tree order.
	g = graphOf(fanOut(names), nil, core.GraphModeAggregated)
	if n := nodeByID(g, "tool:execute_tool lookup"); n == nil || n.Count != 250 || len(n.SpanIDs) != core.GraphSpanIDs ||
		n.SpanIDs[0] != fmt.Sprintf("%016x", 1) || n.SpanIDs[19] != fmt.Sprintf("%016x", 20) {
		t.Errorf("span_ids past the cap %+v", n)
	}
}

// Past 2,000 edges the smallest counts go.
func TestGraphEdgeCap(t *testing.T) {
	var names []string
	for i := range 46 {
		for j := range 46 {
			if i != j {
				names = append(names, fmt.Sprintf("t%02d", i), fmt.Sprintf("t%02d", j))
			}
		}
	}
	for range 10 {
		names = append(names, "t00", "t01")
	}
	full := graphOf(fanOut(names), nil, core.GraphModeAggregated)
	if len(full.Edges) != core.GraphMaxEdges || !full.Truncated {
		t.Fatalf("%d edges, truncated %v", len(full.Edges), full.Truncated)
	}
	// t00 -> t01: in pair (0, 1), across pairs (1, 0) and (1, 2), and in the 10 rounds.
	if e := edgeOf(full, "tool:t00", "tool:t01", core.GraphEdgeNext); e == nil || e.Count != 12 {
		t.Errorf("t00 -> t01 %+v", e)
	}
	if e := edgeOf(full, "agent:invoke_agent", "tool:t00", core.GraphEdgeCalls); e == nil || e.Count != 2*45+10 {
		t.Errorf("calls t00 %+v", e)
	}
	small := graphOf(fanOut(names[:200]), nil, core.GraphModeAggregated)
	if small.Truncated {
		t.Errorf("a small graph is truncated")
	}
}

// Siblings that start at the same instant go by id, span id or call node id alike.
func TestGraphSiblingOrder(t *testing.T) {
	const callID = "0190a000-0000-7000-8000-000000000011"
	node := hex.EncodeToString(traces.CallSpanID(callID, 1))
	if node <= "0000000000000002" || node >= "fffffffffffffffe" {
		t.Fatalf("call node %s does not sort between the two span ids", node)
	}
	for _, span := range []string{"0000000000000002", "fffffffffffffffe"} {
		spans := []core.SpanRecord{gSpan("1000000000000001", "", core.SpanTypeAgent, "invoke_agent", 0, 100),
			gSpan(span, "1000000000000001", core.SpanTypeTool, "execute_tool lookup", 10, 5)}
		g := graphOf(spans, []core.CallRow{gRow("0190a000-0000-7000-8000-000000000001", callID, "1000000000000001", 1, 10, "ok", 0)},
			core.GraphModeAggregated)
		from, to := "tool:execute_tool lookup", "generation:support.reply"
		if span > node {
			from, to = to, from
		}
		if next := edgesOf(g, core.GraphEdgeNext); len(next) != 1 || next[0].From != from || next[0].To != to {
			t.Errorf("span %s, call node %s: next %+v, want %s -> %s", span, node, next, from, to)
		}
	}
}

// A trace of gateway calls and no span: the calls are runs at the top, joined by next edges only.
func TestGraphNoSpans(t *testing.T) {
	rows := []core.CallRow{gRow("0190a000-0000-7000-8000-000000000001", "0190a000-0000-7000-8000-000000000011", "", 1, 10, "ok", 0.001),
		gRow("0190a000-0000-7000-8000-000000000002", "0190a000-0000-7000-8000-000000000012", "", 1, 20, "ok", 0.002)}
	g := graphOf(nil, rows, core.GraphModeAggregated)
	if len(g.Nodes) != 1 || g.Nodes[0].ID != "generation:support.reply" || g.Nodes[0].Count != 2 || g.Nodes[0].MaxInParent != 2 ||
		nanosOf(g.Nodes[0].SubtreeCostUSD) != nanosOf(0.003) {
		t.Fatalf("nodes %+v", g.Nodes)
	}
	if len(g.Edges) != 1 || g.Edges[0].Kind != core.GraphEdgeNext || !g.Edges[0].Back || g.Edges[0].Count != 1 {
		t.Fatalf("edges %+v", g.Edges)
	}
	g = graphOf(nil, rows, core.GraphModeExpanded)
	if len(g.Nodes) != 2 || len(g.Edges) != 1 || g.Edges[0].Kind != core.GraphEdgeNext || g.Edges[0].Back ||
		g.Edges[0].From != g.Nodes[0].ID || g.Edges[0].To != g.Nodes[1].ID {
		t.Fatalf("expanded %+v %+v", g.Nodes, g.Edges)
	}
	if g := graphOf(nil, nil, core.GraphModeAggregated); g.Nodes == nil || g.Edges == nil || len(g.Nodes) != 0 {
		t.Errorf("empty %+v", g)
	}
}
