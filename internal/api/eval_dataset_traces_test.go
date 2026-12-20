// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// ftPath is the dataset the trace tests fill.
const ftPath = "/admin/v1/eval/datasets/from-trace"

// ftResult is addCasesFromCalls' answer with the trace funnel field.
type ftResult struct {
	fcResult
	SkippedSensitiveTraces int `json:"skipped_sensitive_traces"`
}

// ftCall makes a gateway call on op inside trace traceID, asking question n, and answers its call id.
func ftCall(t *testing.T, srv *servertest.Server, op, traceID string, n int) string {
	t.Helper()
	body := strings.Replace(fcCall(n), "support.reply", op, 1)
	return nativeCallOK(t, srv, body, core.HeaderTraceParent, "00-"+traceID+"-00f067aa0ba90401-01").CallID
}

// ftSpans posts one OTLP span per entry of attrs (OTLP JSON attributes), in trace traceID, named name.
func ftSpans(t *testing.T, srv *servertest.Server, traceID, name string, attrs ...string) {
	t.Helper()
	start := time.Now().Add(-time.Minute).UnixNano()
	spans := make([]string, len(attrs))
	for i, a := range attrs {
		spans[i] = fmt.Sprintf(`{"traceId":%q,"spanId":"00f067aa0ba904%02x","name":%q,"kind":3,"startTimeUnixNano":"%d",
			"endTimeUnixNano":"%d","attributes":[%s]}`, traceID, i+0x11, name, start+int64(i), start+int64(i)+int64(time.Millisecond), a)
	}
	body := `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},
		"scopeSpans":[{"spans":[` + strings.Join(spans, ",") + `]}]}]}`
	if resp, out := srv.Do(t, "POST", "/otlp/v1/traces", body); resp.StatusCode != http.StatusOK {
		t.Fatalf("post spans: %d %s", resp.StatusCode, out)
	}
}

// appChat is an app's own model call on support.reply (app.operation, with ftAppOperations), which ingest turns
// into an otel row.
const appChat = `{"key":"gen_ai.operation.name","value":{"stringValue":"chat"}},
	{"key":"gen_ai.provider.name","value":{"stringValue":"openai"}},{"key":"gen_ai.request.model","value":{"stringValue":"small-1"}},
	{"key":"gen_ai.usage.input_tokens","value":{"intValue":"40"}},{"key":"gen_ai.usage.output_tokens","value":{"intValue":"12"}},
	{"key":"app.operation","value":{"stringValue":"support.reply"}},
	{"key":"gen_ai.input.messages","value":{"stringValue":"[{\"role\":\"user\",\"parts\":[{\"type\":\"text\",\"content\":\"invented question\"}]}]"}}`

// ftAppOperations makes ingest read a span's operation from app.operation.
func ftAppOperations(t *testing.T, srv *servertest.Server) {
	t.Helper()
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"operation_attributes":["app.operation"]}}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
}

// sensitiveAttr marks a span sensitive.
const sensitiveAttr = `{"key":"bobr.sensitive","value":{"boolValue":true}}`

func ftFromCalls(t *testing.T, srv *servertest.Server, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", ftPath+"/from-calls", body, dsReason, "from a trace")
}

func ftCases(t *testing.T, srv *servertest.Server) []core.Case {
	t.Helper()
	resp, body := srv.Do(t, "GET", ftPath+"/cases?include_holdout=true", "")
	dsWant(t, "list cases", resp, body, http.StatusOK)
	return dsDecode[struct {
		Cases []core.Case `json:"cases"`
	}](t, body).Cases
}

