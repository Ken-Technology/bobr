// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The export fixture: an agent root, an app chat span that becomes an otel row, a failed tool span, and a
// gateway call made inside the root with two attempts.
const (
	expTrace  = "5af7651916cd43dd8448eb211c80319c"
	expRoot   = "a000000000000001"
	expChat   = "a000000000000002"
	expTool   = "a000000000000003"
	publicURL = "https://bobr.example.com"
)

type exportFixture struct {
	srv  *servertest.Server
	deps traces.ExportDeps
	gw   string // the gateway call's id
}

func kv(k string, v any) string {
	switch x := v.(type) {
	case int:
		return fmt.Sprintf(`{"key":%q,"value":{"intValue":"%d"}}`, k, x)
	case bool:
		return fmt.Sprintf(`{"key":%q,"value":{"boolValue":%v}}`, k, x)
	case []string:
		vals := make([]string, len(x))
		for i, s := range x {
			vals[i] = fmt.Sprintf(`{"stringValue":%q}`, s)
		}
		return fmt.Sprintf(`{"key":%q,"value":{"arrayValue":{"values":[%s]}}}`, k, strings.Join(vals, ","))
	}
	return fmt.Sprintf(`{"key":%q,"value":{"stringValue":%q}}`, k, v)
}

// otlpSpan is one span of trace as OTLP JSON, started at start and lasting a second.
func otlpSpan(trace, span, parent, name string, kind int, start time.Time, status string, attrs []string, events ...string) string {
	return fmt.Sprintf(`{"traceId":%q,"spanId":%q,"parentSpanId":%q,"name":%q,"kind":%d,"startTimeUnixNano":"%d",`+
		`"endTimeUnixNano":"%d","attributes":[%s],"events":[%s],"status":%s}`, trace, span, parent, name, kind,
		start.UnixNano(), start.Add(time.Second).UnixNano(), strings.Join(attrs, ","), strings.Join(events, ","), status)
}

func post(t *testing.T, srv *servertest.Server, key string, spans ...string) {
	t.Helper()
	body := `{"resourceSpans":[{"resource":{"attributes":[` + kv("service.name", "shop-agent") + `]},` +
		`"scopeSpans":[{"scope":{"name":"test"},"spans":[` + strings.Join(spans, ",") + `]}]}]}`
	if resp, got := srv.Do(t, "POST", "/otlp/v1/traces", body, "Authorization", "Bearer "+key); resp.StatusCode != http.StatusOK {
		t.Fatalf("post spans: %d %s", resp.StatusCode, got)
	}
}

// gatewayRows is a gateway call of trace made inside span parent: attempt 1 failed, attempt 2 answered.
func gatewayRows(trace, parent string, at time.Time, sensitive bool) []core.CallRow {
	id := core.NewID()
	row := func(rowID string, attempt int, status string) core.CallRow {
		return core.CallRow{ID: rowID, CallID: id, Attempt: attempt, Project: "demo", StartedAt: at.Add(time.Duration(attempt) * 100 * time.Millisecond),
			Operation: "support.reply", Group: "support", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "model-a1",
			Status: status, CostUSD: 0.00002, CostSource: core.CostPriceTable, LatencyMS: 50, TraceID: trace, ParentSpanID: parent,
			CacheStatus: core.CacheOff, Lane: core.LaneSync, Payer: core.PayerOperator, Source: core.SourceGateway, Sensitive: sensitive,
			Usage: core.Usage{InputTokens: 10, OutputTokens: 5}}
	}
	first := row(id, 1, "error")
	first.ErrorKind, first.HTTPStatus, first.ErrorMessage = core.ErrServer, 500, "vendor said secret 7731"
	second := row(core.NewID(), 2, "ok")
	second.HasCapture = !sensitive
	return []core.CallRow{first, second}
}

