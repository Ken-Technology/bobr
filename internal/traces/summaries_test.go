// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

var sumT0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

const sumTrace = "0af7651916cd43dd8448eb211c80319c"

func at(ms int) time.Time { return sumT0.Add(time.Duration(ms) * time.Millisecond) }

// AgentRunSpans and AgentRunRows are the trace of acceptance step 2 as TestSummarize and the store's
// TestRefreshTraces build it: a root agent span with the trace's user, session, environment, release, tags
// and metadata; a child with no trace name; a failed tool span; a model-call span with its otel row; and
// a gateway call (attempt 1 failed, attempt 2 ok) made inside the root span.
func AgentRunSpans(project string) []core.SpanRecord {
	sp := func(n int, spanID, parent, name, typ string, start, end int) core.SpanRecord {
		return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8000-%012x", n), Project: project, TraceID: sumTrace,
			SpanID: spanID, ParentSpanID: parent, Name: name, Type: typ, Kind: "internal", StartedAt: at(start), EndedAt: at(end),
			LatencyMS: int64(end - start), Status: core.SpanStatusOK, Level: core.SpanLevelDefault, ReceivedAt: at(5000)}
	}
	root := sp(1, "b7ad6b7169203331", "", "invoke_agent support-bot", core.SpanTypeAgent, 0, 2000)
	root.Agent, root.Operation, root.UserID, root.SessionID = "support-bot", "invoke_agent", "user-7", "sess-42"
	root.Environment, root.Release, root.Tags = "staging", "1.4.0", []string{"vip", "beta"}
	root.TraceMetadata = map[string]string{"plan": "pro"}
	child := sp(2, "00f067aa0ba90202", root.SpanID, "execute_tool lookup_order", core.SpanTypeTool, 100, 300)
	child.Tool, child.Operation, child.Environment = "lookup_order", "execute_tool", "prod"
	refund := sp(3, "00f067aa0ba90204", root.SpanID, "execute_tool refund", core.SpanTypeTool, 400, 500)
	refund.Tool, refund.Operation, refund.Status, refund.ErrorType = "refund", "execute_tool", core.SpanStatusError, "denied"
	model := sp(4, "00f067aa0ba90201", root.SpanID, "chat", core.SpanTypeGeneration, 600, 900)
	model.CallID, model.Model, model.Operation = "0190a000-0000-7000-8000-0000000000a1", "small-1", "chat"
	return []core.SpanRecord{model, refund, root, child} // any order
}

func AgentRunRows(project string) []core.CallRow {
	row := func(id, callID string, attempt int, start int, status string, cost float64) core.CallRow {
		return core.CallRow{ID: id, CallID: callID, Attempt: attempt, Project: project, StartedAt: at(start), Operation: "support.reply",
			Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: status, CostUSD: cost, CostSource: core.CostPriceTable,
			LatencyMS: 200, TraceID: sumTrace, ParentSpanID: "b7ad6b7169203331", CacheStatus: core.CacheOff, Lane: core.LaneSync,
			Payer: core.PayerOperator, Usage: core.Usage{InputTokens: 10, CacheReadTokens: 2, CacheWriteTokens: 3,
				CacheWriteLongTokens: 1, ReasoningTokens: 4, OutputTokens: 5}}
	}
	otelRow := row("0190a000-0000-7000-8000-0000000000a1", "0190a000-0000-7000-8000-0000000000a1", 1, 600, "ok", 0.000123456)
	otelRow.Operation, otelRow.Source, otelRow.LatencyMS = "chat", "otel", 300
	first := row("0190a000-0000-7000-8000-0000000000b1", "0190a000-0000-7000-8000-0000000000b1", 1, 1000, "error", 0)
	first.ErrorKind, first.HTTPStatus = core.ErrRateLimit, 429
	second := row("0190a000-0000-7000-8000-0000000000b2", "0190a000-0000-7000-8000-0000000000b1", 2, 1100, "ok", 0.000021)
	second.SessionID = "sess-other"
	return []core.CallRow{second, otelRow, first}
}

