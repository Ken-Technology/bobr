// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

const traceT = "0af7651916cd43dd8448eb211c80319c"

var spanT0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// minimalSpan is a span with only the fields a span always has.
func minimalSpan(project string, i int) core.SpanRecord {
	start := spanT0.Add(time.Duration(i) * time.Millisecond)
	return core.SpanRecord{
		ID: fmt.Sprintf("0190a000-0000-7000-8000-%012x", i+1), Project: project, TraceID: traceT,
		SpanID: fmt.Sprintf("%016x", i+1), Name: "step", Type: core.SpanTypeSpan, Kind: "internal",
		StartedAt: start, EndedAt: start.Add(time.Millisecond), LatencyMS: 1, Status: core.SpanStatusUnset,
		Level: core.SpanLevelDefault, ReceivedAt: spanT0.Add(time.Hour),
	}
}

// fullSpan is a span with every field set, times with nanoseconds.
func fullSpan(project string) core.SpanRecord {
	start := spanT0.Add(123456789 * time.Nanosecond)
	return core.SpanRecord{
		ID: "0190a000-0000-7000-8000-0000000000ff", Project: project, TraceID: traceT, SpanID: "b7ad6b7169203331",
		ParentSpanID: "00f067aa0ba90201", Name: "chat", Type: core.SpanTypeGeneration, Kind: "client",
		StartedAt: start, EndedAt: start.Add(800 * time.Millisecond), LatencyMS: 800, Status: core.SpanStatusError,
		ErrorType: "PermissionDenied", Level: core.SpanLevelError, Service: "shop-agent", Operation: "shop-agent.chat",
		Tool: "lookup_order", Agent: "support-bot", Model: "small-1", CallID: "0190a000-0000-7000-8000-0000000000aa",
		ViaGateway: true, TraceName: "support-bot", UserID: "user-7", SessionID: "sess-42", Tenant: "acme",
		Environment: "staging", Release: "1.4.0", Version: "v2", Tags: []string{"beta", "vip"},
		TraceMetadata: map[string]string{"plan": "pro"}, Attributes: map[string]string{"gen_ai.provider.name": "openai"},
		Events: []core.SpanEvent{{Name: "exception", At: start.Add(time.Millisecond), Attributes: map[string]string{"exception.type": "X"}},
			{Name: "note", At: start.Add(2 * time.Millisecond)}},
		HasText: true, Sensitive: true, Caller: "app-1", ReceivedAt: spanT0.Add(time.Hour + 987654321),
	}
}

// stored is a span as TraceSpans answers it: times to the microsecond, nil lists and maps empty.
func stored(r core.SpanRecord) core.SpanRecord {
	us := func(t time.Time) time.Time { return t.Truncate(time.Microsecond) }
	r.StartedAt, r.EndedAt, r.ReceivedAt = us(r.StartedAt), us(r.EndedAt), us(r.ReceivedAt)
	if r.Tags == nil {
		r.Tags = []string{}
	}
	if r.TraceMetadata == nil {
		r.TraceMetadata = map[string]string{}
	}
	if r.Attributes == nil {
		r.Attributes = map[string]string{}
	}
	if r.Events == nil {
		r.Events = []core.SpanEvent{}
	}
	return r
}

// A span with every field and one with only the required ones come back as they were put.
func TestPutSpansRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	in := []core.SpanRecord{fullSpan("demo"), minimalSpan("demo", 0)}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != 2 {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	got, err := st.TraceSpans(ctx, "demo", traceT)
	if err != nil || len(got) != 2 {
		t.Fatalf("TraceSpans: %d spans, %v", len(got), err)
	}
	// By start time: the minimal span starts at spanT0, the full one 123 ms later.
	for i, want := range []core.SpanRecord{stored(in[1]), stored(in[0])} {
		if !reflect.DeepEqual(got[i], want) {
			t.Errorf("span %d:\n got %+v\nwant %+v", i, got[i], want)
		}
	}
	if got[0].CallID != "" {
		t.Errorf("an empty call id reads %q", got[0].CallID)
	}
	if n, err := st.PutSpans(ctx, nil, nil); err != nil || n != 0 {
		t.Fatalf("no spans: %d %v", n, err)
	}
	if spans, err := st.TraceSpans(ctx, "demo", "1af7651916cd43dd8448eb211c80319c"); err != nil || spans == nil || len(spans) != 0 {
		t.Fatalf("an unknown trace: %v %v, want an empty slice", spans, err)
	}
}

