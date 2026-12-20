// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// detailAnswer is TraceDetail as these tests read it.
type detailAnswer struct {
	Trace   core.TraceSummary    `json:"trace"`
	Spans   []detailSpan         `json:"spans"`
	Calls   []traces.CallNode    `json:"calls"`
	Steps   []traces.TraceStep   `json:"steps"`
	Failing []traces.FailingStep `json:"failing"`
}

type detailSpan struct {
	core.SpanRecord
	CostUSD      float64 `json:"cost_usd"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	Calls        int64   `json:"calls"`
	Input        *string `json:"input"`
	Output       *string `json:"output"`
}

// getDetail is GET /admin/v1/traces/<trace><query>, which must answer 200 with every list set.
func getDetail(t *testing.T, srv *servertest.Server, trace, query string) detailAnswer {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+trace+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("trace %s: %d %s", trace, resp.StatusCode, body)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"spans", "calls", "steps", "failing"} {
		if !strings.HasPrefix(string(raw[k]), "[") {
			t.Fatalf("%s: %s, want a list", k, raw[k])
		}
	}
	var d detailAnswer
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// detailRun is acceptance step 1's setup: agent-run.json posted with bobr.test as a gateway host, then one chat call
// made inside S6 through the slice, fake-a answering 429 once so fake-b answers. It answers the call's id.
func detailRun(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, string) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	run, err := os.ReadFile("../../examples/traces/agent-run.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(run)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	fakeA.Script(fakevendor.Reply{Status: 429})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderTraceParent, "00-"+agentTrace+"-00f067aa0ba90205-01")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("chat: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	return srv, resp.Header.Get(core.HeaderCallID)
}

// Acceptance steps 1, 2 and 11: the gateway call is one node under S6 with task 02's id and both attempts; S1's
// subtree costs every row of the trace and S6's the gateway call; the failing steps start with S5 and its error text.
func TestTraceDetailAgentRun(t *testing.T) {
	srv, callID := detailRun(t)
	d := getDetail(t, srv, agentTrace, "")
	var names []string
	for _, s := range d.Spans {
		names = append(names, s.Name)
	}
	if want := []string{"invoke_agent support-bot", "chat", "execute_tool lookup_order", "retrieval", "execute_tool refund", "chat"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("spans %v, want %v", names, want)
	}

	if len(d.Calls) != 1 {
		t.Fatalf("%d call nodes, want 1: %+v", len(d.Calls), d.Calls)
	}
	c := d.Calls[0]
	if c.CallID != callID || c.ParentSpanID != "00f067aa0ba90205" || !c.FellBack || c.Status != "ok" || c.Operation != "support.reply" ||
		c.NodeID != hex.EncodeToString(otel.CallSpanID(callID, 1)) || len(c.Attempts) != 2 || c.StartedAt.IsZero() {
		t.Fatalf("call node %+v", c)
	}
	if a := c.Attempts[0]; a.Tier != 0 || a.Vendor != "fake-a" || a.ErrorKind != "rate_limit" || a.Status == "ok" ||
		a.SpanID != hex.EncodeToString(otel.AttemptSpanID(a.RowID)) {
		t.Errorf("attempt 1 %+v", a)
	}
	if a := c.Attempts[1]; a.Tier != 1 || a.Vendor != "fake-b" || a.Status != "ok" {
		t.Errorf("attempt 2 %+v", a)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/calls?trace_id="+agentTrace, "")
	var rows struct {
		Calls []struct {
			CallID  string  `json:"call_id"`
			CostUSD float64 `json:"cost_usd"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(body, &rows); err != nil || resp.StatusCode != http.StatusOK || len(rows.Calls) != 3 {
		t.Fatalf("calls: %d %s", resp.StatusCode, body)
	}
	var all, gateway int64
	for _, r := range rows.Calls {
		n := int64(math.Round(r.CostUSD * 1e9))
		all += n
		if r.CallID == callID {
			gateway += n
		}
	}
	nanos := func(usd float64) int64 { return int64(math.Round(usd * 1e9)) }
	if gateway <= 0 || nanos(d.Spans[0].CostUSD) != all || nanos(d.Spans[5].CostUSD) != gateway || nanos(c.CostUSD) != gateway ||
		d.Spans[0].Calls != 2 || d.Spans[5].Calls != 1 || d.Spans[1].Calls != 1 || d.Spans[2].CostUSD != 0 {
		t.Errorf("rollups: S1 %v (%d calls), S6 %v, S2 %d calls; rows %d nanos, the gateway call %d",
			d.Spans[0].CostUSD, d.Spans[0].Calls, d.Spans[5].CostUSD, d.Spans[1].Calls, all, gateway)
	}
	if d.Trace.TraceID != agentTrace || d.Trace.Status != "error" {
		t.Errorf("trace %+v", d.Trace)
	}

	if len(d.Failing) != 1 {
		t.Fatalf("failing %+v", d.Failing)
	}
	if f := d.Failing[0]; f.ID != "00f067aa0ba90204" || f.Kind != "span" || f.Type != "tool" || f.Name != "execute_tool refund" ||
		f.ErrorType == "" || f.ErrorType != d.Spans[4].ErrorType || f.Depth != 1 || f.ErrorText != "refund not allowed for order 1234" {
		t.Errorf("failing[0] %+v", f)
	}
	var refund, reply *traces.TraceStep
	for i, s := range d.Steps {
		switch s.Type + " " + s.Name {
		case "tool execute_tool refund":
			refund = &d.Steps[i]
		case "generation support.reply":
			reply = &d.Steps[i]
		}
	}
	if refund == nil || refund.Errors != 1 || refund.Count != 1 || reply == nil || reply.Count != 1 || nanos(reply.CostUSD) != gateway {
		t.Errorf("steps %+v", d.Steps)
	}

	// A deleted trace keeps its rows: it opens with no span and its rows as call nodes.
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/traces/"+agentTrace, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	d = getDetail(t, srv, agentTrace, "")
	if len(d.Spans) != 0 || len(d.Calls) != 2 || d.Trace.Spans != 0 || nanos(d.Trace.CostUSD) != all {
		t.Errorf("deleted: %d spans, %d nodes, trace %+v", len(d.Spans), len(d.Calls), d.Trace)
	}
	for _, n := range d.Calls {
		if n.ParentSpanID != "" {
			t.Errorf("deleted: node under %q", n.ParentSpanID)
		}
	}
}