func flushCaptures(t *testing.T, srv *servertest.Server) {
	t.Helper()
	if err := srv.Parts.Capturer.(interface{ Flush(context.Context) error }).Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func newExportFixture(t *testing.T) exportFixture {
	t.Helper()
	ctx := t.Context()
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	start := time.Now().UTC().Add(-time.Minute)
	evalEv := fmt.Sprintf(`{"name":"gen_ai.evaluation.result","timeUnixNano":"%d","attributes":[%s,%s]}`, start.UnixNano(),
		kv("gen_ai.evaluation.name", "imported-helpful"), `{"key":"gen_ai.evaluation.score.value","value":{"doubleValue":0.9}}`)
	excEv := fmt.Sprintf(`{"name":"exception","timeUnixNano":"%d","attributes":[%s,%s,%s]}`, start.Add(400*time.Millisecond).UnixNano(),
		kv("exception.type", "PermissionDenied"), kv("exception.message", "refund not allowed"), kv("exception.stacktrace", "at refund()"))
	post(t, srv, srv.AdminKey,
		otlpSpan(expTrace, expRoot, "", "invoke_agent support-bot", 1, start, `{}`, []string{kv("gen_ai.operation.name", "invoke_agent"),
			kv("gen_ai.agent.name", "support-bot"), kv("bobr.session", "sess-42"), kv("bobr.user", "user-7"),
			kv("bobr.tags", []string{"vip", "beta"}), kv("bobr.metadata.plan", "pro"), kv("app.step", "plan")}, evalEv),
		otlpSpan(expTrace, expChat, expRoot, "chat", 3, start.Add(100*time.Millisecond), `{}`, []string{kv("gen_ai.operation.name", "chat"),
			kv("gen_ai.provider.name", "openai"), kv("gen_ai.request.model", "small-1"), kv("gen_ai.usage.input_tokens", 40),
			kv("gen_ai.usage.output_tokens", 12),
			kv("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"Where is order 1234?"}]}]`),
			kv("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":"It ships today."}]}]`)}),
		otlpSpan(expTrace, expTool, expRoot, "execute_tool refund", 1, start.Add(300*time.Millisecond),
			`{"code":2,"message":"refund not allowed"}`, []string{kv("gen_ai.operation.name", "execute_tool"),
				kv("gen_ai.tool.name", "refund"), kv("error.type", "PermissionDenied"),
				kv("gen_ai.tool.call.arguments", `{"order_id":"1234"}`), kv("gen_ai.tool.call.result", `{"ok":false}`)}, excEv))
	rows := gatewayRows(expTrace, expRoot, start.Add(500*time.Millisecond), false)
	if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Say hi"}}}}})
	resp, _ := json.Marshal(core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}, FinishReason: "stop"})
	srv.Parts.Capturer.Capture(ctx, rows[1], req, resp)
	flushCaptures(t, srv) // the tool span's text: ingest keeps it as a capture under the span's id (task 44)

	keys := srv.Parts.EvalKeys
	one := 1.0
	scores := []core.Score{
		{Project: "demo", TraceID: expTrace, SpanID: expTool, Name: "tool-ok", Value: &one, Source: core.ScoreSourceFeedback, State: core.StateScored},
		{Project: "demo", CallID: rows[0].CallID, Name: "judge", Choice: "pass", Source: core.ScoreSourceJudge, State: core.StateScored},
		{Project: "demo", TraceID: expTrace, Name: "resolved", Value: &one, Reason: "the order shipped", Source: core.ScoreSourceHuman, State: core.StateScored},
	}
	if _, err := srv.Store.UpsertCallScores(ctx, keys, scores); err != nil {
		t.Fatal(err)
	}
	snap := srv.Parts.Registry
	exp := otel.New(otel.Deps{Store: srv.Store, Snapshots: snap, Captures: srv.Parts.Capturer.(otel.CaptureReader), Clock: srv.Parts.Clock,
		Log: slog.New(slog.DiscardHandler), PublicURL: publicURL + "/", Version: "test", Instance: "test"})
	return exportFixture{srv: srv, gw: rows[0].CallID,
		deps: traces.ExportDeps{Store: srv.Store, Keys: keys, Spans: exp, Text: srv.Parts.Capturer.(traces.TextReader)}}
}

func (f exportFixture) build(t *testing.T, content string) *coltracepb.ExportTraceServiceRequest {
	t.Helper()
	req, err := traces.Build(t.Context(), f.deps, "demo", expTrace, content, false)
	if err != nil {
		t.Fatalf("Build %s: %v", content, err)
	}
	return req
}

// expSpan is one span of a request by its hex id, with its attributes decoded and its resource's service.name.
type expSpan struct {
	p       *tracepb.Span
	attrs   map[string]any
	service string
}

func spansOf(req *coltracepb.ExportTraceServiceRequest) map[string]expSpan {
	out := map[string]expSpan{}
	for _, rs := range req.GetResourceSpans() {
		service := decodeAttrs(rs.GetResource().GetAttributes())["service.name"]
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				svc, _ := service.(string)
				out[fmt.Sprintf("%x", s.GetSpanId())] = expSpan{p: s, attrs: decodeAttrs(s.GetAttributes()), service: svc}
			}
		}
	}
	return out
}

func decodeAttrs(kvs []*commonpb.KeyValue) map[string]any {
	m := map[string]any{}
	for _, kv := range kvs {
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

// callSpans answers the call span and the attempt spans of the request's bobr resource.
func callSpans(t *testing.T, req *coltracepb.ExportTraceServiceRequest) (call expSpan, attempts []expSpan) {
	t.Helper()
	for _, s := range spansOf(req) {
		if s.service != "bobr" {
			continue
		}
		if s.p.GetKind() == tracepb.Span_SPAN_KIND_SERVER {
			call = s
		} else {
			attempts = append(attempts, s)
		}
	}
	if call.p == nil || len(attempts) != 2 {
		t.Fatalf("call span %v, %d attempt spans", call.p, len(attempts))
	}
	return call, attempts
}

func count(t *testing.T, srv *servertest.Server, project, table string) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM `+table+` WHERE project = $1`, project).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The request posted back adds no span and no row; the app spans carry their fields as stored.
func TestBuildRoundTrip(t *testing.T) {
	f := newExportFixture(t)
	req := f.build(t, core.ContentRef)
	got := spansOf(req)
	if len(got) != 6 || len(req.GetResourceSpans()) != 2 {
		t.Fatalf("%d spans in %d resources, want 6 in 2", len(got), len(req.GetResourceSpans()))
	}
	root, tool, chat := got[expRoot], got[expTool], got[expChat]
	want := map[string]any{"bobr.span.type": "agent", "bobr.session": "sess-42", "bobr.user": "user-7", "bobr.tags": "vip,beta",
		"bobr.metadata.plan": "pro", "gen_ai.agent.name": "support-bot", "app.step": "plan", "bobr.level": "default"}
	for k, w := range want {
		if root.attrs[k] != w {
			t.Errorf("root %s = %v, want %v", k, root.attrs[k], w)
		}
	}
	if tool.attrs["bobr.span.type"] != "tool" || tool.attrs["gen_ai.tool.name"] != "refund" || tool.attrs["error.type"] != "PermissionDenied" ||
		tool.p.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR || tool.service != "shop-agent" {
		t.Errorf("tool span: %v %v", tool.attrs, tool.p.GetStatus())
	}
	if chat.attrs["gen_ai.usage.input_tokens"] == nil || chat.attrs["bobr.operation"] != nil || chat.p.GetKind() != tracepb.Span_SPAN_KIND_CLIENT {
		t.Errorf("chat span: %v kind %v", chat.attrs, chat.p.GetKind())
	}
	call, attempts := callSpans(t, req)
	if call.attrs["bobr.call_id"] != f.gw || attempts[0].attrs["bobr.call_id"] != f.gw || fmt.Sprintf("%x", call.p.GetParentSpanId()) != expRoot {
		t.Errorf("call span %v parent %x", call.attrs, call.p.GetParentSpanId())
	}

	body, err := f.deps.Spans.JSON(req)
	if err != nil || !strings.Contains(string(body), `"spanId":"`+expRoot+`"`) {
		t.Fatalf("JSON: %v %s", err, body)
	}
	spansBefore, rowsBefore := count(t, f.srv, "demo", "spans"), count(t, f.srv, "demo", "calls")
	scoresBefore := count(t, f.srv, "demo", "eval_scores")
	if resp, got := f.srv.Do(t, "POST", "/otlp/v1/traces", string(body)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post back: %d %s", resp.StatusCode, got)
	}
	if s, r, sc := count(t, f.srv, "demo", "spans"), count(t, f.srv, "demo", "calls"), count(t, f.srv, "demo", "eval_scores"); s != spansBefore ||
		r != rowsBefore || sc != scoresBefore {
		t.Fatalf("posted back: spans %d -> %d, rows %d -> %d, scores %d -> %d", spansBefore, s, rowsBefore, r, scoresBefore, sc)
	}
}

// Posted to another project, the app spans are stored again and the app's model call becomes a row again.
func TestBuildModelCallToAnotherProject(t *testing.T) {
	f := newExportFixture(t)
	orig, _, err := f.srv.Store.ListCalls(t.Context(), "demo", core.CallFilter{TraceID: expTrace, Source: core.SourceOTel})
	if err != nil || len(orig) != 1 {
		t.Fatalf("the original otel row: %v %v", orig, err)
	}
	body, _ := f.deps.Spans.JSON(f.build(t, core.ContentRef))
	resp, got := f.srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, got)
	}
	var created struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(got, &created)
	if resp, got := f.srv.Do(t, "POST", "/otlp/v1/traces", string(body), "Authorization", "Bearer "+created.Key); resp.StatusCode != http.StatusOK {
		t.Fatalf("post to other: %d %s", resp.StatusCode, got)
	}
	spans, err := f.srv.Store.TraceSpans(t.Context(), "other", expTrace)
	if err != nil || len(spans) != 3 {
		t.Fatalf("other holds %d spans: %v", len(spans), err)
	}
	for _, s := range spans {
		if s.SpanID == expRoot && (s.UserID != "user-7" || s.SessionID != "sess-42" || s.Type != core.SpanTypeAgent || s.Agent != "support-bot" ||
			strings.Join(s.Tags, ",") != "vip,beta" || s.TraceMetadata["plan"] != "pro" || s.Attributes["app.step"] != "plan") {
			t.Errorf("root in other: %+v", s)
		}
		if s.SpanID == expTool && (s.Tool != "refund" || s.ErrorType != "PermissionDenied" || s.Status != core.SpanStatusError) {
			t.Errorf("tool in other: %+v", s)
		}
	}
	rows, _, err := f.srv.Store.ListCalls(t.Context(), "other", core.CallFilter{TraceID: expTrace})
	if err != nil || len(rows) != 1 {
		t.Fatalf("other holds %d rows: %v", len(rows), err)
	}
	r, o := rows[0], orig[0]
	if r.Source != core.SourceOTel || tokens(r.Usage) != tokens(o.Usage) || r.Model != o.Model || r.VendorModel != o.VendorModel || r.Usage.InputTokens != 40 {
		t.Fatalf("the row in other: %+v\nthe original: %+v", r, o)
	}
}

