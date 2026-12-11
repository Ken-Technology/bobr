// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

var t0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

const (
	testTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	testParent = "00f067aa0ba902b7"
	testCall   = "0195f0a8-7c3e-7000-8000-000000000001"
)

// okEnd is a streamed call with one ok row on vendor fake-a.
func okEnd() core.CallEnd {
	temp := 0.2
	return core.CallEnd{
		CallID: testCall, Project: "demo",
		Trace:     core.TraceContext{TraceID: testTrace, ParentID: testParent, Sampled: true},
		Resolved:  &core.Resolved{Settings: core.Settings{MaxTokens: 100, Temperature: &temp}},
		StartedAt: t0, EndedAt: t0.Add(500 * time.Millisecond), FirstChunkAt: t0.Add(250 * time.Millisecond),
		Rows: []core.CallRow{okRow(testCall, 1)}, MaxTokens: map[string]int{testCall: 100},
	}
}

func okRow(id string, attempt int) core.CallRow {
	return core.CallRow{
		ID: id, CallID: testCall, Attempt: attempt, Project: "demo", StartedAt: t0.Add(10 * time.Millisecond),
		Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
		Vendor: "fake-a", VendorModel: "model-a1", Status: "ok", FinishReason: "stop", Stream: true,
		Usage: core.Usage{InputTokens: 10, CacheReadTokens: 30, CacheWriteTokens: 5, CacheWriteLongTokens: 5,
			OutputTokens: 7, ReasoningTokens: 3},
		CostUSD: 0.0021, CostSource: core.CostPriceTable, LatencyMS: 400, TTFTMS: 200, CacheStatus: core.CacheOff,
		Source: core.SourceGateway, HasCapture: true, SessionID: "sess-1",
	}
}

var testVendors = map[string]core.VendorSpec{
	"fake-a": {Adapter: "openai", BaseURL: "https://api.example.com/v1", OTelProvider: "example_ai"},
	"fake-b": {Adapter: "anthropic", BaseURL: "http://anthropic.example.com:8080"},
}

// attrsOf decodes a span's attributes as oteltest does.
func attrsOf(s *tracepb.Span) map[string]any {
	m := map[string]any{}
	for _, kv := range s.GetAttributes() {
		switch v := kv.GetValue().GetValue().(type) {
		case *commonpb.AnyValue_StringValue:
			m[kv.Key] = v.StringValue
		case *commonpb.AnyValue_BoolValue:
			m[kv.Key] = v.BoolValue
		case *commonpb.AnyValue_IntValue:
			m[kv.Key] = v.IntValue
		case *commonpb.AnyValue_DoubleValue:
			m[kv.Key] = v.DoubleValue
		case *commonpb.AnyValue_ArrayValue:
			var out []string
			for _, e := range v.ArrayValue.GetValues() {
				out = append(out, e.GetStringValue())
			}
			m[kv.Key] = strings.Join(out, ",")
		}
	}
	return m
}

func wantAttrs(t *testing.T, what string, got map[string]any, want map[string]any) {
	t.Helper()
	for k, w := range want {
		if g, ok := got[k]; w == nil && ok {
			t.Errorf("%s: %s = %v, want none", what, k, g)
		} else if w != nil && g != w {
			t.Errorf("%s: %s = %v (%T), want %v (%T)", what, k, g, g, w, w)
		}
	}
}

func noUsage(t *testing.T, what string, a map[string]any) {
	t.Helper()
	for k := range a {
		if strings.HasPrefix(k, "gen_ai.usage.") {
			t.Errorf("%s has %s", what, k)
		}
	}
}

