// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The span rules through the ingester and Postgres: sensitivity, sampling, the window and the per-trace limit.
// The unit cases are in span_rules_internal_test.go.

const (
	secretTrace  = "3c4d5e6f708192a3b4c5d6e7f8091a2b" // examples/traces/agent-secret.json
	wideTrace    = "6b1c2d3e4f5061728394a5b6c7d8e9f0" // examples/traces/wide-trace.json
	sampledTrace = "7c1d2e3f405162738495a6b7c8d9eaf1" // examples/traces/sampled.json
)

func traceFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../examples/traces/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// spanCounts is the trace store's outcomes of the day of now, without ingest's own.
func spanCounts(t *testing.T, srv *servertest.Server, now time.Time) map[string]int64 {
	t.Helper()
	got := stats(t, srv, now)
	out := map[string]int64{}
	for _, o := range core.SpanOutcomes {
		if got[o] != 0 {
			out[o] = got[o]
		}
	}
	return out
}

// textOf is every column of the rows of table for trace, as text.
func textOf(t *testing.T, srv *servertest.Server, table, trace string) string {
	t.Helper()
	var text string
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT coalesce(string_agg(to_jsonb(t)::text, ' '), '') FROM `+
		table+` t WHERE project = $1 AND trace_id = $2`, srv.Project, trace).Scan(&text); err != nil {
		t.Fatal(err)
	}
	return text
}

// Acceptance step 5 (security rule): under an operation registered sensitive, every span of agent-secret.json is
// stored sensitive with no attributes, metadata or text, and keeps every other field the same spans keep when
// they are plain; its chat row is sensitive with no capture and no error message; "secret 7731", which every text
// of the file holds, is in no column of spans or calls for the trace.
func TestAgentSecret(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	body := traceFile(t, "agent-secret.json")
	// The same spans in another trace, posted before support.secret is registered: what the plain spans keep.
	const plainTrace = "3c4d5e6f708192a3b4c5d6e7f8091a2c"
	if out := ingest(in, srv, bytes.ReplaceAll(body, []byte(secretTrace), []byte(plainTrace)), true); out.Status != http.StatusOK {
		t.Fatalf("plain: %+v", out)
	}
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	refresh(t, srv)
	if out := ingest(in, srv, body, true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	spans, plain := traceSpans(t, srv, secretTrace), traceSpans(t, srv, plainTrace)
	if len(spans) != 4 || len(plain) != 4 {
		t.Fatalf("%d spans and %d plain spans, want 4 each", len(spans), len(plain))
	}
	for i, s := range spans {
		if !s.Sensitive || s.HasText || len(s.Attributes) != 0 || len(s.TraceMetadata) != 0 {
			t.Errorf("span %s: %+v", s.SpanID, s)
		}
		for _, e := range s.Events {
			if len(e.Attributes) != 0 {
				t.Errorf("span %s: event %s keeps attributes %v", s.SpanID, e.Name, e.Attributes)
			}
		}
		// Ids, name, type, kind, times, status, level, error type, service, operation, tool, agent, model, user,
		// session, tenant, environment, release, version, tags, and event names and times are the plain span's.
		want := plain[i]
		if want.Sensitive {
			t.Fatalf("plain span %s is sensitive", want.SpanID)
		}
		want.ID, want.TraceID, want.CallID, want.HasText, want.Sensitive = s.ID, s.TraceID, s.CallID, false, true
		want.Attributes, want.TraceMetadata, want.Events = s.Attributes, s.TraceMetadata, slices.Clone(want.Events)
		for j := range want.Events {
			want.Events[j].Attributes = nil
		}
		if !reflect.DeepEqual(s, want) {
			t.Errorf("span %s keeps\n%+v\nwant\n%+v", s.SpanID, s, want)
		}
	}
	if x4 := spans[3]; x4.SpanID != "a1b2c3d4e5f60004" || x4.Status != core.SpanStatusError || x4.CallID == "" {
		t.Fatalf("X4: %+v", x4)
	}
	var row core.CallRow
	for _, r := range otelRows(t, srv) {
		if r.TraceID == secretTrace {
			row = r
		}
	}
	if row.ID != spans[3].CallID || !row.Sensitive || row.HasCapture || row.ErrorMessage != "" {
		t.Fatalf("X4's row: %+v", row)
	}
	var captures int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM captures WHERE project = $1 AND call_id IN
		(SELECT call_id FROM calls WHERE project = $1 AND trace_id = $2)`, srv.Project, secretTrace).Scan(&captures); err != nil || captures != 0 {
		t.Fatalf("%d captures, %v", captures, err)
	}
	// The whole text, not its digits: the rows hold UUIDs and times, and one of them can hold 7731.
	for _, table := range []string{"spans", "calls"} {
		if text := textOf(t, srv, table, secretTrace); text == "" || strings.Contains(text, "secret 7731") {
			t.Errorf("%s of the trace: %s", table, text)
		}
	}
	// The root, the tool and the retrieval span of the secret trace had text (task 44): it is dropped, not stored.
	if got, want := spanCounts(t, srv, clk.Now()), map[string]int64{"span_stored": 8, "span_text_dropped_sensitive": 3}; !maps.Equal(got, want) {
		t.Errorf("counts %v, want %v", got, want)
	}
}

