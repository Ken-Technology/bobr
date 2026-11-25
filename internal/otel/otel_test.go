// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const (
	stepTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	stepParent = "00f067aa0ba902b7"
	chatBody   = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`
)

// exportSlice boots bobr with acceptance step 2's registry, fake-b an Anthropic-format vendor with its key.
func exportSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	return srv, fakeA
}

// flushNow sends what the exporter holds now instead of waiting for its one-second job.
func flushNow(t *testing.T, srv *servertest.Server) {
	t.Helper()
	srv.Settle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Parts.Spans.(*otel.Exporter).Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

// waitTrace returns the spans of one trace once there are n, and fails t when they do not come within 10 seconds.
func waitTrace(t *testing.T, rcv *oteltest.Receiver, traceID string, n int) []oteltest.Span {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		spans := rcv.Trace(traceID)
		if len(spans) >= n {
			time.Sleep(50 * time.Millisecond) // anything more of the trace would come with these
			return rcv.Trace(traceID)
		}
		if time.Now().After(deadline) {
			t.Fatalf("trace %s: %d spans after 10s, want %d", traceID, len(spans), n)
		}
	}
}

// split returns the call span and the attempt spans of a trace, in attempt order.
func split(t *testing.T, spans []oteltest.Span) (oteltest.Span, []oteltest.Span) {
	t.Helper()
	var call []oteltest.Span
	var attempts []oteltest.Span
	for _, s := range spans {
		if s.Kind == "SERVER" {
			call = append(call, s)
		} else {
			attempts = append(attempts, s)
		}
	}
	if len(call) != 1 {
		t.Fatalf("%d call spans in %+v", len(call), spans)
	}
	slices.SortFunc(attempts, func(a, b oteltest.Span) int {
		return int(a.Attrs["bobr.attempt"].(int64) - b.Attrs["bobr.attempt"].(int64))
	})
	for _, a := range attempts {
		if a.ParentSpanID != call[0].SpanID {
			t.Errorf("attempt span %s has parent %s, want the call span %s", a.Name, a.ParentSpanID, call[0].SpanID)
		}
	}
	return call[0], attempts
}

func hasUsage(attrs map[string]any) bool {
	for k := range attrs {
		if strings.HasPrefix(k, "gen_ai.usage.") {
			return true
		}
	}
	return false
}

// callRows reads the rows of one trace with bobr calls list --json.
func callRows(t *testing.T, srv *servertest.Server, traceID string) []core.CallRow {
	t.Helper()
	var out struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--trace", traceID, "--json")), &out); err != nil {
		t.Fatal(err)
	}
	return out.Calls
}

// TestAcceptanceExport is acceptance steps 1 to 5, against an in-process receiver.
func TestAcceptanceExport(t *testing.T) {
	srv, fakeA := exportSlice(t)
	rcv := oteltest.Start(t)

	// 1. The exporter, audited with its reason, and its test span.
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--reason", "acceptance")
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(audit.Changes, func(c core.Change) bool { return c.Kind == core.KindSettings && c.Reason == "acceptance" }) {
		t.Fatalf("no settings change with reason acceptance in %+v", audit.Changes)
	}
	var test core.ExportTest
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "otel", "test", "local", "--json")), &test); err != nil || !test.OK || test.Status != 200 {
		t.Fatalf("otel test: %+v, %v", test, err)
	}
	if s := rcv.Wait(t, 1, 10*time.Second); s[0].Name != "bobr.test" || s[0].Attrs["bobr.test"] != true || s[0].Kind != "INTERNAL" {
		t.Fatalf("test span %+v", s[0])
	}

	// 2. A call becomes a trace under the caller's span.
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody, core.HeaderOperation, "support.reply",
		"traceparent", "00-"+stepTrace+"-"+stepParent+"-01")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderTraceID) != stepTrace {
		t.Fatalf("step 2: %d trace %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderTraceID), body)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	flushNow(t, srv)
	spans := waitTrace(t, rcv, stepTrace, 2)
	if len(spans) != 2 {
		t.Fatalf("step 2: %d spans, want 2: %+v", len(spans), spans)
	}
	call, attempts := split(t, spans)
	if call.Name != "bobr support.reply" || call.ParentSpanID != stepParent || call.Status != "OK" ||
		call.Attrs["bobr.variant"] != "default" || call.Attrs["bobr.attempts"] != int64(1) || hasUsage(call.Attrs) {
		t.Errorf("step 2 call span %+v", call)
	}
	rows := callRows(t, srv, stepTrace)
	if len(rows) != 1 {
		t.Fatalf("step 2: %d rows", len(rows))
	}
	a := attempts[0]
	wantRef := "/admin/v1/calls/" + callID + "/capture"
	ref, _ := a.Attrs["gen_ai.input.messages_ref"].(string)
	if a.Kind != "CLIENT" || a.Name != "chat "+rows[0].VendorModel || a.Attrs["gen_ai.provider.name"] != "openai" ||
		a.Attrs["gen_ai.usage.input_tokens"] != int64(12) || a.Attrs["gen_ai.usage.output_tokens"] != int64(5) ||
		a.Attrs["gen_ai.usage.cost"] != rows[0].CostUSD || a.Attrs["bobr.tier"] != int64(0) || a.Attrs["bobr.attempt"] != int64(1) ||
		a.Attrs["bobr.row_id"] != callID || !strings.HasSuffix(ref, wantRef) || a.Attrs["gen_ai.input.messages"] != nil {
		t.Errorf("step 2 attempt span %+v (row %+v)", a, rows[0])
	}

	// 3. Without a caller trace, the trace id is the call id without dashes, and the call span has no parent.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", chatBody, core.HeaderOperation, "support.reply")
	trace := strings.ReplaceAll(resp.Header.Get(core.HeaderCallID), "-", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderTraceID) != trace || len(trace) != 32 {
		t.Fatalf("step 3: %d trace %q call %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderTraceID), trace, body)
	}
	flushNow(t, srv)
	if call, _ := split(t, waitTrace(t, rcv, trace, 2)); call.ParentSpanID != "" {
		t.Errorf("step 3: call span parent %q, want none", call.ParentSpanID)
	}

	// 4. Fallback: one trace, the failed attempt without usage, the costs summing to the rows'.
	fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests}) // no Retry-After: it would cool fake-a down for step 5
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", chatBody, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("step 4: %d fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderFellBack), body)
	}
	trace = resp.Header.Get(core.HeaderTraceID)
	flushNow(t, srv)
	call, attempts = split(t, waitTrace(t, rcv, trace, 3))
	if call.Attrs["bobr.fell_back"] != true || call.Attrs["bobr.attempts"] != int64(2) || call.Status != "OK" || hasUsage(call.Attrs) {
		t.Errorf("step 4 call span %+v", call)
	}
	if len(attempts) != 2 {
		t.Fatalf("step 4: %d attempt spans", len(attempts))
	}
	first, second := attempts[0], attempts[1]
	if first.Attrs["bobr.tier"] != int64(0) || first.Attrs["bobr.vendor"] != "fake-a" || first.Status != "ERROR" ||
		first.Attrs["error.type"] != "rate_limit" || hasUsage(first.Attrs) {
		t.Errorf("step 4 first attempt %+v", first)
	}
	if second.Attrs["bobr.tier"] != int64(1) || second.Attrs["bobr.vendor"] != "fake-b" || second.Status != "OK" ||
		second.Attrs["gen_ai.provider.name"] != "anthropic" {
		t.Errorf("step 4 second attempt %+v", second)
	}
	var spanCost, rowCost float64
	for _, s := range attempts {
		c, _ := s.Attrs["gen_ai.usage.cost"].(float64)
		spanCost += c
	}
	for _, r := range callRows(t, srv, trace) {
		rowCost += r.CostUSD
	}
	if spanCost != rowCost || rowCost <= 0 {
		t.Errorf("step 4: the spans' gen_ai.usage.cost sums to %v, the rows' cost_usd to %v", spanCost, rowCost)
	}

	// 5. A stream: the time to the first chunk on the call span, the ttft on the attempt span.
	fakeA.Script(fakevendor.Reply{Delay: 300 * time.Millisecond})
	resp, body = srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("step 5: %d: %s", resp.StatusCode, body)
	}
	trace = resp.Header.Get(core.HeaderTraceID)
	flushNow(t, srv)
	call, attempts = split(t, waitTrace(t, rcv, trace, 2))
	if ttfc, _ := call.Attrs["gen_ai.response.time_to_first_chunk"].(float64); ttfc < 0.3 || call.Attrs["bobr.stream"] != true {
		t.Errorf("step 5 call span: time_to_first_chunk %v, stream %v", call.Attrs["gen_ai.response.time_to_first_chunk"], call.Attrs["bobr.stream"])
	}
	if ttft, _ := attempts[0].Attrs["bobr.ttft_ms"].(int64); ttft < 300 {
		t.Errorf("step 5 attempt span: bobr.ttft_ms %v, want at least 300", attempts[0].Attrs["bobr.ttft_ms"])
	}
}

func TestOtelTestFailures(t *testing.T) {
	srv := servertest.Start(t)
	rcv := oteltest.Start(t)

	out, _, code := srv.CLI(t, "otel", "test", "nope", "--json")
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &e); err != nil || code != 5 || e.Error.Code != "not_found" ||
		e.Error.Message != `exporter "nope" does not exist` {
		t.Errorf("otel test nope: exit %d, %s", code, out)
	}

	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--reason", "test")
	rcv.Answer(http.StatusUnauthorized)
	out, _, code = srv.CLI(t, "otel", "test", "local")
	if code != 7 || !strings.HasPrefix(out, "failed 401") {
		t.Errorf("otel test against a 401: exit %d, %q", code, out)
	}

	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "reader", "--role", "read", "--json")), &key); err != nil || key.Key == "" {
		t.Fatalf("key create: %v", err)
	}
	if resp, body := srv.Do(t, "POST", "/admin/v1/otel/exporters/local/test", "", "Authorization", "Bearer "+key.Key); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a read key: %d %s, want 403", resp.StatusCode, body)
	}
}

func TestExporterSetReplaces(t *testing.T) {
	srv := servertest.Start(t)
	exporter := func() map[string]any {
		var o struct {
			Version int64 `json:"version"`
			Spec    struct {
				Observability struct {
					Exporters map[string]map[string]any `json:"exporters"`
					TraceURL  string                    `json:"trace_url"`
				} `json:"observability"`
			} `json:"spec"`
		}
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "project", "--json")), &o); err != nil {
			t.Fatal(err)
		}
		e := o.Spec.Observability.Exporters["local"]
		if e == nil {
			e = map[string]any{}
		}
		e["_version"], e["_trace_url"] = o.Version, o.Spec.Observability.TraceURL
		return e
	}

	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", "http://127.0.0.1:4318/v1/traces", "--sample", "0.5",
		"--groups", "support, ,billing", "--reason", "test")
	if e := exporter(); e["sample"] != 0.5 || len(e["groups"].([]any)) != 2 {
		t.Fatalf("first set: %v", e)
	}
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", "http://127.0.0.1:4318/v1/traces", "--reason", "test")
	e := exporter()
	if _, ok := e["sample"]; ok || e["groups"] != nil || e["endpoint"] != "http://127.0.0.1:4318/v1/traces" {
		t.Fatalf("second set left %v", e)
	}

	version := e["_version"]
	for _, bad := range [][]string{{"--protocol", "grpc"}, {"--content", "all"}, {"--sample", "2"}, {"--sample", "0"}} {
		args := append([]string{"otel", "exporter", "set", "local", "--endpoint", "http://127.0.0.1:4318/v1/traces", "--reason", "test"}, bad...)
		if _, _, code := srv.CLI(t, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", bad, code)
		}
	}
	if v := exporter()["_version"]; v != version {
		t.Errorf("a refused set wrote the settings: version %v, was %v", v, version)
	}

	srv.MustCLI(t, "otel", "trace-url", "http://x/{trace_id}", "--reason", "test")
	if got := exporter()["_trace_url"]; got != "http://x/{trace_id}" {
		t.Errorf("trace_url %v", got)
	}
	if _, errOut, code := srv.CLI(t, "otel", "trace-url", "http://x/", "--reason", "test"); code != 2 || !strings.Contains(errOut, "{trace_id}") {
		t.Errorf("trace-url without {trace_id}: exit %d, %q", code, errOut)
	}
}

func TestCallUnaffectedByDeadExporter(t *testing.T) {
	otel.ShortWaits(t) // the dead exporter's tries end within flushNow's 10 seconds
	srv, _ := exportSlice(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + l.Addr().String() + "/v1/traces"
	_ = l.Close()
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", dead, "--reason", "test")

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	flushNow(t, srv)
	if rows := callRows(t, srv, resp.Header.Get(core.HeaderTraceID)); len(rows) != 1 || rows[0].Status != "ok" {
		t.Fatalf("rows %+v", rows)
	}
}