func tokens(u core.Usage) [5]int64 {
	return [5]int64{u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens + u.CacheWriteLongTokens, u.ReasoningTokens, u.OutputTokens}
}

func TestBuildContentModes(t *testing.T) {
	f := newExportFixture(t)
	textKeys := []string{"bobr.input_ref", "bobr.output_ref", "gen_ai.tool.call.arguments", "gen_ai.input.messages",
		"gen_ai.input.messages_ref", "gen_ai.output.messages_ref"}

	none := spansOf(f.build(t, core.ContentNone))
	_, attempts := callSpans(t, f.build(t, core.ContentNone))
	for id, s := range none {
		for _, k := range textKeys {
			if s.attrs[k] != nil {
				t.Errorf("none: span %s has %s", id, k)
			}
		}
	}
	for _, a := range attempts {
		if a.attrs["gen_ai.input.messages_ref"] != nil {
			t.Errorf("none: attempt has a reference")
		}
	}

	ref := f.build(t, core.ContentRef)
	tool := spansOf(ref)[expTool]
	if want := publicURL + "/admin/v1/traces/" + expTrace + "/spans/" + expTool; tool.attrs["bobr.input_ref"] != want || tool.attrs["bobr.output_ref"] != want {
		t.Errorf("ref: tool span %v, want %s", tool.attrs, want)
	}
	if tool.attrs["gen_ai.tool.call.arguments"] != nil || tool.p.GetStatus().GetMessage() != "" {
		t.Errorf("ref: tool span carries text: %v", tool.attrs)
	}
	if chat := spansOf(ref)[expChat]; !strings.HasSuffix(fmt.Sprint(chat.attrs["gen_ai.input.messages_ref"]), "/capture") {
		t.Errorf("ref: chat span %v", chat.attrs)
	}
	_, attempts = callSpans(t, ref)
	var refs int
	for _, a := range attempts {
		if a.attrs["gen_ai.input.messages_ref"] == publicURL+"/admin/v1/calls/"+f.gw+"/capture" {
			refs++
		}
	}
	if refs != 1 {
		t.Errorf("ref: %d attempt spans with the capture reference, want 1 (the one with a capture)", refs)
	}

	full := spansOf(f.build(t, core.ContentFull))
	tool = full[expTool]
	if tool.attrs["gen_ai.tool.call.arguments"] != `{"order_id":"1234"}` || tool.attrs["gen_ai.tool.call.result"] != `{"ok":false}` ||
		tool.p.GetStatus().GetMessage() != "refund not allowed" || tool.attrs["bobr.input_ref"] != nil {
		t.Errorf("full: tool span %v status %v", tool.attrs, tool.p.GetStatus())
	}
	var exc []map[string]any
	for _, e := range tool.p.GetEvents() {
		if e.GetName() == "exception" {
			exc = append(exc, decodeAttrs(e.GetAttributes()))
		}
	}
	if len(exc) != 1 || exc[0]["exception.message"] != "refund not allowed" || exc[0]["exception.stacktrace"] != "at refund()" {
		t.Errorf("full: exception events %v", exc)
	}
	if !strings.Contains(fmt.Sprint(full[expChat].attrs["gen_ai.input.messages"]), "Where is order 1234?") {
		t.Errorf("full: chat span %v", full[expChat].attrs)
	}
}