// The acceptance case: of a trace's gateway call and an app's own model call on the same operation, only the
// gateway call becomes a case, with no since.
func TestFromCallsByTrace(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	const trace = "4af7651916cd43dd8448eb211c80319c"
	ftAppOperations(t, srv)
	gw := ftCall(t, srv, "support.reply", trace, 1)
	ftCall(t, srv, "support.reply", "5af7651916cd43dd8448eb211c80319c", 2) // another trace
	ftSpans(t, srv, trace, "chat", appChat)
	env.Dataset(t, "from-trace", "support.reply")

	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{TraceID: trace, Limit: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("the trace's rows: %+v %v, want the gateway call and the otel row", rows, err)
	}
	for _, r := range rows {
		if r.Operation != "support.reply" || (r.CallID != gw && r.Source != core.SourceOTel) {
			t.Fatalf("row %+v", r)
		}
	}

	resp, body := ftFromCalls(t, srv, `{"trace":"`+trace+`"}`)
	dsWant(t, "from a trace", resp, body, http.StatusOK)
	if got := dsDecode[ftResult](t, body); got != (ftResult{fcResult: fcResult{Added: 1, Calls: 1, Sampled: 1}}) {
		t.Fatalf("from a trace: %s", body)
	}
	if cases := ftCases(t, srv); len(cases) != 1 || cases[0].ID != gw || cases[0].Meta.CallID != gw {
		t.Fatalf("cases %+v, want the gateway call %s", cases, gw)
	}
}

func TestFromCallsTraceChecks(t *testing.T) {
	env := evaltest.Start(t)
	env.Dataset(t, "from-trace", "support.reply")
	since := `"since":"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"`
	for body, want := range map[string]string{
		`{"trace":"4af7651916cd43dd8448eb211c80319c","trace_where":"name:chat",` + since + `}`: "set trace or trace_where, not both",
		`{"trace":"4AF7651916CD43DD8448EB211C80319C"}`:                                         "trace must be 32 lowercase hex characters, not all zeros",
		`{"trace":"00000000000000000000000000000000"}`:                                         "trace must be 32 lowercase hex characters, not all zeros",
		`{"trace_where":"name:chat"}`:                                                          "since is required",
		`{}`:                                                                                   "since is required",
		`{"trace_where":"nope:chat",` + since + `}`:                                            "",
	} {
		resp, out := ftFromCalls(t, env.Srv, body)
		wantError(t, resp, out, http.StatusBadRequest, "invalid", want)
	}
}

// Security rule: a trace with a sensitive span, or a sensitive row, is never a source.
func TestFromCallsSensitiveTraceRefused(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	env.Put(t, core.KindOperation, "support.triage", map[string]any{"group": "support", "type": "chat", "sensitive": true,
		"settings": map[string]any{"model": "small-1"}})
	env.Dataset(t, "from-trace", "support.reply")
	const spanSensitive, rowSensitive = "6af7651916cd43dd8448eb211c80319c", "7af7651916cd43dd8448eb211c80319c"
	ftCall(t, srv, "support.reply", spanSensitive, 1)
	ftSpans(t, srv, spanSensitive, "execute_tool refund", sensitiveAttr)
	// A sensitive call beside a plain one, no span, no summary yet.
	ftCall(t, srv, "support.reply", rowSensitive, 2)
	ftCall(t, srv, "support.triage", rowSensitive, 3)

	for _, trace := range []string{spanSensitive, rowSensitive} {
		resp, out := ftFromCalls(t, srv, `{"trace":"`+trace+`"}`)
		wantError(t, resp, out, http.StatusBadRequest, "invalid", "trace "+trace+" is sensitive: no case can be made from it")
	}
	if cases := ftCases(t, srv); len(cases) != 0 {
		t.Fatalf("cases written: %+v", cases)
	}
}