// A Vercel AI SDK call whose functionId is not a bobr name: its model-call row takes the operation nameOf makes of
// it, support-secret, registered sensitive. The outer span and the tool call carry no row and take the same name,
// so every span of the call is sensitive, not the model call's alone.
func TestSensitiveFunctionID(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "op", "add", "support-secret", "--group", "support", "--model", "small-1", "--sensitive")
	refresh(t, srv)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	outer := toolSpan(0, -1, "ai.telemetry.functionId", "Support Secret", "ai.prompt", "a secret prompt")
	call := toolSpan(1, 0, "ai.telemetry.functionId", "Support Secret", "ai.model.id", "small-1", "ai.model.provider", "openai.chat")
	call.Attributes = append(call.Attributes, intAttr("ai.usage.inputTokens", 10), intAttr("ai.usage.outputTokens", 2))
	tool := toolSpan(2, 0, "ai.telemetry.functionId", "Support Secret", "ai.toolCall.name", "lookup")
	outer.Name, call.Name, tool.Name = "ai.generateText", "ai.generateText.doGenerate", "ai.toolCall"
	if out := ingest(in, srv, export(t, tool, call, outer), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	rows := otelRows(t, srv)
	if len(rows) != 1 || rows[0].Operation != "support-secret" || !rows[0].Sensitive {
		t.Fatalf("rows: %+v", rows)
	}
	spans := traceSpans(t, srv, testTrace)
	if len(spans) != 3 {
		t.Fatalf("%d spans, want 3", len(spans))
	}
	for _, s := range spans {
		if !s.Sensitive || len(s.Attributes) != 0 {
			t.Errorf("span %s (%s): sensitive %v, attributes %v", s.SpanID, s.Name, s.Sensitive, s.Attributes)
		}
	}
}