// The summary of acceptance step 2, field by field.
func TestSummarize(t *testing.T) {
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.FixedZone("x", 3600))
	s, listed := Summarize("demo", sumTrace, AgentRunSpans("demo"), AgentRunRows("demo"), 10000, now)
	if !listed {
		t.Fatal("listed false")
	}
	want := core.TraceSummary{
		Project: "demo", TraceID: sumTrace, Name: "invoke_agent support-bot", RootSpanID: "b7ad6b7169203331",
		StartedAt: at(0), EndedAt: at(2000), DurationMS: 2000, Status: "error", Errors: 1, Spans: 4, Calls: 2,
		CostUSD: 0.000144456, InputTokens: 30, CacheReadTokens: 6, CacheWriteTokens: 12, ReasoningTokens: 12, OutputTokens: 15,
		UserID: "user-7", SessionID: "sess-42", Environment: "staging", Release: "1.4.0",
		Tags: []string{"beta", "vip"}, Metadata: map[string]string{"plan": "pro"},
		Operations:  []string{"chat", "execute_tool", "invoke_agent", "support.reply"},
		Models:      []string{"small-1"},
		Names:       []string{"chat", "execute_tool lookup_order", "execute_tool refund", "invoke_agent support-bot", "support.reply"},
		Tools:       []string{"lookup_order", "refund"},
		Agents:      []string{"support-bot"},
		FailedSteps: []string{"execute_tool refund", "refund"},
		// The refund failed under the root, which went on: the trace recovered.
		RootStatus: "ok", FirstFailedStep: "execute_tool refund",
		UpdatedAt: now.UTC(),
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("summary\n got %+v\nwant %+v", s, want)
	}
	if s.StartedAt.Location() != time.UTC || s.UpdatedAt.Location() != time.UTC {
		t.Errorf("times not in UTC: %v %v", s.StartedAt, s.UpdatedAt)
	}
	// The input is never changed.
	if spans := AgentRunSpans("demo"); spans[0].Name != "chat" {
		t.Fatal("fixture changed")
	}
}

// A trace with a span stored with capture off takes its name, names, tools, agents, failed steps, tags and metadata
// only from such spans: the root, stored before capture turned off for the trace, gives only its type as its step's
// name, so a name, tag or metadata key it holds as sent never reaches the summary. A trace with no such span is
// summarized as before.
func TestSummarizeCaptureOffTrace(t *testing.T) {
	spans := AgentRunSpans("demo")
	for i := range spans {
		if spans[i].ParentSpanID == "" {
			spans[i].Name, spans[i].TraceName = "my card was charged twice", "my card was charged twice"
		} else {
			spans[i].CaptureOff = true
		}
	}
	s, _ := Summarize("demo", sumTrace, spans, AgentRunRows("demo"), 10000, sumT0)
	if s.Name != "chat" || len(s.Tags) != 0 || len(s.Metadata) != 0 || len(s.Agents) != 0 ||
		!slices.Equal(s.Names, []string{"agent", "chat", "execute_tool lookup_order", "execute_tool refund", "support.reply"}) ||
		!slices.Equal(s.Tools, []string{"lookup_order", "refund"}) || !slices.Equal(s.FailedSteps, []string{"execute_tool refund", "refund"}) {
		t.Errorf("capture off: name %q, names %v, tools %v, agents %v, failed %v, tags %v, metadata %v",
			s.Name, s.Names, s.Tools, s.Agents, s.FailedSteps, s.Tags, s.Metadata)
	}
	if s.UserID != "user-7" || s.SessionID != "sess-42" || s.Spans != 4 || s.Errors != 1 {
		t.Errorf("capture off changed an id or a count: %+v", s)
	}
	for i := range spans {
		spans[i].CaptureOff = false
	}
	if on, _ := Summarize("demo", sumTrace, spans, AgentRunRows("demo"), 10000, sumT0); on.Name != "my card was charged twice" ||
		!slices.Contains(on.Names, "my card was charged twice") || on.Metadata["plan"] != "pro" || len(on.Tags) != 2 {
		t.Errorf("capture on: name %q, names %v, metadata %v, tags %v", on.Name, on.Names, on.Metadata, on.Tags)
	}
}

