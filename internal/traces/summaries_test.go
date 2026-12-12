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
		UpdatedAt:   now.UTC(),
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

// refreshStore answers RefreshTraces from answers, then forever with the last one.
type refreshStore struct {
	core.Store
	answers []int
	err     error
	calls   int
}

func (f *refreshStore) RefreshTraces(_ context.Context, limit int) (int, error) {
	f.calls++
	if limit != 1000 {
		panic(fmt.Sprint("limit ", limit))
	}
	if f.err != nil {
		return 0, f.err
	}
	n := f.answers[min(f.calls, len(f.answers))-1]
	return n, nil
}

func TestRefreshRound(t *testing.T) {
	ctx := context.Background()
	st := &refreshStore{answers: []int{1000, 1000, 3}}
	if err := RefreshRound(ctx, st); err != nil || st.calls != 3 {
		t.Fatalf("calls %d, err %v; want 3 and nil", st.calls, err)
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
	case <-time.After(10 * time.Second):
		t.Fatal("the round did not end at its budget")
	}

	boom := errors.New("boom")
	st = &refreshStore{err: boom}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || st.calls != 1 {
		t.Fatalf("calls %d, err %v; want 1 and boom", st.calls, err)
	}
}