// Fail closed as the rows do (security rule): when the registry cannot be read any operation may be sensitive, so
// every row is sensitive and so is every span of the request, a span with no row and no parent too.
func TestSensitiveUnreadableRegistry(t *testing.T) {
	srv := slice(t)
	in := otlp.New(srv.Store, brokenRegistry{}, srv.Parts.Capturer, &fixedClock{t: spanStart.Add(10 * time.Minute)},
		slog.New(slog.DiscardHandler), otlp.Options{})
	root, chat, other := toolSpan(0, -1, "app.note", "a"), chatSpan(1), toolSpan(2, -1, "app.note", "b")
	chat.ParentSpanId = root.SpanId
	if out := ingest(in, srv, export(t, root, chat, other), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	if rows := otelRows(t, srv); len(rows) != 1 || !rows[0].Sensitive {
		t.Fatalf("rows: %+v", rows)
	}
	spans := traceSpans(t, srv, testTrace)
	if len(spans) != 3 {
		t.Fatalf("%d spans, want 3", len(spans))
	}
	for _, s := range spans {
		if !s.Sensitive || len(s.Attributes) != 0 {
			t.Errorf("span %s (%s): sensitive %v, attributes %v", s.SpanID, s.Name, s.Sensitive, s.Attributes)
		}
	}
}

// postWide posts wide-trace.json with max_spans_per_trace 5.
func postWide(t *testing.T) (*servertest.Server, *otlp.Ingester, *fixedClock) {
	t.Helper()
	srv := slice(t)
	patchSettings(t, srv, `{"observability":{"traces":{"max_spans_per_trace":5}}}`)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, traceFile(t, "wide-trace.json"), true); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	return srv, in, clk
}