// A model-call span and its row fail once; a failed gateway call no span names fails once.
func TestSummarizeErrorsOnce(t *testing.T) {
	spans := AgentRunSpans("demo")
	rows := AgentRunRows("demo")
	for i := range spans {
		if spans[i].CallID != "" {
			spans[i].Status = core.SpanStatusError
		}
	}
	for i := range rows {
		rows[i].Status = "error"
	}
	s, _ := Summarize("demo", sumTrace, spans, rows, 0, sumT0)
	// refund and the model-call span (its row counts with it), then the gateway call: its last attempt failed.
	if s.Errors != 3 || s.Status != "error" {
		t.Fatalf("errors %d status %s, want 3 error", s.Errors, s.Status)
	}
	if want := []string{"chat", "execute_tool refund", "refund", "support.reply"}; !slices.Equal(s.FailedSteps, want) {
		t.Fatalf("failed steps %v, want %v", s.FailedSteps, want)
	}
	// Only the gateway call, alone, with a parent span: listed, one error, its operation the step.
	gateway := slices.DeleteFunc(slices.Clone(rows), func(r core.CallRow) bool { return r.Source == "otel" })
	s, listed := Summarize("demo", sumTrace, nil, gateway, 0, sumT0)
	if !listed || s.Errors != 1 || s.Calls != 1 || !slices.Equal(s.FailedSteps, []string{"support.reply"}) || s.Truncated {
		t.Fatalf("lone call: listed %v %+v", listed, s)
	}
	// A call whose later attempt failed after an ok one is failed: the last attempt decides.
	rows = AgentRunRows("demo")
	rows[0].Status, rows[2].Status = "error", "ok"
	if s, _ := Summarize("demo", sumTrace, nil, rows, 0, sumT0); s.Errors != 1 {
		t.Fatalf("errors %d, want 1", s.Errors)
	}
}

// stepSpan is a span of sumTrace for the root status and first failed step tests: ok unless failed.
func stepSpan(spanID, parent, name string, start int, failed bool) core.SpanRecord {
	s := core.SpanRecord{Project: "demo", TraceID: sumTrace, SpanID: spanID, ParentSpanID: parent, Name: name, Type: core.SpanTypeSpan,
		StartedAt: at(start), EndedAt: at(start + 100), LatencyMS: 100, Status: core.SpanStatusOK}
	if failed {
		s.Status = core.SpanStatusError
	}
	return s
}

// stepCall is a one-attempt gateway call of sumTrace under parent, n its number.
func stepCall(n int, parent, operation string, start int, status string) core.CallRow {
	id := fmt.Sprintf("0190a000-0000-7000-8000-0000000000c%d", n)
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at(start), Operation: operation, Status: status,
		LatencyMS: 50, TraceID: sumTrace, ParentSpanID: parent, Lane: core.LaneSync}
}

// root_status is a fact about the steps at the top of the tree, never read from names: a trace named apart from
// its root span fails with that span, and a step that shares the root's name does not fail the root.
func TestSummarizeRootStatus(t *testing.T) {
	const a, b, c, gone = "00000000000000a1", "00000000000000b1", "00000000000000c1", "00000000000000f1"
	named := stepSpan(a, "", "invoke_agent root", 0, true)
	named.TraceName = "checkout"
	gateway := stepSpan(a, "", "chat", 0, false)
	gateway.ViaGateway = true
	for name, tc := range map[string]struct {
		spans      []core.SpanRecord
		rows       []core.CallRow
		status     string
		rootStatus string
	}{
		"a named trace whose root failed": {[]core.SpanRecord{named, stepSpan(b, a, "lookup", 10, false)}, nil, "error", "error"},
		"a step under the root failed, with the root's name": {
			[]core.SpanRecord{stepSpan(a, "", "agent", 0, false), stepSpan(b, a, "agent", 10, true)}, nil, "error", "ok"},
		"nothing failed": {[]core.SpanRecord{stepSpan(a, "", "agent", 0, false), stepSpan(b, a, "lookup", 10, false)}, nil, "ok", "ok"},
		"the second span with no parent failed": {
			[]core.SpanRecord{stepSpan(a, "", "agent", 0, false), stepSpan(b, "", "cleanup", 10, true)}, nil, "error", "error"},
		"no span without a parent: the root that stands in failed": {
			[]core.SpanRecord{stepSpan(a, gone, "worker", 0, true), stepSpan(b, gone, "other", 10, false)}, nil, "error", "error"},
		"no span without a parent: a later one failed": {
			[]core.SpanRecord{stepSpan(a, gone, "worker", 0, false), stepSpan(b, gone, "other", 10, true)}, nil, "error", "ok"},
		"a call under the root failed": {
			[]core.SpanRecord{stepSpan(a, "", "agent", 0, false), stepSpan(b, a, "lookup", 10, false)},
			[]core.CallRow{stepCall(1, a, "support.reply", 20, "error")}, "error", "ok"},
		"no span: a call failed": {nil, []core.CallRow{stepCall(1, a, "support.reply", 0, "ok"), stepCall(2, a, "support.reply", 10, "error")},
			"error", "error"},
		"no span: no call failed": {nil, []core.CallRow{stepCall(1, a, "support.reply", 0, "ok")}, "ok", "ok"},
		"the root is the client span around its one call, which failed": {
			[]core.SpanRecord{gateway}, []core.CallRow{stepCall(1, a, "support.reply", 5, "error")}, "error", "error"},
		"the root around a call has another step: the call is a step under it": {
			[]core.SpanRecord{gateway, stepSpan(c, a, "lookup", 10, false)}, []core.CallRow{stepCall(1, a, "support.reply", 5, "error")},
			"error", "ok"},
		"a call whose parent is not stored sits under the root": {
			[]core.SpanRecord{gateway}, []core.CallRow{stepCall(1, gone, "support.reply", 5, "error")}, "error", "error"},
	} {
		s, _ := Summarize("demo", sumTrace, tc.spans, tc.rows, 0, sumT0)
		if s.Status != tc.status || s.RootStatus != tc.rootStatus {
			t.Errorf("%s: status %q root status %q, want %q %q", name, s.Status, s.RootStatus, tc.status, tc.rootStatus)
		}
	}
}

