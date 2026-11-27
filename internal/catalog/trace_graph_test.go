// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// traces graph builds GET /admin/v1/traces/<id>/graph with mode aggregated by default, and refuses another mode.
func TestTracesGraphBuild(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"traces", "graph"})
	if !ok || cmd.Write || cmd.Mutates || cmd.CLIOnly || catalog.ToolName(cmd) != "traces_graph" {
		t.Fatalf("traces graph: found %v, write %v, mutates %v, CLI only %v; want the read tool traces_graph", ok, cmd.Write, cmd.Mutates, cmd.CLIOnly)
	}
	req, err := cmd.Prepare(catalog.Values{"trace-id": showTrace})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/traces/"+showTrace+"/graph" || req.Query.Get("mode") != "aggregated" {
		t.Fatalf("default: %v %s %s %v", err, req.Method, req.Path, req.Query)
	}
	if req, err = cmd.Prepare(catalog.Values{"trace-id": showTrace, "mode": "expanded"}); err != nil || req.Query.Get("mode") != "expanded" {
		t.Fatalf("--mode expanded: %v %v", err, req.Query)
	}
	if req, err = cmd.Prepare(catalog.Values{"trace-id": "a/b"}); err != nil || req.Path != "/admin/v1/traces/a%2Fb/graph" {
		t.Fatalf("escaping: %v %s", err, req.Path)
	}
	if _, err := cmd.Prepare(catalog.Values{"trace-id": showTrace, "mode": "tree"}); err == nil || err.Error() != "--mode takes aggregated or expanded" {
		t.Fatalf("--mode tree: %v", err)
	}
	if _, err := cmd.Prepare(catalog.Values{}); err == nil || !strings.HasPrefix(err.Error(), "<trace-id> is required: bobr traces graph") {
		t.Fatalf("no id: %v", err)
	}
}

// The human output: the header, a row per node with the loop mark on loops only, edge lines naming nodes by name
// (by name and id expanded) with back and failing, then the next command.
func TestTracesGraphPrint(t *testing.T) {
	cmd, _, _ := catalog.Find([]string{"traces", "graph"})
	g := core.TraceGraph{TraceID: showTrace, Mode: core.GraphModeAggregated, Folded: 2, Truncated: true, Stale: true,
		Nodes: []core.GraphNode{
			{ID: "agent:invoke_agent shop-agent", Type: "agent", Name: "invoke_agent shop-agent", Count: 1, TotalMS: 900, P95MS: 900, CostUSD: 0},
			{ID: "generation:chat", Type: "generation", Name: "chat", Count: 12, Errors: 1, TotalMS: 600, P95MS: 80, CostUSD: 0.0012346, Loop: true},
			{ID: "tool:execute_tool lookup_order\x1b[2K", Type: "tool", Name: "execute_tool lookup_order\x1b[2K", Count: 12, TotalMS: 120, P95MS: 10},
		},
		Edges: []core.GraphEdge{
			{From: "agent:invoke_agent shop-agent", To: "generation:chat", Kind: "calls", Count: 12, Failing: true},
			{From: "generation:chat", To: "tool:execute_tool lookup_order\x1b[2K", Kind: "next", Count: 12},
			{From: "tool:execute_tool lookup_order\x1b[2K", To: "generation:chat", Kind: "next", Count: 11, Back: true},
		}}
	show := func(g core.TraceGraph) []string {
		t.Helper()
		body, _ := json.Marshal(g)
		var out strings.Builder
		if err := cmd.Print(&out, body); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(out.String(), "\x1b") {
			t.Fatalf("control characters reach the terminal:\n%q", out.String())
		}
		return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	}
	lines := show(g)
	if lines[0] != "GRAPH "+showTrace+"  aggregated  nodes 3  edges 3  folded 2  (truncated)  (summary not built yet)" ||
		strings.Join(strings.Fields(lines[1]), " ") != "TYPE NAME RUNS ERRORS TOTAL P95 COST LOOP" {
		t.Fatalf("head:\n%s", strings.Join(lines, "\n"))
	}
	if f := strings.Fields(lines[3]); strings.Join(f, " ") != "generation chat 12 1 600ms 80ms $0.001235 loop" {
		t.Errorf("chat row %q", lines[3])
	}
	if strings.HasSuffix(lines[2], "loop") || strings.HasSuffix(lines[4], "loop") || !strings.HasSuffix(lines[2], "$0.000000") {
		t.Errorf("rows without a loop:\n%q\n%q", lines[2], lines[4])
	}
	for _, l := range lines {
		if strings.HasSuffix(l, " ") {
			t.Errorf("trailing spaces: %q", l)
		}
	}
	want := []string{"EDGES",
		"  invoke_agent shop-agent -> chat  calls  12  failing",
		"  chat -> execute_tool lookup_order�[2K  next  12",
		"  execute_tool lookup_order�[2K -> chat  next  11  back",
		"",
		"next: bobr traces show " + showTrace + " --text"}
	if got := lines[5:]; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("edges and next:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	g = core.TraceGraph{TraceID: showTrace, Mode: core.GraphModeExpanded,
		Nodes: []core.GraphNode{{ID: "ca7c000000000001", Type: "generation", Name: "chat", Count: 1}, {ID: "100c000000000001", Type: "tool", Name: "execute_tool lookup_order", Count: 1}},
		Edges: []core.GraphEdge{{From: "ca7c000000000001", To: "100c000000000001", Kind: "next", Count: 1}}}
	lines = show(g)
	if lines[0] != "GRAPH "+showTrace+"  expanded  nodes 2  edges 1" || !strings.Contains(lines[2], "chat [ca7c000000000001]") ||
		lines[5] != "  chat [ca7c000000000001] -> execute_tool lookup_order [100c000000000001]  next  1" {
		t.Errorf("expanded:\n%s", strings.Join(lines, "\n"))
	}
}
