// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"encoding/hex"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The span ids and call ids of callTrace.
const (
	cS1, cS2, cS3, cS6 = "1000000000000001", "2000000000000002", "3000000000000003", "6000000000000006"
	cR2                = "0190a000-0000-7000-8000-0000000000a2"
	cG                 = "0190a000-0000-7000-8000-0000000000c1"
	cB                 = "0190a000-0000-7000-8000-0000000000d1"
	cH                 = "0190a000-0000-7000-8000-0000000000e1"
)

func atMS(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

// callTrace is acceptance step 1's trace in small: S1 the root; S2 a model call naming row R2; S3 a leaf with no
// row; S6 the app's client span around gateway call G (G1 failed on fake-a, G2 answered on fake-b); two batch rows
// B1 and B2 of one call id; and H1, whose parent span is not stored. Costs are 0.000001, 0.0002 and 0.003.
func callTrace() ([]core.SpanRecord, []core.CallRow) {
	sp := func(id, parent, typ, name string, start, latency int) core.SpanRecord {
		return core.SpanRecord{SpanID: id, ParentSpanID: parent, Type: typ, Name: name, StartedAt: atMS(start),
			EndedAt: atMS(start + latency), LatencyMS: int64(latency), Status: core.SpanStatusOK}
	}
	s2 := sp(cS2, cS1, core.SpanTypeGeneration, "chat", 10, 100)
	s2.CallID = "0190A000-0000-7000-8000-0000000000A2" // compared in lower case
	s6 := sp(cS6, cS1, core.SpanTypeGeneration, "chat", 90, 400)
	s6.ViaGateway = true
	spans := []core.SpanRecord{sp(cS1, "", core.SpanTypeAgent, "invoke_agent support-bot", 0, 1000), s2,
		sp(cS3, cS1, core.SpanTypeTool, "execute_tool lookup_order", 50, 20), s6}

	row := func(id, callID string, attempt, start int, cost float64) core.CallRow {
		return core.CallRow{ID: id, CallID: callID, Attempt: attempt, StartedAt: atMS(start), Operation: "support.reply",
			Group: "support", Variant: "a", Model: "small-1", Vendor: "fake-a", VendorModel: "model-a1", Status: "ok",
			CostUSD: cost, LatencyMS: 50, Lane: core.LaneSync, CacheStatus: core.CacheOff, Payer: core.PayerOperator,
			Usage: core.Usage{InputTokens: 10, CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 1, ReasoningTokens: 4, OutputTokens: 5}}
	}
	r2 := row(cR2, cR2, 1, 10, 0.000001)
	r2.Source, r2.Operation, r2.ParentSpanID = "otel", "chat", cS1
	g1 := row("0190a000-0000-7000-8000-0000000000c1", cG, 1, 100, 0.0002)
	g1.Tier, g1.Status, g1.ErrorKind, g1.ErrorMessage, g1.LatencyMS, g1.ParentSpanID = 0, "error", core.ErrRateLimit, "slow down", 120, cS6
	g2 := row("0190a000-0000-7000-8000-0000000000c2", cG, 2, 230, 0.003)
	g2.Tier, g2.Vendor, g2.VendorModel, g2.FellBack, g2.LatencyMS, g2.ParentSpanID = 1, "fake-b", "model-b1", true, 200, cS6
	g2.PromptName, g2.PromptVersion, g2.TTFTMS, g2.BudgetAction, g2.BudgetName = "support", 3, 40, "rerouted", "monthly"
	g2.Experiment, g2.Privacy = "exp-1", "zdr"
	b1 := row("0190a000-0000-7000-8000-0000000000d1", cB, 1, 300, 0.000001)
	b2 := row("0190a000-0000-7000-8000-0000000000d2", cB, 2, 310, 0.0002) // a sync row of attempt 2 would join B1's node
	b1.Lane, b2.Lane, b1.ParentSpanID, b2.ParentSpanID = core.LaneBatch, core.LaneBatch, cS1, cS1
	h1 := row("0190a000-0000-7000-8000-0000000000e1", cH, 1, 500, 0.003)
	h1.ParentSpanID, h1.Lane = "9999999999999999", ""    // "" is the sync lane
	return spans, []core.CallRow{h1, g2, b2, r2, b1, g1} // any order
}

func hexID(b []byte) string { return hex.EncodeToString(b) }

// The copies of task 02's span ids answer what internal/otel's do.
func TestSpanIDs(t *testing.T) {
	for _, id := range []string{cG, cR2, "", "not-a-uuid"} {
		for _, attempt := range []int{0, 1, 2, 17} {
			if got, want := traces.CallSpanID(id, attempt), otel.CallSpanID(id, attempt); !slices.Equal(got, want) || len(got) != 8 {
				t.Errorf("CallSpanID(%q, %d) %x, otel's %x", id, attempt, got, want)
			}
		}
		if got, want := traces.AttemptSpanID(id), otel.AttemptSpanID(id); !slices.Equal(got, want) || len(got) != 8 {
			t.Errorf("AttemptSpanID(%q) %x, otel's %x", id, got, want)
		}
	}
}

// Acceptance step 1's call node: a row a span names goes to that span; every other row joins a node by call id and
// lane (a batch row alone), with task 02's ids, under the span its parent_span_id names or the root.
func TestCallNodes(t *testing.T) {
	spans, rows := callTrace()
	nodes, spanRows := traces.CallNodes(spans, rows, cS1)
	if len(spanRows) != 1 || len(spanRows[cS2]) != 1 || spanRows[cS2][0].ID != cR2 {
		t.Fatalf("span rows %v", spanRows)
	}
	if len(nodes) != 4 {
		t.Fatalf("%d nodes, want 4: %+v", len(nodes), nodes)
	}
	g, b1, b2, h := nodes[0], nodes[1], nodes[2], nodes[3] // by first start: 100, 300, 310, 500
	if g.CallID != cG || b1.CallID != cB || b2.CallID != cB || h.CallID != cH {
		t.Fatalf("node order %s %s %s %s", g.CallID, b1.CallID, b2.CallID, h.CallID)
	}
	if g.NodeID != hexID(otel.CallSpanID(cG, 1)) || g.ParentSpanID != cS6 || g.Status != "ok" || !g.FellBack ||
		g.Operation != "support.reply" || g.Group != "support" || g.Variant != "a" || g.Model != "small-1" ||
		g.CacheStatus != string(core.CacheOff) || g.Prompt != "support@3" || g.Experiment != "exp-1" ||
		g.Payer != core.PayerOperator || g.Privacy != "zdr" || g.BudgetAction != "rerouted" || g.BudgetName != "monthly" ||
		g.TTFTMS != 40 || g.ErrorMessage != "" || g.Sensitive || !g.StartedAt.Equal(atMS(100)) {
		t.Errorf("G node %+v", g)
	}
	if g.LatencyMS != 330 { // G1 starts at 100, G2 ends at 230 + 200
		t.Errorf("G latency %d, want 330", g.LatencyMS)
	}
	if math.Round(g.CostUSD*1e9) != 3_200_000 || g.InputTokens != 20 || g.CacheReadTokens != 4 || g.CacheWriteTokens != 8 ||
		g.ReasoningTokens != 8 || g.OutputTokens != 10 {
		t.Errorf("G sums %+v", g)
	}
	want := []traces.CallAttempt{
		{SpanID: hexID(otel.AttemptSpanID(rows[5].ID)), RowID: rows[5].ID, Tier: 0, Vendor: "fake-a", VendorModel: "model-a1",
			Status: "error", ErrorKind: string(core.ErrRateLimit), LatencyMS: 120, CostUSD: 0.0002},
		{SpanID: hexID(otel.AttemptSpanID(rows[1].ID)), RowID: rows[1].ID, Tier: 1, Vendor: "fake-b", VendorModel: "model-b1",
			Status: "ok", LatencyMS: 200, CostUSD: 0.003},
	}
	if !slices.Equal(g.Attempts, want) {
		t.Errorf("G attempts %+v\nwant %+v", g.Attempts, want)
	}
	if b1.NodeID != hexID(otel.CallSpanID(cB, 1)) || b2.NodeID != hexID(otel.CallSpanID(cB, 2)) || len(b1.Attempts) != 1 || len(b2.Attempts) != 1 || b1.ParentSpanID != cS1 || b1.Prompt != "" {
		t.Errorf("batch nodes %+v %+v", b1, b2)
	}
	if h.ParentSpanID != cS1 || h.NodeID != hexID(otel.CallSpanID(cH, 1)) {
		t.Errorf("H node under %q, want the root", h.ParentSpanID)
	}

	// The last attempt failed: its error message, and any sensitive row marks the node.
	failed := slices.Clone(rows)
	failed[1].Status, failed[1].ErrorMessage, failed[1].Sensitive = "error", "upstream down", true
	nodes, _ = traces.CallNodes(spans, failed, cS1)
	if nodes[0].Status != "error" || nodes[0].ErrorMessage != "upstream down" || !nodes[0].Sensitive {
		t.Errorf("failed G %+v", nodes[0])
	}

	// With no span, every row is a node, each at the top.
	nodes, spanRows = traces.CallNodes(nil, rows, "")
	if len(nodes) != 5 || len(spanRows) != 0 {
		t.Fatalf("no spans: %d nodes, %v", len(nodes), spanRows)
	}
	for _, n := range nodes {
		if n.ParentSpanID != "" || n.Attempts == nil {
			t.Errorf("no spans: node %+v", n)
		}
	}
	if nodes, spanRows := traces.CallNodes(nil, nil, ""); nodes == nil || spanRows == nil {
		t.Error("no rows: nil lists")
	}
}