// first_failed_step is the step Failing puts first: the deepest failed step, then the one that started first,
// whatever its name sorts as. With capture off for the trace a span stored before that gives only its type.
func TestSummarizeFirstFailedStep(t *testing.T) {
	const a, b, c, d = "00000000000000a1", "00000000000000b1", "00000000000000c1", "00000000000000d1"
	root := func(failed bool) core.SpanRecord { return stepSpan(a, "", "agent", 0, failed) }
	for name, tc := range map[string]struct {
		spans []core.SpanRecord
		rows  []core.CallRow
		want  string
	}{
		"nothing failed": {[]core.SpanRecord{root(false), stepSpan(b, a, "lookup", 10, false)}, nil, ""},
		"the earlier of two, not the first by name": {
			[]core.SpanRecord{root(false), stepSpan(c, a, "alpha", 200, true), stepSpan(b, a, "zeta", 10, true)}, nil, "zeta"},
		"the step under a failed step, not the root that failed with it": {
			[]core.SpanRecord{root(true), stepSpan(b, a, "plan", 10, true), stepSpan(c, b, "refund", 20, true)}, nil, "refund"},
		"a call under a step is deeper than the step": {
			[]core.SpanRecord{root(false), stepSpan(b, a, "plan", 10, true)}, []core.CallRow{stepCall(1, b, "support.reply", 500, "error")},
			"support.reply"},
		"a call under the root and a step beside it: the earlier": {
			[]core.SpanRecord{root(false), stepSpan(b, a, "plan", 300, true)}, []core.CallRow{stepCall(1, a, "support.reply", 20, "error")},
			"support.reply"},
		"no span: the earlier failed call": {nil,
			[]core.CallRow{stepCall(2, d, "support.reply", 40, "error"), stepCall(1, d, "support.summarize", 10, "error")}, "support.summarize"},
	} {
		s, _ := Summarize("demo", sumTrace, tc.spans, tc.rows, 0, sumT0)
		if s.FirstFailedStep != tc.want {
			t.Errorf("%s: first failed step %q, want %q", name, s.FirstFailedStep, tc.want)
		}
		if f := Failing(firstOrdered(tc.spans, tc.rows)); tc.want != "" && (len(f) == 0 || f[0].Name != tc.want) {
			t.Errorf("%s: Failing puts %+v first, want %q", name, f, tc.want)
		}
	}
	// Capture off: the failed span stored before capture turned off gives its type, as failed_steps does.
	spans := []core.SpanRecord{root(false), stepSpan(b, a, "my card was charged twice", 10, true)}
	spans[0].CaptureOff = true
	if s, _ := Summarize("demo", sumTrace, spans, nil, 0, sumT0); s.FirstFailedStep != core.SpanTypeSpan || !slices.Equal(s.FailedSteps, []string{core.SpanTypeSpan}) {
		t.Errorf("capture off: first failed step %q, failed steps %v", s.FirstFailedStep, s.FailedSteps)
	}
}