// stubTraceStore answers trace's spans, its stored summary and its rows from fixed values; any other trace from the
// store.
type stubTraceStore struct {
	core.Store
	trace   string
	spans   []core.SpanRecord
	summary *core.TraceSummary                           // nil: none stored
	rows    func(cursor string) ([]core.CallRow, string) // nil: the store's
	pages   int
}

func (s *stubTraceStore) TraceSpans(ctx context.Context, project, trace string) ([]core.SpanRecord, error) {
	if trace != s.trace {
		return s.Store.TraceSpans(ctx, project, trace)
	}
	return s.spans, nil
}

func (s *stubTraceStore) GetTrace(ctx context.Context, project, trace string) (*core.TraceSummary, error) {
	switch {
	case trace != s.trace:
		return s.Store.GetTrace(ctx, project, trace)
	case s.summary == nil:
		return nil, fmt.Errorf("trace %s: %w", trace, core.ErrNotFound)
	}
	return s.summary, nil
}

func (s *stubTraceStore) ListCalls(ctx context.Context, project string, f core.CallFilter) ([]core.CallRow, string, error) {
	if f.TraceID != s.trace || s.rows == nil {
		return s.Store.ListCalls(ctx, project, f)
	}
	s.pages++
	rows, next := s.rows(f.Cursor)
	return rows, next, nil
}

// detailSpanRecord is a span of trace in project demo, n-th by start.
func detailSpanRecord(trace string, n int, parent string) core.SpanRecord {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Millisecond)
	return core.SpanRecord{ID: core.NewID(), Project: "demo", TraceID: trace, SpanID: fmt.Sprintf("%016x", n+1), ParentSpanID: parent,
		Name: fmt.Sprintf("step %d", n), Type: core.SpanTypeTool, Kind: "internal", StartedAt: start, EndedAt: start.Add(time.Millisecond),
		LatencyMS: 1, Status: core.SpanStatusOK, Level: core.SpanLevelDefault, ReceivedAt: start}
}