func TestBuildSpansCall(t *testing.T) {
	spans := BuildSpans(okEnd(), SpanInput{Vendors: testVendors})
	if len(spans) != 2 {
		t.Fatalf("%d spans, want 2", len(spans))
	}
	call, att := spans[0], spans[1]
	if call.Kind != tracepb.Span_SPAN_KIND_SERVER || call.Name != "bobr support.reply" ||
		string(call.ParentSpanId) != "\x00\xf0\x67\xaa\x0b\xa9\x02\xb7" || call.Status.GetCode() != tracepb.Status_STATUS_CODE_OK {
		t.Fatalf("call span %v %q parent %x status %v", call.Kind, call.Name, call.ParentSpanId, call.Status)
	}
	if call.StartTimeUnixNano != uint64(t0.UnixNano()) || call.EndTimeUnixNano != uint64(t0.Add(500*time.Millisecond).UnixNano()) {
		t.Errorf("call span times %d %d", call.StartTimeUnixNano, call.EndTimeUnixNano)
	}
	ca := attrsOf(call)
	wantAttrs(t, "call span", ca, map[string]any{
		"bobr.call_id": testCall, "bobr.project": "demo", "bobr.operation": "support.reply", "bobr.group": "support",
		"bobr.variant": "default", "bobr.model": "small-1", "bobr.attempts": int64(1), "bobr.cost.usd": 0.0021,
		"bobr.stream": true, "bobr.session": "sess-1", "gen_ai.response.time_to_first_chunk": 0.25,
		"bobr.overhead_ms": int64(100), // 10 ms before the attempt, 90 ms after it ended at 410
		"bobr.fell_back":   nil, "bobr.variant_forced": nil, "bobr.tenant": nil, "error.type": nil,
	})
	noUsage(t, "the call span", ca)

	if att.Kind != tracepb.Span_SPAN_KIND_CLIENT || !bytes.Equal(att.ParentSpanId, call.SpanId) || att.Name != "chat model-a1" ||
		att.Status.GetCode() != tracepb.Status_STATUS_CODE_OK || !bytes.Equal(att.TraceId, call.TraceId) {
		t.Fatalf("attempt span %v %q parent %x status %v", att.Kind, att.Name, att.ParentSpanId, att.Status)
	}
	if att.EndTimeUnixNano-att.StartTimeUnixNano != uint64(400*time.Millisecond) {
		t.Errorf("attempt span lasts %d ns, want 400 ms", att.EndTimeUnixNano-att.StartTimeUnixNano)
	}
	wantAttrs(t, "attempt span", attrsOf(att), map[string]any{
		"gen_ai.operation.name": "chat", "gen_ai.provider.name": "example_ai", "gen_ai.request.model": "model-a1",
		"gen_ai.request.max_tokens": int64(100), "gen_ai.request.temperature": 0.2, "gen_ai.response.finish_reasons": "stop",
		"gen_ai.conversation.id": "sess-1", "server.address": "api.example.com", "server.port": int64(443),
		"gen_ai.usage.input_tokens": int64(50), "gen_ai.usage.cache_read.input_tokens": int64(30),
		"gen_ai.usage.cache_write.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(10),
		"gen_ai.usage.reasoning.output_tokens": int64(3), "gen_ai.usage.cost": 0.0021,
		"bobr.call_id": testCall, "bobr.row_id": testCall, "bobr.attempt": int64(1), "bobr.tier": int64(0),
		"bobr.vendor": "fake-a", "bobr.ttft_ms": int64(200), "bobr.cost.usd": 0.0021, "bobr.cost.source": "price_table",
		"bobr.cache.status": "off", "bobr.attempt.sent": true, "bobr.http_status": nil, "error.type": nil,
		"gen_ai.input.messages_ref": nil,
	})

	// Without otel_provider, the provider is the adapter; a vendor gone from the snapshot is its name.
	end := okEnd()
	end.Rows[0].Vendor = "fake-b"
	if a := attrsOf(BuildSpans(end, SpanInput{Vendors: testVendors})[1]); a["gen_ai.provider.name"] != "anthropic" ||
		a["server.address"] != "anthropic.example.com" || a["server.port"] != int64(8080) {
		t.Errorf("fake-b: provider %v, server %v:%v", a["gen_ai.provider.name"], a["server.address"], a["server.port"])
	}
	if a := attrsOf(BuildSpans(okEnd(), SpanInput{})[1]); a["gen_ai.provider.name"] != "fake-a" || a["server.address"] != nil {
		t.Errorf("no vendors: provider %v, server %v", a["gen_ai.provider.name"], a["server.address"])
	}

	// No rows, or a trace id that is not 32 hex, builds nothing.
	end = okEnd()
	end.Rows = nil
	if BuildSpans(end, SpanInput{}) != nil {
		t.Error("a call with no rows built spans")
	}
	end = okEnd()
	end.Trace.TraceID = "not-hex"
	if BuildSpans(end, SpanInput{}) != nil {
		t.Error("a call with a bad trace id built spans")
	}
}