// firstOrdered is Failing's input for spans and rows, as the trace route builds it.
func firstOrdered(spans []core.SpanRecord, rows []core.CallRow) ([]core.SpanRecord, []int, []CallNode) {
	ordered, depth := Ordered(spans)
	root := ""
	if len(ordered) > 0 {
		root = ordered[0].SpanID
	}
	nodes, _ := CallNodes(ordered, rows, root)
	return ordered, depth, nodes
}

// Cost is summed in nano-dollars, so the sum is the rows' to the nano-dollar (money rule).
func TestSummarizeCostNanos(t *testing.T) {
	var rows []core.CallRow
	for i, c := range []float64{0.1, 0.2, 0.000000001} {
		rows = append(rows, core.CallRow{ID: fmt.Sprint(i), CallID: fmt.Sprint(i), Attempt: 1, StartedAt: at(i), CostUSD: c,
			Status: "ok", ParentSpanID: "b7ad6b7169203331", CostSource: core.CostPriceTable})
	}
	if n := CostNanos(rows); n != 300000001 {
		t.Fatalf("nanos %d, want 300000001", n)
	}
	s, _ := Summarize("demo", sumTrace, nil, rows, 0, sumT0)
	if s.CostUSD != 0.300000001 || int64(math.Round(s.CostUSD*1e9)) != 300000001 {
		t.Fatalf("cost %.12f", s.CostUSD)
	}
	// Unpriced: cost source none with usage, or ok with no usage and no cache hit; a cache hit is free on purpose.
	rows[0].CostSource, rows[0].CostUSD = core.CostNone, 0
	rows[1].CostSource, rows[1].CostUSD, rows[1].CacheStatus = core.CostNone, 0, core.CacheHit
	if s, _ := Summarize("demo", sumTrace, nil, rows, 0, sumT0); s.UnpricedCalls != 1 {
		t.Fatalf("unpriced %d, want 1", s.UnpricedCalls)
	}
}

// The limits: 20 tags, 50 metadata keys and 8 KiB, 200 values a list, and truncated at max_spans_per_trace.
func TestSummarizeLimits(t *testing.T) {
	root := core.SpanRecord{SpanID: "0000000000000001", Name: "root", StartedAt: sumT0, EndedAt: at(1), TraceMetadata: map[string]string{}}
	for i := range 25 {
		root.Tags = append(root.Tags, fmt.Sprintf("t%02d", 24-i)) // seen t24 first, so t24..t05 are kept
	}
	for i := range 60 {
		root.TraceMetadata[fmt.Sprintf("k%02d", i)] = "v"
	}
	spans := []core.SpanRecord{root}
	for i := range 249 {
		spans = append(spans, core.SpanRecord{SpanID: fmt.Sprintf("%016x", i+2), ParentSpanID: root.SpanID,
			Name: fmt.Sprintf("step-%03d", i), StartedAt: at(i + 1), EndedAt: at(i + 2), Tags: []string{"late"}})
	}
	s, _ := Summarize("demo", sumTrace, spans, nil, 250, sumT0)
	if len(s.Tags) != 20 || s.Tags[0] != "t05" || s.Tags[19] != "t24" || slices.Contains(s.Tags, "late") {
		t.Errorf("tags %v", s.Tags)
	}
	if len(s.Metadata) != 50 || s.Metadata["k49"] != "v" || s.Metadata["k50"] != "" {
		t.Errorf("metadata %d keys", len(s.Metadata))
	}
	if len(s.Names) != 200 || s.Names[0] != "root" || s.Names[199] != "step-198" {
		t.Errorf("names %d: %v ... %v", len(s.Names), s.Names[0], s.Names[len(s.Names)-1])
	}
	if !s.Truncated {
		t.Error("250 spans at max 250: truncated false")
	}
	if s, _ := Summarize("demo", sumTrace, spans, nil, 251, sumT0); s.Truncated {
		t.Error("250 spans at max 251: truncated true")
	}

	// 8 KiB of metadata: the root's first, then a later span's value that would pass the cap stops being added,
	// and a smaller one that fits is still added. A key the root has keeps the root's value.
	big := strings.Repeat("x", 4000)
	root.TraceMetadata = map[string]string{"a": big, "b": big} // 8,002 bytes
	later := core.SpanRecord{SpanID: "0000000000000002", ParentSpanID: root.SpanID, StartedAt: at(1), EndedAt: at(2),
		TraceMetadata: map[string]string{"a": "other", "c": strings.Repeat("y", 200), "d": strings.Repeat("z", 180)}}
	s, _ = Summarize("demo", sumTrace, []core.SpanRecord{later, root}, nil, 0, sumT0)
	if len(s.Metadata) != 3 || s.Metadata["a"] != big || s.Metadata["c"] != "" || len(s.Metadata["d"]) != 180 {
		t.Errorf("metadata keys %d, a %d bytes, c %q", len(s.Metadata), len(s.Metadata["a"]), s.Metadata["c"])
	}
}

