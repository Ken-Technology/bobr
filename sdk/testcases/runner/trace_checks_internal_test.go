// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

const (
	checkTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	checkRoot  = "00f067aa0ba902b7"
	checkChild = "b7ad6b7169203331"
)

// shortTraceWait makes expect_trace and expect_otlp give up after d for the rest of the test.
func shortTraceWait(t *testing.T, d time.Duration) {
	old := traceWait
	traceWait = d
	t.Cleanup(func() { traceWait = old })
}

func mustHex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestExpectOTLPDecodesBothEncodings proves expect_otlp reads a gzipped protobuf export and an OTLP JSON export, keeps
// only the spans of its trace, writes every attribute value as a string, and names a span holding an absent attribute
// by its id and the attribute's name, never the value.
func TestExpectOTLPDecodesBothEncodings(t *testing.T) {
	shortTraceWait(t, 300*time.Millisecond)
	str := func(s string) *commonpb.AnyValue {
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
	}
	root := &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{{
		Spans: []*tracepb.Span{{TraceId: mustHex(t, checkTrace), SpanId: mustHex(t, checkRoot), Name: "support-bot",
			Attributes: []*commonpb.KeyValue{
				{Key: "bobr.span.type", Value: str("agent")},
				{Key: "bobr.sensitive", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
				{Key: "n", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 3}}},
				{Key: "x", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 0.82}}},
				{Key: "bobr.tags", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{
					Values: []*commonpb.AnyValue{str("a"), str("b")}}}}},
			}}},
	}}}}}
	pb, err := proto.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(pb)
	_ = zw.Close()
	child := fmt.Sprintf(`{"resourceSpans": [{"scopeSpans": [{"spans": [
		{"traceId": %q, "spanId": %q, "parentSpanId": %q, "name": "execute_tool lookup_order",
		 "attributes": [{"key": "gen_ai.tool.name", "value": {"stringValue": "lookup_order"}},
		                {"key": "bobr.input", "value": {"stringValue": "secret 7731"}}]},
		{"traceId": "0af7651916cd43dd8448eb211c80319c", "spanId": %q, "name": "other trace"}]}]}]}`,
		checkTrace, checkChild, checkRoot, checkChild)
	r := &caseRun{t: t, gw: &Gateway{otlp: []OTLPBody{
		{ContentType: "application/x-protobuf", ContentEncoding: "gzip", Body: gz.Bytes()},
		{ContentType: "application/json", Body: []byte(child)},
	}}}

	ok := &OTLPExpect{TraceID: checkTrace, Spans: 2, Match: []map[string]any{
		{"span_id": checkRoot, "parent_span_id": "", "name": "support-bot", "attributes": map[string]any{
			"bobr.span.type": "agent", "bobr.sensitive": "true", "n": "3", "x": "0.82", "bobr.tags": `["a","b"]`}},
		{"span_id": checkChild, "parent_span_id": checkRoot, "attributes": map[string]any{"gen_ai.tool.name": "lookup_order"}},
	}}
	if out := r.expectOTLP(ok); len(out) > 0 {
		t.Fatalf("expect_otlp: %v", out)
	}

	out := r.expectOTLP(&OTLPExpect{TraceID: checkTrace, Spans: 3, Absent: []string{"bobr.input", "bobr.output"},
		Match: []map[string]any{{"name": "missing"}}})
	text := strings.Join(out, "\n")
	for _, want := range []string{
		"the exporter sent 2 spans of trace " + checkTrace + ", want 3",
		`match[0] matches no span: {"name":"missing"}`,
		"span " + checkChild + " (execute_tool lookup_order) holds bobr.input, which must be absent",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("expect_otlp problems lack %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "7731") {
		t.Errorf("expect_otlp problems show an attribute's value:\n%s", text)
	}
	if strings.Contains(text, "bobr.output") {
		t.Errorf("expect_otlp named an attribute no span holds:\n%s", text)
	}
}

// TestGatewayKeepsOTLPBodiesUpTo8MiB proves the gateway keeps an OTLP export of at most 8 MiB and passes every byte
// of a larger one on to bobr without keeping it, and keeps no body of another route.
func TestGatewayKeepsOTLPBodiesUpTo8MiB(t *testing.T) {
	var mu sync.Mutex
	var got []int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, len(b))
		mu.Unlock()
	}))
	defer target.Close()
	g := StartGateway(t, target.URL)
	for _, p := range []struct {
		path string
		size int
	}{{"/otlp/v1/traces", maxOTLPBody}, {"/otlp/v1/traces", maxOTLPBody + 1}, {"/v1/ledger/calls", 10}} {
		resp, err := http.Post(g.URL()+p.path, "application/x-protobuf", bytes.NewReader(make([]byte, p.size)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if want := []int{maxOTLPBody, maxOTLPBody + 1, 10}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("bobr received bodies of %v bytes, want %v", got, want)
	}
	kept := g.OTLPBodies()
	if len(kept) != 1 || len(kept[0].Body) != maxOTLPBody || kept[0].ContentType != "application/x-protobuf" {
		t.Fatalf("the gateway kept %d bodies, want one of 8 MiB", len(kept))
	}
	if n := len(g.Seen()); n != 3 {
		t.Errorf("the gateway recorded %d requests, want 3", n)
	}
}

// TestExpectTracePolls proves expect_trace waits for spans that reach bobr after the check starts, and that a
// pattern no stored span matches is a problem once the wait is over.
func TestExpectTracePolls(t *testing.T) {
	if traceWait != 10*time.Second {
		t.Fatalf("traceWait = %v, want 10s: the limit expect_trace and expect_otlp poll for", traceWait)
	}
	srv := servertest.Start(t)
	r := &caseRun{t: t, srv: srv}
	now := time.Now().UnixNano()
	body := fmt.Sprintf(`{"resourceSpans": [{"scopeSpans": [{"spans": [{"traceId": %q, "spanId": %q, "name": "support-bot",
		"kind": 1, "startTimeUnixNano": "%d", "endTimeUnixNano": "%d",
		"attributes": [{"key": "bobr.span.type", "value": {"stringValue": "agent"}},
		               {"key": "bobr.session", "value": {"stringValue": "sess-1"}}]}]}]}]}`, checkTrace, checkRoot, now, now+1e6)
	posted := make(chan string, 1)
	go func() {
		time.Sleep(300 * time.Millisecond)
		req, _ := http.NewRequest("POST", srv.URL+"/otlp/v1/traces", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			posted <- err.Error()
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		posted <- fmt.Sprintf("%d %s", resp.StatusCode, b)
	}()
	out := r.expectTrace(&TraceExpect{TraceID: checkTrace, Spans: 1,
		Match: []map[string]any{{"span_id": checkRoot, "type": "agent", "session_id": "sess-1"}}})
	if p := <-posted; !strings.HasPrefix(p, "200 ") {
		t.Fatalf("POST /otlp/v1/traces: %s", p)
	}
	if len(out) > 0 {
		t.Fatalf("expect_trace: %v", out)
	}

	shortTraceWait(t, 500*time.Millisecond)
	start := time.Now()
	out = r.expectTrace(&TraceExpect{TraceID: checkTrace, Spans: 1, Match: []map[string]any{{"type": "tool"}}})
	if len(out) == 0 || !strings.HasPrefix(out[0], `match[0] matches no span: {"type":"tool"}`) {
		t.Fatalf("expect_trace with a pattern no span matches = %v", out)
	}
	if waited := time.Since(start); waited < 500*time.Millisecond {
		t.Errorf("expect_trace gave up after %v, before its wait of 500ms", waited)
	}
}