func TestBuildSpansIDs(t *testing.T) {
	sum := func(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:8] }
	spans := BuildSpans(okEnd(), SpanInput{Vendors: testVendors})
	if !bytes.Equal(spans[0].SpanId, sum("call:"+testCall+":1")) || !bytes.Equal(spans[0].SpanId, CallSpanID(testCall, 1)) {
		t.Errorf("call span id %x", spans[0].SpanId)
	}
	if !bytes.Equal(spans[1].SpanId, sum("attempt:"+testCall)) || !bytes.Equal(spans[1].SpanId, AttemptSpanID(testCall)) {
		t.Errorf("attempt span id %x", spans[1].SpanId)
	}

	// A later run of the same call (the batch lane) is its own call span in the same trace.
	later := okEnd()
	later.Rows[0] = okRow("0195f0a8-7c3e-7000-8000-000000000009", 3)
	if s := BuildSpans(later, SpanInput{}); bytes.Equal(s[0].SpanId, spans[0].SpanId) || !bytes.Equal(s[0].TraceId, spans[0].TraceId) {
		t.Errorf("attempt 3: call span id %x, trace %x", s[0].SpanId, s[0].TraceId)
	}

	// The same call builds the same bytes.
	enc := func() []byte {
		b, err := proto.Marshal(&tracepb.ScopeSpans{Spans: BuildSpans(okEnd(), SpanInput{Vendors: testVendors})})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal(enc(), enc()) {
		t.Error("two builds of one call differ")
	}
}

func TestBuildSpansFallback(t *testing.T) {
	end := okEnd()
	failed := okRow(testCall, 1)
	failed.Status, failed.ErrorKind, failed.ErrorMessage, failed.HTTPStatus = "error", core.ErrRateLimit, "slow down", 429
	failed.Usage, failed.CostUSD, failed.FinishReason, failed.HasCapture = core.Usage{}, 0, "", false
	ok := okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)
	ok.Vendor, ok.Tier, ok.FellBack = "fake-b", 1, true
	end.Rows = []core.CallRow{failed, ok}

	spans := BuildSpans(end, SpanInput{Vendors: testVendors})
	if len(spans) != 3 {
		t.Fatalf("%d spans, want 3", len(spans))
	}
	if spans[0].Status.GetCode() != tracepb.Status_STATUS_CODE_OK {
		t.Errorf("call span status %v", spans[0].Status)
	}
	wantAttrs(t, "call span", attrsOf(spans[0]), map[string]any{"bobr.fell_back": true, "bobr.attempts": int64(2), "bobr.cost.usd": 0.0021})
	first := spans[1]
	if first.Status.GetCode() != tracepb.Status_STATUS_CODE_ERROR || first.Status.GetMessage() != "slow down" {
		t.Errorf("first attempt status %v", first.Status)
	}
	fa := attrsOf(first)
	wantAttrs(t, "first attempt", fa, map[string]any{"error.type": "rate_limit", "bobr.http_status": int64(429),
		"bobr.attempt.sent": true, "bobr.tier": int64(0)})
	noUsage(t, "the failed attempt", fa)
	wantAttrs(t, "second attempt", attrsOf(spans[2]), map[string]any{"gen_ai.provider.name": "anthropic",
		"bobr.tier": int64(1), "bobr.attempt": int64(2), "error.type": nil})

	// An error with no kind is _OTHER.
	end.Rows[0].ErrorKind = ""
	if a := attrsOf(BuildSpans(end, SpanInput{})[1]); a["error.type"] != "_OTHER" {
		t.Errorf("error.type %v, want _OTHER", a["error.type"])
	}
}