// Spans already stored are skipped; a statement that holds one span twice stores it once; the trace is marked dirty.
func TestPutSpansIdempotent(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	in := []core.SpanRecord{fullSpan("demo"), minimalSpan("demo", 0)}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != 2 {
		t.Fatalf("first: %d %v", n, err)
	}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
	twice := minimalSpan("demo", 7)
	if n, err := st.PutSpans(ctx, []core.SpanRecord{twice, twice}, nil); err != nil || n != 1 {
		t.Fatalf("one span twice: %d %v", n, err)
	}
	var dirty int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM traces_dirty WHERE project = 'demo' AND trace_id = $1`, traceT).Scan(&dirty); err != nil || dirty != 1 {
		t.Fatalf("traces_dirty: %d %v", dirty, err)
	}
}

// 2,500 spans of one trace go in three statements of at most 1,000 and all come back.
func TestPutSpansChunks(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	in := make([]core.SpanRecord, 2500)
	for i := range in {
		in[i] = minimalSpan("demo", i)
	}
	// A statement-level trigger of this test's database counts the INSERT statements on spans.
	if _, err := st.Pool().Exec(ctx, `CREATE TABLE span_statements (n int);
		CREATE FUNCTION count_span_statements() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO span_statements VALUES (1); RETURN NULL; END $$;
		CREATE TRIGGER count_span_statements AFTER INSERT ON spans FOR EACH STATEMENT EXECUTE FUNCTION count_span_statements()`); err != nil {
		t.Fatal(err)
	}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != 2500 {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	var statements int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM span_statements`).Scan(&statements); err != nil || statements != 3 {
		t.Fatalf("%d statements, %v; want 3", statements, err)
	}
	got, err := st.TraceSpans(ctx, "demo", traceT)
	if err != nil || len(got) != 2500 || got[2499].SpanID != in[2499].SpanID {
		t.Fatalf("TraceSpans: %d spans, %v", len(got), err)
	}
}

// A span of trace T in project a is not in project b's trace T.
func TestTraceSpansProject(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	if n, err := st.PutSpans(ctx, []core.SpanRecord{minimalSpan("a", 0)}, nil); err != nil || n != 1 {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	if got, err := st.TraceSpans(ctx, "b", traceT); err != nil || len(got) != 0 {
		t.Fatalf("project b: %d spans, %v", len(got), err)
	}
	if got, err := st.TraceSpans(ctx, "a", traceT); err != nil || len(got) != 1 {
		t.Fatalf("project a: %d spans, %v", len(got), err)
	}
}

// TraceSpans answers at most 100,000 spans of a trace, the first by start time.
func TestTraceSpansLimit(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
		SELECT 'demo', $1, lpad(to_hex(i), 16, '0'), gen_random_uuid(), 'step', 'span', 'internal',
		  $2::timestamptz + i * interval '1 microsecond', $2::timestamptz + i * interval '1 microsecond', 'unset'
		FROM generate_series(1, 100001) AS i`, traceT, spanT0); err != nil {
		t.Fatal(err)
	}
	got, err := st.TraceSpans(ctx, "demo", traceT)
	if err != nil || len(got) != 100_000 || got[99_999].SpanID != fmt.Sprintf("%016x", 100_000) {
		t.Fatalf("TraceSpans: %d spans, %v; want the first 100,000", len(got), err)
	}
}

// SpanRefs answers the record id, has_text and sensitive of the project's stored spans among the keys; a key
// with no stored span is absent.
func TestSpanRefs(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const s1, s2, missing = "0000000000000001", "0000000000000002", "0000000000000009"
	text, secret, other := ruleSpan("p", a, s1, 1, false), ruleSpan("p", a, s2, 2, true), ruleSpan("q", a, s1, 3, false)
	text.HasText, other.HasText = true, true
	if n, err := st.PutSpans(ctx, []core.SpanRecord{text, secret, other}, nil); err != nil || n != 3 {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	got, err := st.SpanRefs(ctx, "p", [][2]string{{a, s1}, {a, s2}, {a, missing}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]string]core.SpanRef{{a, s1}: {ID: text.ID, HasText: true}, {a, s2}: {ID: secret.ID, Sensitive: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("p: %+v, want %+v", got, want)
	}
	if got, err := st.SpanRefs(ctx, "p", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no keys: %v %v, want an empty map", got, err)
	}
}

// SummarizedTraces answers the trace ids among the asked that have a summary in the project.
func TestSummarizedTraces(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	const a, b, c = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc"
	if _, err := st.Pool().Exec(ctx, `INSERT INTO traces (project, trace_id, started_at, ended_at)
		VALUES ('p', $1, $3, $3), ('q', $2, $3, $3)`, a, b, spanT0); err != nil {
		t.Fatal(err)
	}
	got, err := st.SummarizedTraces(ctx, "p", []string{a, b, c, ""})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{a: true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("p: %v, want %v", got, want)
	}
	if got, err := st.SummarizedTraces(ctx, "p", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no ids: %v %v, want an empty map", got, err)
	}
}