// A sensitive span and a sensitive gateway call carry no text, no reference and no status message in any mode,
// even when the span has text stored. Ingest keeps no text of a span sent sensitive, so the span is sent plain,
// ingest keeps its text as it keeps any span's, and the span is then marked sensitive.
func TestBuildSensitiveCarriesNoText(t *testing.T) {
	f := newExportFixture(t)
	const trace, secret = "6af7651916cd43dd8448eb211c80319c", "b000000000000001"
	start := time.Now().UTC().Add(-time.Minute)
	post(t, f.srv, f.srv.AdminKey, otlpSpan(trace, secret, "", "lookup", 1, start, `{"code":2,"message":"secret 7731 failed"}`,
		[]string{kv("bobr.input", "secret 7731"), kv("app.step", "lookup")}))
	flushCaptures(t, f.srv)
	var id string
	var hasText bool
	if err := f.srv.Store.Pool().QueryRow(t.Context(), `UPDATE spans SET sensitive = true WHERE project = 'demo' AND trace_id = $1
		AND span_id = $2 RETURNING id::text, has_text`, trace, secret).Scan(&id, &hasText); err != nil || !hasText {
		t.Fatalf("the span has no text stored (%v): ingest keeps a plain span's text", err)
	}
	if req, resp, _, err := f.deps.Text.Read(t.Context(), "demo", id); err != nil ||
		!strings.Contains(string(req), "secret 7731") || !strings.Contains(string(resp), "secret 7731 failed") {
		t.Fatalf("the span's stored text: %q %q %v", req, resp, err)
	}
	if _, err := f.srv.Store.InsertCalls(t.Context(), gatewayRows(trace, secret, start.Add(time.Second), true)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Store.UpsertCallScores(t.Context(), f.deps.Keys, []core.Score{{Project: "demo", TraceID: trace, SpanID: secret,
		Name: "safe", Reason: "it quoted secret 7731", Source: core.ScoreSourceHuman, State: core.StateScored}}); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{core.ContentNone, core.ContentRef, core.ContentFull} {
		req, err := traces.Build(t.Context(), f.deps, "demo", trace, content, true)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := f.deps.Spans.JSON(req)
		// The whole text, not its digits: the body carries ids and times (a span's startTimeUnixNano), and one of
		// them can hold 7731.
		if strings.Contains(string(body), "secret 7731") {
			t.Errorf("%s: the export holds the secret: %s", content, body)
		}
		s := spansOf(req)[secret]
		if s.attrs["bobr.sensitive"] != true || s.attrs["bobr.input_ref"] != nil || s.p.GetStatus().GetMessage() != "" ||
			s.p.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR {
			t.Errorf("%s: sensitive span %v status %v", content, s.attrs, s.p.GetStatus())
		}
	}
}

// Every score of the trace is one evaluation event on the span it targets; the stored event is not repeated, and
// only full content carries the explanation.
func TestBuildScoresAsEvents(t *testing.T) {
	f := newExportFixture(t)
	for _, content := range []string{core.ContentRef, core.ContentFull} {
		req := f.build(t, content)
		got := map[string][]string{}
		explained := 0
		for id, s := range spansOf(req) {
			for _, e := range s.p.GetEvents() {
				if e.GetName() == "gen_ai.evaluation.result" {
					a := decodeAttrs(e.GetAttributes())
					got[id] = append(got[id], fmt.Sprint(a["gen_ai.evaluation.name"]))
					if a["gen_ai.evaluation.explanation"] != nil {
						explained++
					}
					if a["bobr.score.source"] == nil {
						t.Errorf("%s: event %v has no source", content, a)
					}
				}
			}
		}
		call, _ := callSpans(t, req)
		callID := fmt.Sprintf("%x", call.p.GetSpanId())
		if strings.Join(got[expRoot], ",") != "imported-helpful,resolved" || strings.Join(got[expTool], ",") != "tool-ok" ||
			strings.Join(got[callID], ",") != "judge" || len(got) != 3 {
			t.Errorf("%s: evaluation events %v", content, got)
		}
		if want := map[string]int{core.ContentRef: 0, core.ContentFull: 1}[content]; explained != want {
			t.Errorf("%s: %d explanations, want %d", content, explained, want)
		}
	}
}

// capStore answers a trace of one span and rows ledger rows, paged as ListCalls pages them.
type capStore struct {
	core.Store
	rows  int
	limit int // the largest page asked
}

func (s *capStore) TraceSpans(_ context.Context, project, traceID string) ([]core.SpanRecord, error) {
	if s.rows == 0 {
		return nil, nil
	}
	return []core.SpanRecord{{TraceID: traceID, SpanID: expRoot, Name: "root", Kind: "internal", Status: core.SpanStatusOK}}, nil
}

func (s *capStore) ListCalls(_ context.Context, _ string, f core.CallFilter) ([]core.CallRow, string, error) {
	s.limit = max(s.limit, f.Limit)
	from, _ := strconv.Atoi(f.Cursor)
	n := min(f.Limit, s.rows-from)
	page := make([]core.CallRow, n)
	for i := range page {
		id := fmt.Sprintf("0190a000-0000-7000-8000-%012x", from+i)
		page[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, TraceID: f.TraceID, Source: core.SourceGateway}
	}
	if from+n < s.rows {
		return page, strconv.Itoa(from + n), nil
	}
	return page, "", nil
}

func (s *capStore) ListTargetScores(context.Context, core.EvalKeys, string, core.ScoreTarget) ([]core.Score, error) {
	return nil, nil
}

func (s *capStore) ListTraces(_ context.Context, _ string, f core.TraceFilter) ([]core.TraceSummary, string, error) {
	page := make([]core.TraceSummary, 150)
	for i := range page {
		page[i] = core.TraceSummary{TraceID: fmt.Sprintf("%032x", i+1), Spans: 1}
	}
	return page, "", nil
}

// fakeSpans counts the rows CallSpans gets and the requests Send gets, and answers err to each Send.
type fakeSpans struct {
	traces.Spans
	rows, sent int
	err        error
}

func (f *fakeSpans) CallSpans(_ context.Context, _, _ string, _ bool, rows []core.CallRow) (*tracepb.ResourceSpans, error) {
	f.rows = len(rows)
	return nil, nil
}

func (f *fakeSpans) Send(context.Context, string, string, *coltracepb.ExportTraceServiceRequest) (int, error) {
	f.sent++
	if f.err != nil {
		return 0, f.err
	}
	return 1, nil
}

func TestBuildRowCap(t *testing.T) {
	st, sp := &capStore{rows: 10001}, &fakeSpans{}
	if _, err := traces.Build(t.Context(), traces.ExportDeps{Store: st, Spans: sp}, "demo", expTrace, core.ContentNone, false); err != nil {
		t.Fatal(err)
	}
	if sp.rows != 10000 || st.limit > 500 {
		t.Fatalf("built from %d rows (pages of %d), want 10000", sp.rows, st.limit)
	}
}

func TestBuildUnknownTrace(t *testing.T) {
	_, err := traces.Build(t.Context(), traces.ExportDeps{Store: &capStore{}, Spans: &fakeSpans{}}, "demo", expTrace, core.ContentRef, false)
	if !errors.Is(err, core.ErrNotFound) || err.Error() != "trace "+expTrace+" does not exist" {
		t.Fatalf("%v", err)
	}
}

func TestSendPacesAndDryRun(t *testing.T) {
	f := newExportFixture(t)
	rcv := oteltest.Start(t)
	f.srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--reason", "test")
	const other = "7af7651916cd43dd8448eb211c80319c"
	post(t, f.srv, f.srv.AdminKey, otlpSpan(other, "c000000000000001", "", "summarize", 1, time.Now().Add(-time.Minute), `{}`,
		[]string{kv("bobr.user", "user-7")}), otlpSpan("8af7651916cd43dd8448eb211c80319c", "c000000000000002", "", "summarize", 1,
		time.Now().Add(-time.Minute), `{}`, []string{kv("bobr.user", "user-8")}))
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := f.srv.Store.RefreshTraces(t.Context(), 1000); err != nil {
			t.Fatal(err)
		}
		if list, _, _ := f.srv.Store.ListTraces(t.Context(), "demo", core.TraceFilter{}); len(list) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no summaries after 20 seconds")
		}
	}
	where, err := traces.ParseWhere("user:user-7")
	if err != nil {
		t.Fatal(err)
	}
	f.deps.Spans = f.srv.Parts.Spans.(traces.Spans)
	log := slog.New(slog.DiscardHandler)
	in := traces.SendInput{Exporter: "local", Content: core.ContentRef, Where: where, Since: time.Now().Add(-time.Hour), Until: time.Now(), DryRun: true}
	res, err := traces.Send(t.Context(), f.deps, log, "demo", in)
	if err != nil || res.Traces != 2 || res.Spans != 4 || len(rcv.Requests()) != 0 {
		t.Fatalf("dry run: %+v %v, %d requests", res, err, len(rcv.Requests()))
	}
	in.DryRun = false
	if res, err = traces.Send(t.Context(), f.deps, log, "demo", in); err != nil || res.Traces != 2 || res.Spans != 7 {
		t.Fatalf("send: %+v %v", res, err)
	}
	if n, m := len(rcv.Trace(expTrace)), len(rcv.Trace(other)); n != 6 || m != 1 {
		t.Fatalf("the receiver holds %d spans of the fixture and %d of the other trace", n, m)
	}

	// At most 100 traces a second: a run of 150 stopped after half a second sent at most 51.
	sp := &fakeSpans{}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	in.Where = nil
	res, err = traces.Send(ctx, traces.ExportDeps{Store: &capStore{rows: 1}, Spans: sp}, log, "demo", in)
	if !errors.Is(err, context.DeadlineExceeded) || sp.sent > 51 || sp.sent == 0 || res.Traces != int64(sp.sent) {
		t.Fatalf("a run of 150 stopped at half a second: %d sent, %+v %v", sp.sent, res, err)
	}
}

// A send whose exporter is removed or disabled while it runs stops at the next trace, rather than building and
// failing every trace left in the window.
func TestSendStopsWithoutExporter(t *testing.T) {
	for _, gone := range []error{
		core.Errorf(core.ErrNotFound, `exporter "local" does not exist`),
		core.Errorf(core.ErrInvalid, `exporter "local" is disabled; enable it with bobr otel exporter set first`),
	} {
		sp := &fakeSpans{err: gone}
		in := traces.SendInput{Exporter: "local", Content: core.ContentNone, Since: time.Now().Add(-time.Hour), Until: time.Now()}
		res, err := traces.Send(t.Context(), traces.ExportDeps{Store: &capStore{rows: 1}, Spans: sp}, slog.New(slog.DiscardHandler), "demo", in)
		if !errors.Is(err, gone) || sp.sent != 1 || res.Traces != 0 || res.Spans != 0 {
			t.Errorf("%v: %d of 150 traces posted, %+v %v; want the send stopped at the first", gone, sp.sent, res, err)
		}
	}
}