func TestBuildSpansInternal(t *testing.T) {
	// A refused call with no operation: one INTERNAL span under a call span named bobr call.
	refused := core.CallEnd{CallID: testCall, Project: "demo", Trace: core.TraceContext{TraceID: testTrace},
		StartedAt: t0, EndedAt: t0.Add(time.Millisecond),
		Rows: []core.CallRow{{ID: testCall, CallID: testCall, Attempt: 1, StartedAt: t0, Status: "refused",
			ErrorKind: core.ErrBadRequest, Source: core.SourceGateway}}}
	spans := BuildSpans(refused, SpanInput{})
	if spans[0].Name != "bobr call" || spans[0].ParentSpanId != nil || spans[0].Status.GetCode() != tracepb.Status_STATUS_CODE_ERROR {
		t.Errorf("call span %q parent %x status %v", spans[0].Name, spans[0].ParentSpanId, spans[0].Status)
	}
	if a := attrsOf(spans[0]); a["error.type"] != "bad_request" || a["bobr.overhead_ms"] != nil {
		t.Errorf("refused call span attrs %v", a)
	}
	if s := spans[1]; s.Kind != tracepb.Span_SPAN_KIND_INTERNAL || s.Name != "chat" || attrsOf(s)["bobr.attempt.sent"] != nil {
		t.Errorf("refused attempt %v %q %v", s.Kind, s.Name, attrsOf(s))
	}

	// A budget refusal with no HTTP status is INTERNAL, then a sent attempt; the overhead counts only the sent one.
	end := okEnd()
	budget := okRow(testCall, 1)
	budget.Status, budget.ErrorKind, budget.LatencyMS, budget.Usage, budget.CostUSD = "error", core.ErrBudget, 0, core.Usage{}, 0
	budget.StartedAt = t0.Add(time.Millisecond)
	sentRow := okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)
	sentRow.StartedAt, sentRow.LatencyMS = t0.Add(30*time.Millisecond), 300
	end.Rows = []core.CallRow{budget, sentRow}
	spans = BuildSpans(end, SpanInput{})
	if spans[1].Kind != tracepb.Span_SPAN_KIND_INTERNAL || attrsOf(spans[1])["bobr.attempt.sent"] != nil {
		t.Errorf("budget attempt %v %v", spans[1].Kind, attrsOf(spans[1]))
	}
	if spans[2].Kind != tracepb.Span_SPAN_KIND_CLIENT {
		t.Errorf("sent attempt %v", spans[2].Kind)
	}
	// circuit_open, limited, budget and privacy are INTERNAL only with no HTTP status: with one, the vendor
	// was asked, so the span is CLIENT and carries bobr.attempt.sent.
	for _, kind := range []core.ErrorKind{core.ErrCircuitOpen, core.ErrLimited, core.ErrBudget, core.ErrPrivacy} {
		for _, code := range []int{0, 429} {
			r := okRow(testCall, 1)
			r.Status, r.ErrorKind, r.HTTPStatus = "error", kind, code
			e := okEnd()
			e.Rows = []core.CallRow{r}
			s := BuildSpans(e, SpanInput{})[1]
			wantKind, wantSent := tracepb.Span_SPAN_KIND_INTERNAL, any(nil)
			if code != 0 {
				wantKind, wantSent = tracepb.Span_SPAN_KIND_CLIENT, true
			}
			if s.Kind != wantKind || attrsOf(s)["bobr.attempt.sent"] != wantSent {
				t.Errorf("%s with http_status %d: kind %v, bobr.attempt.sent %v", kind, code, s.Kind, attrsOf(s)["bobr.attempt.sent"])
			}
		}
	}
	// 30 ms before the sent attempt, 500 - 330 = 170 ms after it.
	if got := attrsOf(spans[0])["bobr.overhead_ms"]; got != int64(200) {
		t.Errorf("overhead %v, want 200", got)
	}
	// No attempt was sent, or the call has no Resolved (replay): no overhead.
	end.Rows = []core.CallRow{budget}
	if got := attrsOf(BuildSpans(end, SpanInput{})[0])["bobr.overhead_ms"]; got != nil {
		t.Errorf("overhead with no sent attempt: %v", got)
	}
	end = okEnd()
	end.Resolved = nil
	if got := attrsOf(BuildSpans(end, SpanInput{})[0])["bobr.overhead_ms"]; got != nil {
		t.Errorf("overhead with Resolved nil: %v", got)
	}
}