// ftRefresh summarizes every dirty trace.
func ftRefresh(t *testing.T, srv *servertest.Server) {
	t.Helper()
	srv.Settle(t)
	for {
		n, err := srv.Store.RefreshTraces(context.Background(), 1000)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// bulkTraces stores n traces of one span named bulk-run, ids from first on, started a minute ago.
func bulkTraces(t *testing.T, srv *servertest.Server, first, n int) {
	t.Helper()
	start := time.Now().Add(-time.Minute).UTC()
	spans := make([]core.SpanRecord, n)
	for i := range spans {
		spans[i] = core.SpanRecord{ID: core.NewID(), Project: "demo", TraceID: fmt.Sprintf("%032x", 0xb000+first+i),
			SpanID: "00f067aa0ba90501", Name: "bulk-run", Type: core.SpanTypeSpan, Kind: "internal", StartedAt: start,
			EndedAt: start.Add(time.Millisecond), LatencyMS: 1, Status: core.SpanStatusOK, Level: core.SpanLevelDefault,
			ReceivedAt: start}
	}
	if _, err := srv.Store.PutSpans(context.Background(), spans, nil); err != nil {
		t.Fatal(err)
	}
	ftRefresh(t, srv)
}

func TestFromCallsTraceWhere(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	env.Dataset(t, "from-trace", "support.reply")
	const plain, sensitive = "8af7651916cd43dd8448eb211c80319c", "9af7651916cd43dd8448eb211c80319c"
	ftSpans(t, srv, plain, "ticket-run", `{"key":"app.step","value":{"stringValue":"1"}}`)
	ftSpans(t, srv, sensitive, "ticket-run", sensitiveAttr)
	gw := ftCall(t, srv, "support.reply", plain, 1)
	ftCall(t, srv, "support.reply", sensitive, 2)
	ftCall(t, srv, "support.reply", "aaf7651916cd43dd8448eb211c80319c", 3) // a trace the filter does not match
	ftRefresh(t, srv)

	since := `"since":"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"`
	resp, body := ftFromCalls(t, srv, `{"trace_where":"name:ticket-run",`+since+`}`)
	dsWant(t, "from a trace filter", resp, body, http.StatusOK)
	if got := dsDecode[ftResult](t, body); got != (ftResult{fcResult{Added: 1, Calls: 1, Sampled: 1}, 1}) {
		t.Fatalf("from a trace filter: %s", body)
	}
	if cases := ftCases(t, srv); len(cases) != 1 || cases[0].ID != gw {
		t.Fatalf("cases %+v, want the plain trace's call %s", cases, gw)
	}

	// Only the sensitive trace matches: nothing is read or written.
	resp, body = ftFromCalls(t, srv, `{"trace_where":"name:ticket-run sensitive:true",`+since+`}`)
	dsWant(t, "only sensitive", resp, body, http.StatusOK)
	if got := dsDecode[ftResult](t, body); got != (ftResult{SkippedSensitiveTraces: 1}) {
		t.Fatalf("only sensitive: %s", body)
	}

	// 1,000 traces are read whole; 1,001 stop at 1,000.
	bulkTraces(t, srv, 0, 1000)
	resp, body = ftFromCalls(t, srv, `{"trace_where":"name:bulk-run",`+since+`}`)
	dsWant(t, "1000 traces", resp, body, http.StatusOK)
	if got := dsDecode[ftResult](t, body); got != (ftResult{}) {
		t.Fatalf("1000 traces: %s", body)
	}
	bulkTraces(t, srv, 1000, 1)
	resp, body = ftFromCalls(t, srv, `{"trace_where":"name:bulk-run",`+since+`}`)
	dsWant(t, "1001 traces", resp, body, http.StatusOK)
	if got := dsDecode[ftResult](t, body); got != (ftResult{fcResult: fcResult{Capped: true}}) {
		t.Fatalf("1001 traces: %s", body)
	}
}

// Security rule: a sensitive span that came after its trace's summary still keeps the trace out of trace_where.
func TestFromCallsTraceWhereStaleSummary(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	env.Dataset(t, "from-trace", "support.reply")
	const trace = "8af7651916cd43dd8448eb211c80319c"
	step := `{"key":"app.step","value":{"stringValue":"1"}}`
	ftSpans(t, srv, trace, "late-run", step)
	ftCall(t, srv, "support.reply", trace, 1)
	ftRefresh(t, srv)
	ftSpans(t, srv, trace, "late-run", step, sensitiveAttr) // the first span is stored already; the second is new

	since := `"since":"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"`
	resp, body := ftFromCalls(t, srv, `{"trace_where":"name:late-run",`+since+`}`)
	dsWant(t, "a stale summary", resp, body, http.StatusOK)
	if got := dsDecode[ftResult](t, body); got != (ftResult{SkippedSensitiveTraces: 1}) {
		t.Fatalf("a stale summary: %s", body)
	}
	if cases := ftCases(t, srv); len(cases) != 0 {
		t.Fatalf("cases written: %+v", cases)
	}
}