// With no stored summary, the answer's is built from the spans and marked stale; a stored one is answered as stored.
func TestTraceDetailStale(t *testing.T) {
	const trace = "2af7651916cd43dd8448eb211c80319c"
	st := &stubTraceStore{trace: trace, spans: []core.SpanRecord{detailSpanRecord(trace, 0, ""), detailSpanRecord(trace, 1, "0000000000000001")}}
	srv := servertest.Start(t, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	d := getDetail(t, srv, trace, "")
	if !d.Trace.Stale || d.Trace.Spans != 2 || d.Trace.Name != "step 0" || len(d.Spans) != 2 {
		t.Fatalf("stale: %+v", d.Trace)
	}
	st.summary = &core.TraceSummary{TraceID: trace, Name: "stored", Spans: 2, Tags: []string{}}
	if d = getDetail(t, srv, trace, ""); d.Trace.Stale || d.Trace.Name != "stored" {
		t.Fatalf("stored: %+v", d.Trace)
	}
}

// A gateway call with no caller trace opens as a trace of that one call node; an id bobr holds nothing of is 404.
func TestTraceDetailLoneCall(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || callID == "" {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	trace := strings.ReplaceAll(callID, "-", "")
	d := getDetail(t, srv, trace, "")
	if len(d.Spans) != 0 || len(d.Calls) != 1 || d.Calls[0].ParentSpanID != "" || d.Calls[0].CallID != callID || !d.Trace.Stale ||
		d.Trace.Spans != 0 || d.Trace.Calls != 1 || len(d.Steps) != 1 || d.Steps[0].Name != "support.reply" || len(d.Failing) != 0 {
		t.Fatalf("lone call: %+v", d)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/1af7651916cd43dd8448eb211c80319c", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "trace 1af7651916cd43dd8448eb211c80319c is not stored")
}

// putSpanText stores spans and a capture of each text given, under the span's id, as task 44 keeps a span's text.
func putSpanText(t *testing.T, srv *servertest.Server, spans []core.SpanRecord, texts map[string][2]string) {
	t.Helper()
	if _, err := srv.Store.PutSpans(t.Context(), spans, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range spans {
		if text, ok := texts[s.SpanID]; ok {
			if !srv.Parts.Capturer.Capture(t.Context(), core.CallRow{CallID: s.ID, Project: "demo"}, []byte(text[0]), []byte(text[1])) {
				t.Fatal("capture refused")
			}
		}
	}
}

// text=true adds each step's input and output, cut to 2,000 characters a side, none on a sensitive step.
func TestTraceDetailText(t *testing.T) {
	srv, _ := detailRun(t)
	long := detailSpanRecord(agentTrace, 10, "b7ad6b7169203331")
	secret := detailSpanRecord(agentTrace, 11, "b7ad6b7169203331")
	long.HasText, secret.HasText, secret.Sensitive, secret.Status = true, true, true, core.SpanStatusError
	putSpanText(t, srv, []core.SpanRecord{long, secret}, map[string][2]string{
		long.SpanID:   {"short", strings.Repeat("é", 3000)},
		secret.SpanID: {"card 4242", `{"status_message":"card 4242 declined"}`},
	})

	plain := getDetail(t, srv, agentTrace, "")
	for _, s := range plain.Spans {
		if s.Input != nil || s.Output != nil {
			t.Fatalf("no text=true: span %s has text", s.Name)
		}
	}
	if len(plain.Calls) != 1 || plain.Calls[0].Input != nil || plain.Calls[0].Output != nil {
		t.Fatalf("no text=true: call nodes %+v", plain.Calls)
	}
	d := getDetail(t, srv, agentTrace, "?text=true")
	by := map[string]detailSpan{}
	for _, s := range d.Spans {
		by[s.SpanID] = s
	}
	s3 := by["00f067aa0ba90202"]
	detail := spanDetail(t, srv, srv.AdminKey, agentTrace, "00f067aa0ba90202")
	for side, got := range map[string]*string{"input": s3.Input, "output": s3.Output} {
		var a, b any
		if got == nil || json.Unmarshal([]byte(*got), &a) != nil || json.Unmarshal(detail[side], &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("S3 %s %v, want task 44's %s", side, got, detail[side])
		}
	}
	if s := by[long.SpanID]; s.Input == nil || *s.Input != "short" || s.Output == nil || *s.Output != strings.Repeat("é", 2000) {
		t.Errorf("long span: input %v, output of %d characters", s.Input, len([]rune(*s.Output)))
	}
	if s := by[secret.SpanID]; s.Input != nil || s.Output != nil {
		t.Errorf("sensitive span has text: %v %v", s.Input, s.Output)
	}
	if s2 := by["00f067aa0ba90201"]; s2.Input == nil || !strings.Contains(*s2.Input, "Where is order 1234?") {
		t.Errorf("S2 (a model call): input %v, want its row's capture", s2.Input)
	}
	if len(d.Calls) != 1 || d.Calls[0].Input == nil || !strings.Contains(*d.Calls[0].Input, "Say hi") || d.Calls[0].Output == nil {
		t.Errorf("the gateway call node: %+v, want its capture", d.Calls)
	}
	texts := map[string]string{}
	for _, f := range d.Failing {
		texts[f.ID] = f.ErrorText
	}
	if text, ok := texts[secret.SpanID]; len(d.Failing) != 2 || !ok || text != "" || texts["00f067aa0ba90204"] != "refund not allowed for order 1234" {
		t.Errorf("failing %+v", d.Failing)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace+"?text=maybe", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "text must be true or false")
}

// A failing step's error text: a model-call span's from its row, a call node's from its last row, another span's from
// its first exception; cut to 2,000 characters; none on a sensitive row or call. text=true adds a call node's text,
// none on a sensitive call, though a capture is stored under its call id.
func TestTraceDetailErrorText(t *testing.T) {
	const trace = "6af7651916cd43dd8448eb211c80319c"
	root := detailSpanRecord(trace, 0, "")
	model, secretRow, long := detailSpanRecord(trace, 1, root.SpanID), detailSpanRecord(trace, 2, root.SpanID), detailSpanRecord(trace, 3, root.SpanID)
	row := func(callID string, attempt int, msg string, sensitive bool) core.CallRow {
		id := core.NewID()
		return core.CallRow{ID: id, CallID: cmp.Or(callID, id), Attempt: attempt, Project: "demo", TraceID: trace, ParentSpanID: root.SpanID,
			StartedAt: root.StartedAt.Add(time.Duration(attempt) * time.Millisecond), Operation: "support.reply", Status: "error",
			ErrorKind: "server_error", ErrorMessage: msg, Sensitive: sensitive}
	}
	modelRow, secretModelRow := row("", 1, "vendor said no", false), row("", 1, "card 4242 declined", true)
	plain, secret := core.NewID(), core.NewID()
	rows := []core.CallRow{modelRow, secretModelRow, row(plain, 1, "first try", false), row(plain, 2, "fake vendor error 500", false),
		row(secret, 1, "card 4242 declined", true)}
	model.CallID, secretRow.CallID, long.HasText = modelRow.ID, secretModelRow.ID, true
	model.Type, secretRow.Type = core.SpanTypeGeneration, core.SpanTypeGeneration
	model.Status, secretRow.Status, long.Status = core.SpanStatusError, core.SpanStatusError, core.SpanStatusError
	st := &stubTraceStore{trace: trace, spans: []core.SpanRecord{root, model, secretRow, long},
		rows: func(string) ([]core.CallRow, string) { return rows, "" }}
	srv := servertest.Start(t, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	for id, text := range map[string][2]string{
		long.ID: {"{}", `{"exceptions":[{"message":"` + strings.Repeat("é", 2100) + `"}]}`},
		plain:   {"Say hi", "Hi"},
		secret:  {"card 4242", "declined"},
	} {
		if !srv.Parts.Capturer.Capture(t.Context(), core.CallRow{CallID: id, Project: "demo"}, []byte(text[0]), []byte(text[1])) {
			t.Fatal("capture refused")
		}
	}

	d := getDetail(t, srv, trace, "?text=true")
	nodes := map[string]traces.CallNode{}
	for _, n := range d.Calls {
		nodes[n.CallID] = n
	}
	texts := map[string]string{}
	for _, f := range d.Failing {
		texts[f.ID] = f.ErrorText
	}
	if len(d.Failing) != 5 || len(nodes) != 2 {
		t.Fatalf("failing %+v, nodes %+v", d.Failing, d.Calls)
	}
	for id, want := range map[string]string{model.SpanID: "vendor said no", secretRow.SpanID: "", long.SpanID: strings.Repeat("é", 2000),
		nodes[plain].NodeID: "fake vendor error 500", nodes[secret].NodeID: ""} {
		if got, ok := texts[id]; !ok || got != want {
			t.Errorf("error text of %s: %d characters %.40q, want %d characters %.40q", id, len([]rune(got)), got, len([]rune(want)), want)
		}
	}
	if n := nodes[plain]; n.Input == nil || *n.Input != "Say hi" || n.Output == nil || *n.Output != "Hi" {
		t.Errorf("call node text: %v %v", n.Input, n.Output)
	}
	if n := nodes[secret]; n.Input != nil || n.Output != nil {
		t.Errorf("sensitive call node has text: %v %v", n.Input, n.Output)
	}
}

// At most max_spans_per_trace spans are answered; past it the summary says truncated, a stored one too.
func TestTraceDetailMaxSpans(t *testing.T) {
	const trace = "3af7651916cd43dd8448eb211c80319c"
	st := &stubTraceStore{} // answers from the store until it names the trace
	srv := servertest.Start(t, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"observability":{"traces":{"max_spans_per_trace":3}}}}`,
		core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	spans := []core.SpanRecord{detailSpanRecord(trace, 0, "")}
	for n := 1; n < 5; n++ {
		spans = append(spans, detailSpanRecord(trace, n, "0000000000000001"))
	}
	putSpanText(t, srv, spans, nil)
	d := getDetail(t, srv, trace, "")
	if len(d.Spans) != 3 || !d.Trace.Truncated || d.Spans[0].SpanID != "0000000000000001" {
		t.Fatalf("%d spans, truncated %v", len(d.Spans), d.Trace.Truncated)
	}
	st.trace, st.spans, st.summary = trace, spans, &core.TraceSummary{TraceID: trace, Name: "stored", Spans: 5, Tags: []string{}}
	if d = getDetail(t, srv, trace, ""); len(d.Spans) != 3 || !d.Trace.Truncated || d.Trace.Stale {
		t.Fatalf("stored summary: %d spans, truncated %v, stale %v", len(d.Spans), d.Trace.Truncated, d.Trace.Stale)
	}
}

// The other limits: 50,000 rows read, error text for the first 50 failing steps, text for the first 500 steps.
func TestTraceDetailLimits(t *testing.T) {
	const trace = "4af7651916cd43dd8448eb211c80319c"
	callID := core.NewID()
	st := &stubTraceStore{trace: trace, rows: func(cursor string) ([]core.CallRow, string) {
		page := make([]core.CallRow, 500)
		for i := range page {
			page[i] = core.CallRow{ID: core.NewID(), CallID: callID, Attempt: 1, TraceID: trace, Operation: "support.reply", Status: "ok",
				StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), CostUSD: 0.000001}
		}
		return page, "more" // there is always a next page
	}}
	srv := servertest.Start(t, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	d := getDetail(t, srv, trace, "")
	if st.pages != 100 || !d.Trace.Truncated || !d.Trace.Stale || len(d.Calls) != 1 || len(d.Calls[0].Attempts) != 50000 {
		t.Fatalf("%d pages read, truncated %v, %d nodes", st.pages, d.Trace.Truncated, len(d.Calls))
	}
	st.summary = &core.TraceSummary{TraceID: trace, Name: "stored", Calls: 1, Tags: []string{}}
	if d = getDetail(t, srv, trace, ""); !d.Trace.Truncated || d.Trace.Stale {
		t.Fatalf("stored summary past the row cap: truncated %v, stale %v", d.Trace.Truncated, d.Trace.Stale)
	}

	// A root and 501 failing children, each with text: 50 error texts, 500 texts.
	const many = "5af7651916cd43dd8448eb211c80319c"
	spans := []core.SpanRecord{detailSpanRecord(many, 0, "")}
	texts := map[string][2]string{spans[0].SpanID: {"in", "out"}}
	spans[0].HasText = true
	for n := 1; n <= 501; n++ {
		s := detailSpanRecord(many, n, spans[0].SpanID)
		s.HasText, s.Status = true, core.SpanStatusError
		spans = append(spans, s)
		texts[s.SpanID] = [2]string{"in", fmt.Sprintf(`{"status_message":"failed %d"}`, n)}
	}
	putSpanText(t, srv, spans, texts)
	d = getDetail(t, srv, many, "?text=true")
	if len(d.Failing) != 501 || d.Failing[49].ErrorText != "failed 50" || d.Failing[50].ErrorText != "" {
		t.Fatalf("error texts: %d failing, 50th %+v, 51st %+v", len(d.Failing), d.Failing[49], d.Failing[50])
	}
	if d.Spans[499].Input == nil || d.Spans[500].Input != nil || d.Spans[501].Output != nil {
		t.Fatalf("texts: the 500th span %v, the 501st %v", d.Spans[499].Input, d.Spans[500].Input)
	}
}