// A lone gateway call is not listed; a row with a parent span is, and so is a trace of spans only.
func TestSummarizeListed(t *testing.T) {
	if s, listed := Summarize("demo", sumTrace, nil, nil, 0, sumT0); listed || !reflect.DeepEqual(s, core.TraceSummary{}) {
		t.Fatalf("nothing: listed %v %+v", listed, s)
	}
	lone := core.CallRow{ID: "c1", CallID: "c1", Attempt: 1, StartedAt: sumT0, Operation: "support.reply", Status: "ok"}
	s, listed := Summarize("demo", sumTrace, nil, []core.CallRow{lone}, 0, sumT0)
	if listed || s.Name != "support.reply" || s.Calls != 1 {
		t.Fatalf("lone call: listed %v %+v", listed, s)
	}
	lone.ParentSpanID = "b7ad6b7169203331"
	if _, listed := Summarize("demo", sumTrace, nil, []core.CallRow{lone}, 0, sumT0); !listed {
		t.Fatal("a row with a parent span is not listed")
	}
	if _, listed := Summarize("demo", sumTrace, AgentRunSpans("demo"), nil, 0, sumT0); !listed {
		t.Fatal("a trace of spans is not listed")
	}
	// Every list and map is non-nil, so the JSON never holds null.
	s, _ = Summarize("demo", sumTrace, nil, []core.CallRow{{ID: "c1", CallID: "c1", StartedAt: sumT0}}, 0, sumT0)
	if s.Tags == nil || s.Metadata == nil || s.Operations == nil || s.Models == nil || s.Names == nil || s.Tools == nil ||
		s.Agents == nil || s.FailedSteps == nil {
		t.Fatalf("a nil list: %+v", s)
	}
}

// The name: a child's trace_name over the root's span name; with none the root's name; with no span the first row's operation.
func TestSummarizeName(t *testing.T) {
	spans := AgentRunSpans("demo")
	spans[3].TraceName = "refund flow" // the child execute_tool lookup_order
	if s, _ := Summarize("demo", sumTrace, spans, nil, 0, sumT0); s.Name != "refund flow" {
		t.Fatalf("name %q", s.Name)
	}
	spans[2].TraceName = "root's name" // the root's own trace_name comes first
	if s, _ := Summarize("demo", sumTrace, spans, nil, 0, sumT0); s.Name != "root's name" {
		t.Fatalf("name %q", s.Name)
	}
	if s, _ := Summarize("demo", sumTrace, AgentRunSpans("demo"), nil, 0, sumT0); s.Name != "invoke_agent support-bot" {
		t.Fatalf("name %q", s.Name)
	}
	rows := AgentRunRows("demo") // the first by start is the otel row, operation chat
	if s, _ := Summarize("demo", sumTrace, nil, rows, 0, sumT0); s.Name != "chat" || s.RootSpanID != "" || s.Spans != 0 {
		t.Fatalf("no span: %+v", s)
	}
}

// The sample hash agrees with task 06's exporter sampler and task 43's span sampler.
func TestSampleKeeps(t *testing.T) {
	const a, b = "0af7651916cd43dd8448eb211c80319c", "7c1d2e3f405162738495a6b7c8d9eaf1"
	if v := sampleValue(a); math.Abs(v-0.085807140969267) > 1e-15 {
		t.Errorf("sampleValue(a) = %.15f", v)
	}
	if v := sampleValue(b); math.Abs(v-0.749600952968881) > 1e-15 {
		t.Errorf("sampleValue(b) = %.15f", v)
	}
	for _, id := range []string{a, b} {
		if !SampleKeeps(id, 1) || SampleKeeps(id, 0) || SampleKeeps(id, math.NaN()) {
			t.Errorf("%s: rate 1 drops it or rate 0 keeps it", id)
		}
	}
	if !SampleKeeps(a, 0.5) || SampleKeeps(b, 0.5) {
		t.Error("rate 0.5: want a kept and b dropped")
	}
}

