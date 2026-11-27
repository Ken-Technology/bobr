// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// getGraph is GET /admin/v1/traces/<trace>/graph<query>, which must answer 200 with both lists set and no field
// TraceGraph does not name.
func getGraph(t *testing.T, srv *servertest.Server, trace, query string) core.TraceGraph {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+trace+"/graph"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("graph %s: %d %s", trace, resp.StatusCode, body)
	}
	var g core.TraceGraph
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&g); err != nil || g.Nodes == nil || g.Edges == nil || g.TraceID != trace {
		t.Fatalf("graph %s: %v %s", trace, err, body)
	}
	return g
}

// graphNodeByID answers g's node id, failing the test when there is none.
func graphNodeByID(t *testing.T, g core.TraceGraph, id string) core.GraphNode {
	t.Helper()
	for _, n := range g.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s in %+v", id, g.Nodes)
	return core.GraphNode{}
}

// waitSummary refreshes the trace summaries until trace's is stored with spans spans and calls calls, so two reads
// answer the same graph (a summary built on the spot marks it stale).
func waitSummary(t *testing.T, srv *servertest.Server, trace string, spans, calls int64) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(t.Context(), 1000); err != nil {
			t.Fatal(err)
		}
		if s, err := srv.Store.GetTrace(t.Context(), "demo", trace); err == nil && s.Spans == spans && s.Calls == calls {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summary of %s with %d spans and %d calls after 20 seconds", trace, spans, calls)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Acceptance step 25: the graph of agent-run.json and its gateway call has six nodes, S6 and its call as one
// generation support.reply costing the call's rows; the root's subtree costs what the trace costs, to the nano-dollar.
func TestTraceGraphAgentRun(t *testing.T) {
	srv, callID := detailRun(t)
	g := getGraph(t, srv, agentTrace, "")
	const root = "agent:invoke_agent support-bot"
	want := []string{root, "generation:chat", "tool:execute_tool lookup_order", "retriever:retrieval", "tool:execute_tool refund",
		"generation:support.reply"}
	var ids []string
	for _, n := range g.Nodes {
		ids = append(ids, n.ID)
		wantErr := 0
		if n.ID == "tool:execute_tool refund" {
			wantErr = 1
		}
		if n.Loop || n.Count != 1 || n.Errors != wantErr {
			t.Errorf("node %+v", n)
		}
	}
	if !slices.Equal(ids, want) || g.Mode != core.GraphModeAggregated || g.Truncated || g.Folded != 0 {
		t.Fatalf("nodes %v, want %v; graph %+v", ids, want, g)
	}
	var calls, next []core.GraphEdge
	for _, e := range g.Edges {
		if e.Kind == core.GraphEdgeCalls {
			calls = append(calls, e)
		} else {
			next = append(next, e)
		}
	}
	if len(calls) != 5 || len(next) != 4 {
		t.Fatalf("edges %+v", g.Edges)
	}
	for i, e := range calls {
		if e.From != root || e.To != want[i+1] || e.Count != 1 || e.Failing != (e.To == "tool:execute_tool refund") {
			t.Errorf("calls edge %+v", e)
		}
	}
	for i, e := range next {
		if e.From != want[i+1] || e.To != want[i+2] || e.Count != 1 || e.Back {
			t.Errorf("next edge %+v", e)
		}
	}

	nanos := func(usd float64) int64 { return int64(math.Round(usd * 1e9)) }
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?trace_id="+agentTrace, "")
	var rows struct {
		Calls []struct {
			CallID  string  `json:"call_id"`
			CostUSD float64 `json:"cost_usd"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(body, &rows); err != nil || resp.StatusCode != http.StatusOK || len(rows.Calls) != 3 {
		t.Fatalf("calls: %d %s", resp.StatusCode, body)
	}
	var gateway int64
	for _, r := range rows.Calls {
		if r.CallID == callID {
			gateway += nanos(r.CostUSD)
		}
	}
	if reply := graphNodeByID(t, g, "generation:support.reply"); gateway <= 0 || nanos(reply.CostUSD) != gateway ||
		!slices.Equal(reply.SpanIDs, []string{"00f067aa0ba90205"}) {
		t.Errorf("support.reply %+v, want the gateway call's %d nanos", reply, gateway)
	}
	waitSummary(t, srv, agentTrace, 6, 2) // the stored summary holds the gateway call too
	d := getDetail(t, srv, agentTrace, "")
	if r := graphNodeByID(t, g, root); nanos(r.SubtreeCostUSD) != nanos(d.Trace.CostUSD) || d.Trace.CostUSD <= 0 {
		t.Errorf("root subtree %v, trace %v", r.SubtreeCostUSD, d.Trace.CostUSD)
	}

	// A deleted trace keeps its rows, so it keeps a graph, as it keeps its trace view: its calls at the top.
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/traces/"+agentTrace, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	if g = getGraph(t, srv, agentTrace, "?mode=expanded"); len(g.Nodes) != 2 || len(g.Edges) != 1 || g.Edges[0].Kind != core.GraphEdgeNext {
		t.Errorf("deleted: %+v", g)
	}
}

// loopTrace is the loop trace $L: invoke_agent loop-bot, then 12 rounds of chat and execute_tool lookup_order under
// it, each step 10 ms after the last.
const loopTrace = "4bf92f3577b34da6a3ce929d0e0e4736"

func putLoopTrace(t *testing.T, srv *servertest.Server) {
	t.Helper()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	span := func(id, parent, typ, name string, ms int) core.SpanRecord {
		start := at.Add(time.Duration(ms) * time.Millisecond)
		return core.SpanRecord{ID: core.NewID(), Project: "demo", TraceID: loopTrace, SpanID: id, ParentSpanID: parent, Name: name, Type: typ,
			Kind: "internal", StartedAt: start, EndedAt: start.Add(5 * time.Millisecond), LatencyMS: 5, Status: core.SpanStatusOK,
			Level: core.SpanLevelDefault, ReceivedAt: start}
	}
	spans := []core.SpanRecord{span("a3ce929d0e0e4736", "", core.SpanTypeAgent, "invoke_agent loop-bot", 0)}
	spans[0].EndedAt, spans[0].LatencyMS = at.Add(time.Second), 1000
	for r := 1; r <= 12; r++ {
		spans = append(spans, span(fmt.Sprintf("ca7c00000000000%x", r), "a3ce929d0e0e4736", core.SpanTypeGeneration, "chat", 20*r-10),
			span(fmt.Sprintf("100c00000000000%x", r), "a3ce929d0e0e4736", core.SpanTypeTool, "execute_tool lookup_order", 20*r))
	}
	putSpanText(t, srv, spans, nil)
	waitSummary(t, srv, loopTrace, 25, 0)
}

// Acceptance steps 26 and 27: traces graph on the loop trace, aggregated and expanded, its human output, and the MCP
// tool traces_graph answering what --json prints.
func TestTraceGraphLoop(t *testing.T) {
	srv := servertest.Start(t)
	putLoopTrace(t, srv)
	cli := srv.MustCLI(t, "traces", "graph", loopTrace, "--json")
	var g core.TraceGraph
	if err := json.Unmarshal([]byte(cli), &g); err != nil || len(g.Nodes) != 3 || g.Mode != core.GraphModeAggregated || g.Stale {
		t.Fatalf("aggregated: %v %s", err, cli)
	}
	for _, id := range []string{"generation:chat", "tool:execute_tool lookup_order"} {
		if n := graphNodeByID(t, g, id); n.Count != 12 || n.MaxInParent != 12 || !n.Loop {
			t.Errorf("%s %+v", id, n)
		}
	}
	edges := map[string]core.GraphEdge{}
	for _, e := range g.Edges {
		edges[e.From+" -> "+e.To+" "+e.Kind] = e
	}
	if e := edges["generation:chat -> tool:execute_tool lookup_order next"]; e.Count != 12 || e.Back {
		t.Errorf("chat -> lookup %+v", e)
	}
	if e := edges["tool:execute_tool lookup_order -> generation:chat next"]; e.Count != 11 || !e.Back {
		t.Errorf("lookup -> chat %+v", e)
	}

	var x core.TraceGraph
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "traces", "graph", loopTrace, "--mode", "expanded", "--json")), &x); err != nil || len(x.Nodes) != 25 {
		t.Fatalf("expanded: %v %d nodes", err, len(x.Nodes))
	}
	kinds := map[string]int{}
	for _, e := range x.Edges {
		kinds[e.Kind]++
		if e.Back {
			t.Errorf("expanded back edge %+v", e)
		}
	}
	if kinds[core.GraphEdgeCalls] != 24 || kinds[core.GraphEdgeNext] != 23 {
		t.Errorf("expanded edges %v", kinds)
	}

	out := srv.MustCLI(t, "traces", "graph", loopTrace)
	var loops []string
	back := false
	for _, l := range strings.Split(out, "\n") {
		if strings.HasSuffix(l, "  loop") {
			loops = append(loops, strings.Join(strings.Fields(l)[:3], " "))
		}
		back = back || l == "  execute_tool lookup_order -> chat  next  11  back"
	}
	if !slices.Equal(loops, []string{"generation chat 12", "tool execute_tool lookup_order"}) || !back ||
		!strings.HasSuffix(out, "next: bobr traces show "+loopTrace+" --text\n") {
		t.Errorf("human output (loop rows %q, back edge %v):\n%s", loops, back, out)
	}

	const version = "2026-07-28"
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "traces_graph", "arguments": map[string]any{"trace-id": loopTrace},
		"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientCapabilities": map[string]any{}},
	}})
	resp, body := srv.Do(t, "POST", "/mcp", string(raw), "Accept", "application/json, text/event-stream", "MCP-Protocol-Version", version,
		"Mcp-Method", "tools/call", "Mcp-Name", "traces_graph")
	var res struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &res); err != nil || resp.StatusCode != http.StatusOK || res.Result.IsError || len(res.Result.Content) == 0 {
		t.Fatalf("traces_graph: %d %s", resp.StatusCode, body)
	}
	var fromCLI, fromMCP map[string]any
	if json.Unmarshal([]byte(cli), &fromCLI) != nil || json.Unmarshal([]byte(res.Result.Content[0].Text), &fromMCP) != nil ||
		!reflect.DeepEqual(fromCLI, fromMCP) {
		t.Fatalf("traces_graph differs from --json:\n%s\n%s", res.Result.Content[0].Text, cli)
	}
}

// Acceptance step 27: a sensitive trace has a graph, its steps by name and nothing more.
func TestTraceGraphSensitive(t *testing.T) {
	const trace = "3c4d5e6f708192a3b4c5d6e7f8091a2b"
	srv := servertest.Start(t)
	var spans []core.SpanRecord
	for n, name := range []string{"invoke_agent secret-bot", "execute_tool lookup_secret", "retrieval", "chat"} {
		parent := "0000000000000001"
		if n == 0 {
			parent = ""
		}
		s := detailSpanRecord(trace, n, parent)
		s.Name, s.Sensitive = name, true
		spans = append(spans, s)
	}
	putSpanText(t, srv, spans, nil)
	g := getGraph(t, srv, trace, "")
	var names []string
	for _, n := range g.Nodes {
		names = append(names, n.Name)
	}
	if want := []string{"invoke_agent secret-bot", "execute_tool lookup_secret", "retrieval", "chat"}; !slices.Equal(names, want) {
		t.Fatalf("names %v, want %v", names, want)
	}
}

// The errors: 404 exactly when the trace view answers 404, 400 for a bad id or mode, 403 for a call key.
func TestTraceGraphErrors(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	const unknown = "ffffffffffffffffffffffffffffffff"
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+unknown+"/graph", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "trace "+unknown+" is not stored")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+unknown, "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "trace "+unknown+" is not stored")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/abc/graph", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+unknown+"/graph?mode=tree", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "mode must be aggregated or expanded")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+unknown+"/graph", "", "Authorization", "Bearer "+keys[core.RoleCall])
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a call key: %d %s, want 403", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+unknown+"/graph", "", "Authorization", "Bearer "+keys[core.RoleRead])
	wantError(t, resp, body, http.StatusNotFound, "not_found", "trace "+unknown+" is not stored")
}

// Past max_spans_per_trace the graph holds the first spans and says truncated.
func TestTraceGraphMaxSpans(t *testing.T) {
	const trace = "6af7651916cd43dd8448eb211c80319c"
	srv := servertest.Start(t)
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"observability":{"traces":{"max_spans_per_trace":3}}}}`,
		core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	spans := []core.SpanRecord{detailSpanRecord(trace, 0, "")}
	for n := 1; n < 5; n++ {
		spans = append(spans, detailSpanRecord(trace, n, "0000000000000001"))
	}
	putSpanText(t, srv, spans, nil)
	if g := getGraph(t, srv, trace, ""); len(g.Nodes) != 3 || !g.Truncated {
		t.Fatalf("%d nodes, truncated %v", len(g.Nodes), g.Truncated)
	}
}

// With no stored summary the graph says stale. A stored summary that says truncated, or rows past 50,000, make the
// graph truncated.
func TestTraceGraphStale(t *testing.T) {
	const trace = "9af7651916cd43dd8448eb211c80319c"
	st := &stubTraceStore{trace: trace, spans: []core.SpanRecord{detailSpanRecord(trace, 0, ""), detailSpanRecord(trace, 1, "0000000000000001")}}
	srv := servertest.Start(t, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	if g := getGraph(t, srv, trace, ""); !g.Stale || g.Truncated || len(g.Nodes) != 2 {
		t.Fatalf("no summary: %+v", g)
	}
	st.summary = &core.TraceSummary{TraceID: trace, Name: "stored", Spans: 2, Truncated: true, Tags: []string{}}
	if g := getGraph(t, srv, trace, ""); g.Stale || !g.Truncated || len(g.Nodes) != 2 {
		t.Fatalf("a stored summary that says truncated: %+v", g)
	}

	st.summary.Truncated = false
	st.rows = func(cursor string) ([]core.CallRow, string) {
		page := make([]core.CallRow, 500)
		for i := range page {
			page[i] = core.CallRow{ID: core.NewID(), CallID: "0190a000-0000-7000-8000-000000000011", Attempt: 1, TraceID: trace,
				Operation: "support.reply", Status: "ok", StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		}
		return page, "more" // there is always a next page
	}
	if g := getGraph(t, srv, trace, ""); st.pages != 100 || g.Stale || !g.Truncated || len(g.Nodes) != 3 {
		t.Fatalf("past the row cap: %d pages read, %+v", st.pages, g)
	}
}