func TestBuildSpansInvalidUTF8(t *testing.T) {
	// A vendor or caller string that is not valid UTF-8 must not make proto.Marshal fail, which would drop
	// the whole batch: the bad bytes become U+FFFD.
	end := okEnd()
	r := &end.Rows[0]
	r.Status, r.ErrorKind, r.ErrorMessage = "error", core.ErrServer, "bad \xff answer"
	r.Operation, r.VendorModel, r.Tenant, r.FinishReason = "support.\xfereply", "model-\xff", "tenant-\xff", "stop\xff"
	spans := BuildSpans(end, SpanInput{Vendors: testVendors})
	for i, s := range spans {
		if _, err := proto.Marshal(s); err != nil {
			t.Fatalf("span %d: %v", i, err)
		}
	}
	if got := spans[1].Status.GetMessage(); got != "bad \uFFFD answer" {
		t.Errorf("status message %q", got)
	}
	if spans[0].Name != "bobr support.\uFFFDreply" || spans[1].Name != "chat model-\uFFFD" {
		t.Errorf("names %q, %q", spans[0].Name, spans[1].Name)
	}
	if got := attrsOf(spans[0])["bobr.tenant"]; got != "tenant-\uFFFD" {
		t.Errorf("bobr.tenant %q", got)
	}
	if got := attrsOf(spans[1])["gen_ai.response.finish_reasons"]; got != "stop\uFFFD" {
		t.Errorf("finish reasons %v", got)
	}
}

func TestBuildSpansSensitive(t *testing.T) {
	ref := "/admin/v1/calls/" + testCall + "/capture"
	refs := func(end core.CallEnd, refBase string) map[string]any {
		spans := BuildSpans(end, SpanInput{})
		applyContent(context.Background(), core.ContentRef, end, spans, refBase, nil)
		return attrsOf(spans[1])
	}

	// A row with a capture gets both references, a path alone without a public URL.
	if a := refs(okEnd(), ""); a["gen_ai.input.messages_ref"] != ref || a["gen_ai.output.messages_ref"] != ref {
		t.Errorf("refs %v %v, want %s", a["gen_ai.input.messages_ref"], a["gen_ai.output.messages_ref"], ref)
	}
	if a := refs(okEnd(), "https://bobr.example.com/"); a["gen_ai.input.messages_ref"] != "https://bobr.example.com"+ref {
		t.Errorf("ref with a public URL: %v", a["gen_ai.input.messages_ref"])
	}
	// The default mode writes references; none, and full with no capture to read, write nothing.
	for mode, want := range map[string]any{"": ref, core.ContentNone: nil, core.ContentFull: nil} {
		end := okEnd()
		spans := BuildSpans(end, SpanInput{})
		applyContent(context.Background(), mode, end, spans, "", nil)
		if got := attrsOf(spans[1])["gen_ai.input.messages_ref"]; got != want {
			t.Errorf("mode %q: reference %v, want %v", mode, got, want)
		}
	}

	// A sensitive row, a sensitive call, a call whose capture is off and a row with no capture get nothing.
	off := false
	cases := map[string]func(*core.CallEnd){
		"sensitive row":  func(e *core.CallEnd) { e.Rows[0].Sensitive = true },
		"sensitive call": func(e *core.CallEnd) { e.Resolved.Sensitive = true },
		"capture off":    func(e *core.CallEnd) { e.Resolved.Settings.Capture = &off },
		"no capture":     func(e *core.CallEnd) { e.Rows[0].HasCapture = false },
	}
	for name, change := range cases {
		end := okEnd()
		change(&end)
		if a := refs(end, ""); a["gen_ai.input.messages_ref"] != nil || a["gen_ai.output.messages_ref"] != nil {
			t.Errorf("%s: references %v", name, a)
		}
	}

	// A sensitive row's or call's error message is not a status message.
	for _, sensitiveCall := range []bool{false, true} {
		end := okEnd()
		end.Rows[0].Status, end.Rows[0].ErrorKind, end.Rows[0].ErrorMessage = "error", core.ErrServer, "the vendor said no"
		end.Rows[0].Sensitive = !sensitiveCall
		end.Resolved.Sensitive = sensitiveCall
		if s := BuildSpans(end, SpanInput{})[1]; s.Status.GetMessage() != "" || s.Status.GetCode() != tracepb.Status_STATUS_CODE_ERROR {
			t.Errorf("sensitive call %v: status %v", sensitiveCall, s.Status)
		}
	}
}