// refreshStore answers RefreshTraces from answers, then forever with the last one, and with err beside it: no
// answers is 0. ScanTraceSummaries, the read of the summaries stored before root_status, answers scanErr, and done
// once it was called more than batches times.
type refreshStore struct {
	core.Store
	answers []int
	err     error
	calls   int
	batches int
	scans   int
	scanErr error
}

func (f *refreshStore) ScanTraceSummaries(_ context.Context, limit int) (bool, error) {
	f.scans++
	if limit != 200 {
		panic(fmt.Sprint("scan limit ", limit))
	}
	return f.scans > f.batches, f.scanErr
}

func (f *refreshStore) RefreshTraces(_ context.Context, limit int) (int, error) {
	f.calls++
	if limit != 1000 {
		panic(fmt.Sprint("limit ", limit))
	}
	if len(f.answers) == 0 {
		return 0, f.err
	}
	return f.answers[min(f.calls, len(f.answers))-1], f.err
}

func TestRefreshRound(t *testing.T) {
	ctx := context.Background()
	st := &refreshStore{answers: []int{1000, 1000, 3}}
	if err := RefreshRound(ctx, st); err != nil || st.calls != 3 {
		t.Fatalf("calls %d, err %v; want 3 and nil", st.calls, err)
	}
	// The marks were all taken, so the round asks for the summaries stored before root_status: none is left.
	if st.scans != 1 {
		t.Fatalf("a round that took every mark read the earlier summaries %d times, want once", st.scans)
	}
	// Two batches of them are left: the round rebuilds each before it reads the next, and ends when none is left.
	st = &refreshStore{answers: []int{0, 200, 200, 0}, batches: 2}
	if err := RefreshRound(ctx, st); err != nil || st.calls != 3 || st.scans != 3 {
		t.Fatalf("calls %d, scans %d, err %v; want 3, 3 and nil", st.calls, st.scans, err)
	}
	// A read that fails is the round's error.
	scanBoom := errors.New("scan boom")
	st = &refreshStore{answers: []int{0}, batches: 5, scanErr: scanBoom}
	if err := RefreshRound(ctx, st); !errors.Is(err, scanBoom) || st.scans != 1 {
		t.Fatalf("scans %d, err %v; want 1 and scan boom", st.scans, err)
	}

	old := refreshBudget
	refreshBudget = 50 * time.Millisecond
	t.Cleanup(func() { refreshBudget = old })
	st = &refreshStore{answers: []int{1000}}
	done := make(chan error, 1)
	go func() { done <- RefreshRound(ctx, st) }()
	select {
	case err := <-done:
		if err != nil || st.calls < 2 {
			t.Fatalf("calls %d, err %v", st.calls, err)
		}
		// Marks were waiting until the round ran out of time: it added none of the earlier summaries to them.
		if st.scans != 0 {
			t.Fatalf("a round that ran out of time read the earlier summaries %d times, want never", st.scans)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the round did not end at its budget")
	}

	// With batches of the earlier summaries left and no mark waiting, the round goes on until its time is up.
	st = &refreshStore{answers: []int{0}, batches: 1 << 30}
	go func() { done <- RefreshRound(ctx, st) }()
	select {
	case err := <-done:
		if err != nil || st.scans < 2 || st.calls < st.scans {
			t.Fatalf("calls %d, scans %d, err %v", st.calls, st.scans, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the round did not end at its budget while earlier summaries were left")
	}

	refreshBudget = old
	// A trace that cannot be rebuilt is the round's error, and does not keep the round from the earlier summaries:
	// its mark comes back every time, so a round that stopped at it would never read past the batch that marked it.
	boom := errors.New("boom")
	st = &refreshStore{answers: []int{1}, err: boom, batches: 2}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 3 || st.scans != 3 {
		t.Fatalf("a round with a trace that fails: calls %d, scans %d, err %v; want 3, 3 and boom", st.calls, st.scans, err)
	}
	// With none left to read the round ends after one read, with the error.
	st = &refreshStore{answers: []int{1}, err: boom}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 1 || st.scans != 1 {
		t.Fatalf("calls %d, scans %d, err %v; want 1, 1 and boom", st.calls, st.scans, err)
	}
	// The refresh's error is the one returned when the read fails too: it came first.
	st = &refreshStore{answers: []int{1}, err: boom, batches: 5, scanErr: scanBoom}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 1 || st.scans != 1 {
		t.Fatalf("calls %d, scans %d, err %v; want 1, 1 and boom", st.calls, st.scans, err)
	}
	// A refresh that failed before it took a mark was not failed by a trace: the round ends there, as before, and
	// adds no marks nothing would take.
	st = &refreshStore{err: boom, batches: 5}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 1 || st.scans != 0 {
		t.Fatalf("a refresh that took no mark: calls %d, scans %d, err %v; want 1, 0 and boom", st.calls, st.scans, err)
	}
	// A failure while marks are waiting ends the round only when the call rebuilt nothing: the database failed, or
	// every trace of the call did, and another call would do no better. When it was the traces that failed, 1000 of
	// them, the round reads one batch of the earlier summaries before it ends: marks that fail on every round are
	// always waiting, so a round that read the earlier summaries only once no mark waits would never read them. When
	// the database failed the round reads none: no trace failed, and the read would only add marks.
	for _, nothing := range []struct {
		err   error
		scans int
	}{{boom, 0}, {&core.TraceRefreshError{Failed: 1000, Err: boom}, 1}} {
		st = &refreshStore{answers: []int{1000}, err: nothing.err, batches: 5}
		if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 1 || st.scans != nothing.scans {
			t.Fatalf("a call of 1000 marks that rebuilt nothing (%T): calls %d, scans %d, err %v; want 1, %d and boom",
				nothing.err, st.calls, st.scans, err, nothing.scans)
		}
	}
	// That read failing, or finding none left, changes nothing: the round ends with the refresh's error.
	st = &refreshStore{answers: []int{1000}, err: &core.TraceRefreshError{Failed: 1000, Err: boom}, batches: 5, scanErr: scanBoom}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 1 || st.scans != 1 {
		t.Fatalf("1000 traces that fail and a read that fails: calls %d, scans %d, err %v; want 1, 1 and boom", st.calls, st.scans, err)
	}
	// The same when a trace or two of each call is rebuilt, so the round goes on until its time is up: it reads one
	// batch when the traces that failed in it reach 1000, and no second one, however many fail after that.
	refreshBudget = 50 * time.Millisecond
	st = &refreshStore{answers: []int{1000}, err: &core.TraceRefreshError{Failed: 600, Err: boom}, batches: 1 << 30}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls < 3 || st.scans != 1 {
		t.Fatalf("calls of 1000 marks where 600 traces fail, until the time is up: calls %d, scans %d, err %v; want 3 or more, 1 and boom",
			st.calls, st.scans, err)
	}
	refreshBudget = old
	// Fewer than 1000 traces that failed in the round leave the earlier summaries to the time no mark waits.
	st = &refreshStore{answers: []int{1000, 1000, 3}, err: &core.TraceRefreshError{Failed: 300, Err: boom}}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 3 || st.scans != 1 {
		t.Fatalf("three calls where 300 traces fail: calls %d, scans %d, err %v; want 3, 1 and boom", st.calls, st.scans, err)
	}
	// A call that rebuilt the others goes on: one trace that fails on every round must not hold a busy project to
	// 1000 traces a round. The round takes the marks that wait, then reads the earlier summaries, and answers the error.
	st = &refreshStore{answers: []int{1000, 1000, 3}, err: &core.TraceRefreshError{Failed: 1, Err: boom}, batches: 1}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 4 || st.scans != 2 {
		t.Fatalf("a call of 1000 marks with one trace that fails: calls %d, scans %d, err %v; want 4, 2 and boom", st.calls, st.scans, err)
	}
	// A round whose context has ended reads nothing more.
	ended, cancel := context.WithCancel(ctx)
	cancel()
	st = &refreshStore{answers: []int{1}, err: boom, batches: 5}
	if err := RefreshRound(ended, st); !errors.Is(err, boom) || st.scans != 0 {
		t.Fatalf("a round whose context ended: scans %d, err %v; want 0 and boom", st.scans, err)
	}
}