// Acceptance step 17: with max_spans_per_trace 5, the 8 spans of wide-trace.json store the first 5; posted again,
// all 8 count span_dropped_limit, as the stored count is already 5.
func TestWideTraceLimit(t *testing.T) {
	srv, in, clk := postWide(t)
	names := func() string {
		var out []string
		for _, s := range traceSpans(t, srv, wideTrace) {
			out = append(out, s.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(); got != "wide-root step-1 step-2 step-3 step-4" {
		t.Fatalf("stored %s", got)
	}
	if got, want := spanCounts(t, srv, clk.Now()), map[string]int64{"span_stored": 5, "span_dropped_limit": 3}; !maps.Equal(got, want) {
		t.Fatalf("counts %v, want %v", got, want)
	}
	if out := ingest(in, srv, traceFile(t, "wide-trace.json"), true); out.Status != http.StatusOK {
		t.Fatalf("again: %+v", out)
	}
	if got := names(); got != "wide-root step-1 step-2 step-3 step-4" {
		t.Fatalf("again, stored %s", got)
	}
	if got, want := spanCounts(t, srv, clk.Now()), map[string]int64{"span_stored": 5, "span_dropped_limit": 11}; !maps.Equal(got, want) {
		t.Fatalf("again, counts %v, want %v", got, want)
	}
}

// Acceptance step 18: with sample 0, sampled.json writes its model-call row and stores no span.
func TestSampledTrace(t *testing.T) {
	srv := slice(t)
	patchSettings(t, srv, `{"observability":{"traces":{"sample":0}}}`)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, traceFile(t, "sampled.json"), true); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	rows := otelRows(t, srv)
	if len(rows) != 1 || rows[0].Source != core.SourceOTel || rows[0].TraceID != sampledTrace || rows[0].Usage.InputTokens != 10 {
		t.Fatalf("rows: %+v", rows)
	}
	if n := len(traceSpans(t, srv, sampledTrace)); n != 0 {
		t.Fatalf("%d spans stored", n)
	}
	if got, want := spanCounts(t, srv, clk.Now()), map[string]int64{"span_dropped_sampled": 2}; !maps.Equal(got, want) {
		t.Fatalf("counts %v, want %v", got, want)
	}
}

// Acceptance step 19 (the window): late-span.json joins agent-run.json's trace when its times are now; 100 days
// old, two hours ahead, or two days old with keep_days 1, it is dropped and counted span_dropped_time. The fixtures
// start at spanStart, so the test moves the clock instead of the spans.
func TestTimeWindow(t *testing.T) {
	srv := gatewaySlice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, agentRun(t), true); out.Status != http.StatusOK {
		t.Fatalf("agent-run: %+v", out)
	}
	late := traceFile(t, "late-span.json")
	for _, c := range []struct {
		name  string
		now   time.Time
		patch string
	}{
		{"100 days back", spanStart.Add(100 * 24 * time.Hour), ""},
		{"two hours ahead", spanStart.Add(-2 * time.Hour), ""},
		{"two days back, keep_days 1", spanStart.Add(2 * 24 * time.Hour), `{"observability":{"traces":{"keep_days":1}}}`},
	} {
		if c.patch != "" {
			patchSettings(t, srv, c.patch)
		}
		clk.set(c.now)
		if out := ingest(in, srv, late, true); out.Status != http.StatusOK {
			t.Fatalf("%s: %+v", c.name, out)
		}
		if n := len(traceSpans(t, srv, agentTrace)); n != 6 {
			t.Fatalf("%s: %d spans, want 6", c.name, n)
		}
		if got, want := spanCounts(t, srv, c.now), map[string]int64{"span_dropped_time": 1}; !maps.Equal(got, want) {
			t.Fatalf("%s: counts %v, want %v", c.name, got, want)
		}
	}
	clk.set(spanStart.Add(10 * time.Minute)) // now, still with keep_days 1
	if out := ingest(in, srv, late, true); out.Status != http.StatusOK {
		t.Fatalf("now: %+v", out)
	}
	spans := traceSpans(t, srv, agentTrace)
	if len(spans) != 7 || !slices.ContainsFunc(spans, func(s core.SpanRecord) bool {
		return s.SpanID == "00f067aa0ba90206" && s.ParentSpanID == "b7ad6b7169203331" && s.Name == "execute_tool notify"
	}) {
		t.Fatalf("now: %d spans: %+v", len(spans), spans)
	}
	// score_imported: agent-run.json's root span carries a gen_ai.evaluation.result event (task 50).
	if got, want := spanCounts(t, srv, clk.Now()), map[string]int64{"span_stored": 7, "score_imported": 1}; !maps.Equal(got, want) {
		t.Fatalf("now: counts %v, want %v", got, want)
	}
}

// inTrace moves a test span to the trace of 16 bytes b.
func inTrace(sp *tracepb.Span, b byte) *tracepb.Span {
	sp.TraceId = bytes.Repeat([]byte{b}, 16)
	return sp
}

// Money rule: a model-call span dropped by the limit, by the window and by sampling still has its row written.
func TestDroppedKeepsRows(t *testing.T) {
	srv := slice(t)
	patchSettings(t, srv, `{"observability":{"traces":{"max_spans_per_trace":1}}}`)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	for _, c := range []struct {
		name    string
		now     time.Time
		patch   string
		spans   []*tracepb.Span
		outcome string
	}{
		{"limit", spanStart.Add(10 * time.Minute), "", []*tracepb.Span{inTrace(chatSpan(0), 0x61), inTrace(chatSpan(1), 0x61)}, core.OutcomeSpanDroppedLimit},
		{"window", spanStart.Add(100 * 24 * time.Hour), "", []*tracepb.Span{inTrace(chatSpan(2), 0x62)}, core.OutcomeSpanDroppedTime},
		{"sampling", spanStart.Add(10 * time.Minute), `{"observability":{"traces":{"sample":0}}}`, []*tracepb.Span{inTrace(chatSpan(3), 0x63)}, core.OutcomeSpanDroppedSampled},
	} {
		if c.patch != "" {
			patchSettings(t, srv, c.patch)
		}
		clk.set(c.now)
		before, dropped := len(otelRows(t, srv)), spanCounts(t, srv, c.now)[c.outcome]
		if out := ingest(in, srv, export(t, c.spans...), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
			t.Fatalf("%s: %+v", c.name, out)
		}
		if n := len(otelRows(t, srv)); n != before+len(c.spans) {
			t.Errorf("%s: %d rows, want %d", c.name, n, before+len(c.spans))
		}
		if n := spanCounts(t, srv, c.now)[c.outcome] - dropped; n != 1 {
			t.Errorf("%s: %d spans counted %s, want 1", c.name, n, c.outcome)
		}
	}
	if n := len(traceSpans(t, srv, strings.Repeat("61", 16))); n != 1 {
		t.Errorf("limit: %d spans stored, want 1", n)
	}
	for _, trace := range []string{strings.Repeat("62", 16), strings.Repeat("63", 16)} {
		if n := len(traceSpans(t, srv, trace)); n != 0 {
			t.Errorf("trace %s: %d spans stored", trace, n)
		}
	}
}

// countingStore counts the span rules' reads and fails SensitiveSpans while failSensitive is set.
type countingStore struct {
	core.Store
	sensitive, counts atomic.Int32
	failSensitive     bool
}

func (s *countingStore) SensitiveSpans(ctx context.Context, project string, keys [][2]string) (map[[2]string]bool, error) {
	s.sensitive.Add(1)
	if s.failSensitive {
		return nil, errors.New("the database is down")
	}
	return s.Store.SensitiveSpans(ctx, project, keys)
}

func (s *countingStore) SpanCounts(ctx context.Context, project string, ids []string) (map[string]int, error) {
	s.counts.Add(1)
	return s.Store.SpanCounts(ctx, project, ids)
}

// A child that arrives after its sensitive parent was stored is stored sensitive, with one SensitiveSpans read
// for its request; a child of a stored plain span is not.
func TestSensitiveStoredParent(t *testing.T) {
	srv := slice(t)
	st := &countingStore{Store: srv.Store}
	in, _ := newIngester(srv, st, otlp.Options{})
	root, plain := toolSpan(0, -1, "bobr.sensitive", "true"), toolSpan(4, -1)
	if out := ingest(in, srv, export(t, root, plain), false); out.Status != http.StatusOK {
		t.Fatalf("roots: %+v", out)
	}
	if st.sensitive.Load() != 0 || st.counts.Load() != 1 {
		t.Fatalf("roots: %d SensitiveSpans and %d SpanCounts reads, want 0 and 1", st.sensitive.Load(), st.counts.Load())
	}
	child, grandchild, sibling := toolSpan(1, 0, "app.note", "a"), toolSpan(2, 1, "app.note", "b"), toolSpan(3, 0)
	other := toolSpan(5, 4, "app.note", "c")
	if out := ingest(in, srv, export(t, grandchild, child, sibling, other), false); out.Status != http.StatusOK {
		t.Fatalf("children: %+v", out)
	}
	if st.sensitive.Load() != 1 || st.counts.Load() != 2 {
		t.Fatalf("children: %d SensitiveSpans and %d SpanCounts reads in all, want 1 and 2", st.sensitive.Load(), st.counts.Load())
	}
	got := map[string]bool{}
	for _, s := range traceSpans(t, srv, testTrace) {
		got[s.SpanID] = s.Sensitive
		if s.Sensitive && len(s.Attributes) != 0 {
			t.Errorf("span %s is sensitive and keeps %v", s.SpanID, s.Attributes)
		}
	}
	want := map[string]bool{"0000000000000001": true, "0000000000000002": true, "0000000000000003": true,
		"0000000000000004": true, "0000000000000005": false, "0000000000000006": false}
	if !maps.Equal(got, want) {
		t.Fatalf("sensitive %v, want %v", got, want)
	}
}

// Security rule (fail closed): when the stored parents cannot be read, the request answers 503 and writes no row
// and no span.
func TestSensitiveStoreError(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, &countingStore{Store: srv.Store, failSensitive: true}, otlp.Options{})
	chat := chatSpan(1)
	chat.ParentSpanId = chatSpan(0).SpanId // stored, perhaps sensitive: it is not in the request
	out := ingest(in, srv, export(t, chat), false)
	if out.Status != http.StatusServiceUnavailable || out.Message != "the database did not take the spans in time; retry" {
		t.Fatalf("post: %+v", out)
	}
	if rows, spans := len(otelRows(t, srv)), len(traceSpans(t, srv, testTrace)); rows != 0 || spans != 0 {
		t.Fatalf("%d rows and %d spans written", rows, spans)
	}
	if got := stats(t, srv, clk.Now()); len(got) != 0 {
		t.Fatalf("counts %v", got)
	}
}