func TestBuildSpansNoSecret(t *testing.T) {
	const vendorKey, headerKey = "sk-test-secret-123", "otel-secret-456"
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: "http://127.0.0.1:1/v1/traces", HeadersRef: "otel-headers"}},
		map[string]string{"fake-a": vendorKey, "otel-headers": "Authorization=Bearer " + headerKey})
	ts, snap, err := e.targets("demo", false)
	if err != nil || len(ts) != 1 || ts[0].HeadersErr != nil || ts[0].Headers["Authorization"] != "Bearer "+headerKey {
		t.Fatalf("targets: %+v, %v", ts, err)
	}
	end := okEnd()
	failed := okRow(testCall, 1)
	failed.Status, failed.ErrorKind, failed.ErrorMessage = "error", core.ErrAuth, "the key was refused"
	end.Rows = []core.CallRow{failed, okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)}
	spans := e.prepare(context.Background(), "demo", ts[0].Spec, end, snap)
	if len(spans) != 3 {
		t.Fatalf("%d spans, want 3", len(spans))
	}
	var all [][]byte
	for _, s := range spans {
		b, err := proto.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b)
	}
	b, err := proto.Marshal(e.batchFor("demo", ts[0].Spec, spans))
	if err != nil {
		t.Fatal(err)
	}
	all = append(all, b)
	for i, b := range all {
		for _, secret := range []string{vendorKey, headerKey} {
			if bytes.Contains(b, []byte(secret)) {
				t.Errorf("encoding %d holds %q", i, secret)
			}
		}
	}
}

// TestAttemptSpanMaxTokens: an attempt's gen_ai.request.max_tokens is what it sent, after its route entry's cap,
// not the operation's setting; an attempt that sent none has none.
func TestAttemptSpanMaxTokens(t *testing.T) {
	end := okEnd()
	end.Resolved.Settings.MaxTokens = 9000 // the operation's, which the entry capped at 3000
	second := okRow("0198a0b4-7c3d-7e5f-9a1b-2c3d4e5f6a7c", 2)
	end.Rows = append(end.Rows, second)
	end.MaxTokens = map[string]int{testCall: 3000} // the second attempt sent none
	spans := BuildSpans(end, SpanInput{})
	if len(spans) != 3 {
		t.Fatalf("%d spans, want 3", len(spans))
	}
	wantAttrs(t, "first attempt", attrsOf(spans[1]), map[string]any{"gen_ai.request.max_tokens": int64(3000)})
	wantAttrs(t, "second attempt", attrsOf(spans[2]), map[string]any{"gen_ai.request.max_tokens": nil})

	// No operation setting: the entry's own bound, which the call sent.
	end = okEnd()
	end.Resolved.Settings.MaxTokens = 0
	end.MaxTokens = map[string]int{testCall: 2000}
	wantAttrs(t, "entry bound", attrsOf(BuildSpans(end, SpanInput{})[1]), map[string]any{"gen_ai.request.max_tokens": int64(2000)})
}
