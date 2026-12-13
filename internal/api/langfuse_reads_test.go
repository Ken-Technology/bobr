// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/langfuse/langfusetest"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The traces of the Langfuse read tests besides agentTrace ($T) and agentTrace2.
const (
	lfSecretTrace = "3c4d5e6f708192a3b4c5d6e7f8091a2b" // agent-secret.json ($S): sensitive
	lfAgentTrace  = "5bf92f3577b34da6a3ce929d0e0e4736" // langfuse-agent.json: sess-50, production
	lfRun3Trace   = "5af7651916cd43dd8448eb211c80319c" // user-7's third run, a day later: sess-70
	lfLoopTrace   = "6af7651916cd43dd8448eb211c80319c" // an agent loop: sess-60
	lfWindow      = "fromTimestamp=2025-12-31T00:00:00Z&toTimestamp=2026-01-03T00:00:00Z"
	lfS3          = "00f067aa0ba90202"
	lfS5          = "00f067aa0ba90204"
	lfS6          = "00f067aa0ba90205"
)

// lfFixture is what lfSetup stored.
type lfFixture struct {
	srv        *servertest.Server
	read, call string // keys
	callID     string // the gateway call made inside S6
	node       string // its call node's id
}

// lfSpan is a root agent span of trace at start, n making its ids unique.
func lfSpan(trace string, n int, start time.Time) core.SpanRecord {
	return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8077-%012x", n), Project: "demo", TraceID: trace,
		SpanID: fmt.Sprintf("%016x", 0x7700+n), Name: "invoke_agent support-bot", Type: core.SpanTypeAgent, Kind: "internal",
		StartedAt: start, EndedAt: start.Add(time.Second), LatencyMS: 1000, Status: core.SpanStatusOK, Level: core.SpanLevelDefault,
		ReceivedAt: start.Add(time.Minute)}
}

// putLangfuseTraces stores spans and waits until every trace in want is summarized.
func putLangfuseTraces(t *testing.T, srv *servertest.Server, spans []core.SpanRecord, want ...string) {
	t.Helper()
	ctx := context.Background()
	if len(spans) > 0 {
		if _, err := srv.Store.PutSpans(ctx, spans, nil); err != nil {
			t.Fatal(err)
		}
	}
	srv.Settle(t)
	for deadline := time.Now().Add(30 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		missing := 0
		for _, id := range want {
			if _, err := srv.Store.GetTrace(ctx, srv.Project, id); err != nil {
				missing++
			}
		}
		if missing == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d traces not summarized after 30 seconds", missing, len(want))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// lfSetup is acceptance steps 38 and 39's setup: agent-run.json with the gateway call inside S6 (fake-a answering
// 429 once), agent-run-2.json, agent-secret.json (a sensitive operation), langfuse-agent.json, the traces of
// sess-60 and sess-70 (agent-loop.json and agent-run-3.json are not in examples/traces), a call in sess-99, and a
// code and a judge score on $T.
func lfSetup(t *testing.T) lfFixture {
	t.Helper()
	ctx := context.Background()
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	if err := srv.Parts.Registry.Refresh(ctx, srv.Project); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"agent-run.json", "agent-run-2.json", "agent-secret.json", "langfuse-agent.json"} {
		b, err := os.ReadFile("../../examples/traces/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
			t.Fatalf("post %s: %d %s", f, resp.StatusCode, body)
		}
	}
	fakeA.Script(fakevendor.Reply{Status: 429})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", sayHi, core.HeaderOperation, "support.reply",
		core.HeaderTraceParent, "00-"+agentTrace+"-"+lfS6+"-01")
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" || callID == "" {
		t.Fatalf("chat: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp, body := chat(t, srv, sayHi, core.HeaderSession, "sess-99"); resp.StatusCode != http.StatusOK {
		t.Fatalf("chat sess-99: %d %s", resp.StatusCode, body)
	}
	run3 := lfSpan(lfRun3Trace, 1, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	run3.UserID, run3.SessionID, run3.Environment, run3.Release = "user-7", "sess-70", "staging", "1.4.0"
	loop := lfSpan(lfLoopTrace, 2, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	loop.SessionID, loop.Environment = "sess-60", "staging"
	putLangfuseTraces(t, srv, []core.SpanRecord{run3, loop}, agentTrace, agentTrace2, lfSecretTrace, lfAgentTrace, lfRun3Trace, lfLoopTrace)
	if _, err := srv.Store.UpsertCallScores(ctx, srv.Parts.EvalKeys, []core.Score{
		{Project: srv.Project, TraceID: agentTrace, Name: "trace_limits", Source: core.ScoreSourceCode, State: core.StateScored, Value: lfNum(1)},
		{Project: srv.Project, TraceID: agentTrace, Name: "resolved", Source: core.ScoreSourceJudge, State: core.StateScored,
			Choice: "yes", Judge: "resolver", JudgeVersion: 1},
	}); err != nil {
		t.Fatal(err)
	}
	keys := rolesKeys(t, srv)
	return lfFixture{srv: srv, read: keys[core.RoleRead], call: keys[core.RoleCall], callID: callID,
		node: hex.EncodeToString(otel.CallSpanID(callID, 1))}
}

func lfNum(f float64) *float64 { return &f }

// lfRead sends a GET as a Langfuse client does: Basic auth with any public key and the bobr key as the password.
func lfRead(t *testing.T, srv *servertest.Server, key, path string) (*http.Response, []byte) {
	t.Helper()
	h := []string{"Authorization", ""}
	if key != "" {
		h[1] = "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-any:"+key))
	}
	return srv.Do(t, "GET", path, "", h...)
}

// lfOK is a 200 answer of path decoded into v, after it passed Langfuse's type typ.
func lfOK(t *testing.T, srv *servertest.Server, key, path, typ string, v any) {
	t.Helper()
	resp, body := lfRead(t, srv, key, path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	langfusetest.Check(t, typ, body)
	reflect.ValueOf(v).Elem().SetZero() // a reused v keeps no field of an earlier answer
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

// lfError checks an error answer in Langfuse's shape; message "" checks only the status.
func lfError(t *testing.T, resp *http.Response, body []byte, status int, message string) {
	t.Helper()
	var e map[string]string
	if err := json.Unmarshal(body, &e); err != nil || resp.StatusCode != status || len(e) != 2 || e["error"] == "" ||
		message != "" && e["message"] != message {
		t.Errorf("%s: %d %s, want %d %q in Langfuse's shape", resp.Request.URL.RequestURI(), resp.StatusCode, body, status, message)
	}
}

// lfTraceItem is a trace of an answer, as these tests read it.
type lfTraceItem struct {
	ID           string            `json:"id"`
	Name         *string           `json:"name"`
	UserID       *string           `json:"userId"`
	SessionID    *string           `json:"sessionId"`
	Tags         []string          `json:"tags"`
	Metadata     map[string]string `json:"metadata"`
	Environment  string            `json:"environment"`
	Release      *string           `json:"release"`
	Input        json.RawMessage   `json:"input"`
	Output       json.RawMessage   `json:"output"`
	TotalCost    *float64          `json:"totalCost"`
	HTMLPath     string            `json:"htmlPath"`
	Observations json.RawMessage   `json:"observations"`
	Scores       json.RawMessage   `json:"scores"`
}

type lfTraces struct {
	Data []lfTraceItem `json:"data"`
	Meta langfuse.Meta `json:"meta"`
}

func (l lfTraces) ids() []string {
	out := []string{}
	for _, t := range l.Data {
		out = append(out, t.ID)
	}
	return out
}

type lfObservations struct {
	Data []langfuse.Observation `json:"data"`
	Meta langfuse.Meta          `json:"meta"`
}

func (l lfObservations) ids() []string {
	out := []string{}
	for _, o := range l.Data {
		out = append(out, o.ID)
	}
	return out
}

func nanos(usd float64) int64 { return int64(math.Round(usd * 1e9)) }

// Acceptance step 38, the list: user-7's traces newest first in pages, the order, tags, environment and fields
// filters, and the 7-day default window.
func TestLangfuseListTraces(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	var got lfTraces
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-7&limit=2&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{lfRun3Trace, agentTrace2}) || got.Meta != (langfuse.Meta{Page: 1, Limit: 2, TotalItems: 3, TotalPages: 2}) {
		t.Errorf("page 1: %v %+v", got.ids(), got.Meta)
	}
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-7&limit=2&page=2&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{agentTrace}) || got.Meta.TotalItems != 3 || got.Meta.Page != 2 {
		t.Errorf("page 2: %v %+v", got.ids(), got.Meta)
	}
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-7&orderBy=timestamp.asc&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{agentTrace, agentTrace2, lfRun3Trace}) {
		t.Errorf("timestamp.asc: %v", got.ids())
	}
	lfOK(t, srv, fx.read, "/api/public/traces?tags=beta&tags=vip&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{agentTrace}) || got.Meta.TotalItems != 1 {
		t.Errorf("tags beta and vip: %v %+v", got.ids(), got.Meta)
	}
	lfOK(t, srv, fx.read, "/api/public/traces?environment=default&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{lfSecretTrace}) {
		t.Errorf("environment default: %v", got.ids())
	}
	lfOK(t, srv, fx.read, "/api/public/traces?environment=production&environment=staging&sessionId=sess-42&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{agentTrace2, agentTrace}) || got.Meta.TotalItems != 2 {
		t.Errorf("two environments and a session: %v %+v", got.ids(), got.Meta)
	}
	lfOK(t, srv, fx.read, "/api/public/traces?name=research-agent&release=2.0.0&"+lfWindow, "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{lfAgentTrace}) || got.Data[0].Environment != "production" {
		t.Errorf("name and release: %+v", got.Data)
	}

	_, body := lfRead(t, srv, fx.read, "/api/public/traces?userId=user-7&fields=core&"+lfWindow)
	langfusetest.Check(t, "Traces", body)
	for _, k := range []string{`"input"`, `"output"`, `"observations"`, `"scores"`, `"latency"`} {
		if strings.Contains(string(body), k) {
			t.Errorf("fields=core holds %s: %s", k, body)
		}
	}
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-7&limit=3&"+lfWindow, "Traces", &got)
	if tr := got.Data[2]; tr.ID != agentTrace || string(tr.Input) != `"Where is order 1234?"` || string(tr.Output) != `"Order 1234 ships today."` {
		t.Errorf("$T in the list: %+v", tr)
	} else {
		var ids, scores []string
		if json.Unmarshal(tr.Observations, &ids) != nil || len(ids) != 7 || json.Unmarshal(tr.Scores, &scores) != nil || len(scores) != 3 {
			t.Errorf("$T's ids: %s %s", tr.Observations, tr.Scores)
		}
	}
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-7&fields=core,io&"+lfWindow, "Traces", &got)
	if strings.Contains(string(got.Data[0].Observations), "[") || got.Data[2].Input == nil {
		t.Errorf("fields=core,io: %+v", got.Data[2])
	}

	// No from-time: the last 7 days. A trace of an hour ago is in it, one of 8 days ago is not.
	now := time.Now().UTC()
	recent, old := lfSpan("7a000000000000000000000000000001", 3, now.Add(-time.Hour)), lfSpan("7a000000000000000000000000000002", 4, now.Add(-8*24*time.Hour))
	recent.UserID, old.UserID = "user-9", "user-9"
	putLangfuseTraces(t, srv, []core.SpanRecord{recent, old}, recent.TraceID, old.TraceID)
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-9", "Traces", &got)
	if !reflect.DeepEqual(got.ids(), []string{recent.TraceID}) || got.Meta.TotalItems != 1 {
		t.Errorf("the default window: %v %+v", got.ids(), got.Meta)
	}
	lfOK(t, srv, fx.read, "/api/public/traces?userId=user-9&toTimestamp="+now.Add(-2*time.Hour).Format(time.RFC3339Nano), "Traces", &got)
	if len(got.Data) != 0 || got.Meta.TotalItems != 0 {
		t.Errorf("the 7 days before toTimestamp: %v %+v", got.ids(), got.Meta)
	}
}

// Acceptance step 38, one trace: $T's values, observations and scores; $S answers no text and no metadata.
func TestLangfuseGetTrace(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	var got lfTraceItem
	lfOK(t, srv, fx.read, "/api/public/traces/"+agentTrace, "TraceWithFullDetails", &got)
	sum, err := srv.Store.GetTrace(context.Background(), srv.Project, agentTrace)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Name != "invoke_agent support-bot" || *got.UserID != "user-7" || *got.SessionID != "sess-42" ||
		!reflect.DeepEqual(got.Tags, []string{"beta", "vip"}) || !reflect.DeepEqual(got.Metadata, map[string]string{"plan": "pro"}) ||
		got.Environment != "staging" || *got.Release != "1.4.0" || string(got.Input) != `"Where is order 1234?"` ||
		string(got.Output) != `"Order 1234 ships today."` || got.TotalCost == nil || nanos(*got.TotalCost) != nanos(sum.CostUSD) ||
		sum.CostUSD <= 0 || got.HTMLPath != "/#/traces/t/"+agentTrace {
		t.Errorf("$T: %+v (stored cost %v)", got, sum.CostUSD)
	}
	var obs []langfuse.Observation
	var scores []langfuse.ScoreV1
	if err := json.Unmarshal(got.Observations, &obs); err != nil || len(obs) != 7 {
		t.Fatalf("observations: %v %s", err, got.Observations)
	}
	if obs[0].ID != agentRoot || obs[6].ID != fx.node || obs[6].Type != "GENERATION" || string(obs[2].Input) != `{"order_id":"1234"}` {
		t.Errorf("observations: first %s, last %s %s, S3's input %s", obs[0].ID, obs[6].ID, obs[6].Type, obs[2].Input)
	}
	if err := json.Unmarshal(got.Scores, &scores); err != nil {
		t.Fatal(err)
	}
	names := map[string]langfuse.ScoreV1{}
	for _, s := range scores {
		names[s.Name] = s
	}
	if len(scores) != 3 || names["helpfulness"].Source != "API" || *names["helpfulness"].StringValue != "good" ||
		*names["helpfulness"].ObservationID != agentRoot || names["trace_limits"].Source != "EVAL" || names["trace_limits"].DataType != "NUMERIC" ||
		names["resolved"].Source != "EVAL" || names["resolved"].DataType != "CATEGORICAL" {
		t.Errorf("scores: %s", got.Scores)
	}

	_, body := lfRead(t, srv, fx.read, "/api/public/traces/"+lfSecretTrace)
	langfusetest.Check(t, "TraceWithFullDetails", body)
	var secret map[string]json.RawMessage
	// The whole text, not its digits: every text of agent-secret.json holds "secret 7731", and the body carries
	// ids, times and costs, one of which can hold 7731.
	if err := json.Unmarshal(body, &secret); err != nil || string(secret["input"]) != "null" || string(secret["output"]) != "null" ||
		secret["metadata"] != nil || strings.Contains(string(body), "secret 7731") {
		t.Errorf("$S: %s", body)
	}
	var sObs []map[string]json.RawMessage
	if err := json.Unmarshal(secret["observations"], &sObs); err != nil || len(sObs) != 4 {
		t.Fatalf("$S observations: %s", secret["observations"])
	}
	for _, o := range sObs {
		if o["metadata"] != nil || string(o["input"]) != "null" || string(o["output"]) != "null" || string(o["statusMessage"]) != "null" {
			t.Errorf("$S observation %s", o["id"])
		}
	}

	// A trace of 201 spans with text: the first 200 observations get their text, the 201st answers input null.
	const textTrace = "9a000000000000000000000000000201"
	at := time.Date(2026, 1, 1, 6, 0, 0, 0, time.UTC)
	otlpSpan := func(id, parent string, i int) map[string]any {
		start := at.Add(time.Duration(i) * time.Millisecond)
		return map[string]any{"traceId": textTrace, "spanId": id, "parentSpanId": parent, "name": "step", "kind": 1,
			"startTimeUnixNano": fmt.Sprint(start.UnixNano()), "endTimeUnixNano": fmt.Sprint(start.Add(time.Millisecond).UnixNano()),
			"attributes": []any{map[string]any{"key": "bobr.input", "value": map[string]any{"stringValue": fmt.Sprintf("step %d", i)}}}}
	}
	spans := []any{otlpSpan("9b00000000000001", "", 0)}
	for i := 1; i <= 200; i++ {
		spans = append(spans, otlpSpan(fmt.Sprintf("9c%014x", i), "9b00000000000001", i))
	}
	b, _ := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []any{map[string]any{"key": "service.name", "value": map[string]any{"stringValue": "shop-agent"}}}},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "shop-agent.tracing"}, "spans": spans}}}}})
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post 201 spans: %d %s", resp.StatusCode, body)
	}
	putLangfuseTraces(t, srv, nil, textTrace)
	var big struct {
		Observations []map[string]json.RawMessage `json:"observations"`
	}
	lfOK(t, srv, fx.read, "/api/public/traces/"+textTrace, "TraceWithFullDetails", &big)
	if len(big.Observations) != 201 {
		t.Fatalf("201 spans with text: %d observations", len(big.Observations))
	}
	in := func(i int) string { return string(big.Observations[i]["input"]) }
	if in(0) != `"step 0"` || in(199) != `"step 199"` || in(200) != "null" {
		t.Errorf("201 spans with text: inputs %s, %s and %s, want the 201st null", in(0), in(199), in(200))
	}
}

// Acceptance step 38, sessions: the list with each session's environment, one session's traces, and 404.
func TestLangfuseSessions(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	var got struct {
		Data []langfuse.Session `json:"data"`
		Meta langfuse.Meta      `json:"meta"`
	}
	lfOK(t, srv, fx.read, "/api/public/sessions?limit=50&fromTimestamp=2025-12-31T00:00:00Z", "PaginatedSessions", &got)
	envs := map[string]string{}
	for _, s := range got.Data {
		envs[s.ID] = s.Environment
		if s.ProjectID != srv.Project {
			t.Errorf("session %s: project %q", s.ID, s.ProjectID)
		}
	}
	for _, id := range []string{"sess-42", "sess-50", "sess-60", "sess-70", "sess-99"} {
		if _, ok := envs[id]; !ok {
			t.Errorf("sessions %v: %s missing", envs, id)
		}
	}
	if envs["sess-99"] != "default" || envs["sess-50"] != "production" || envs["sess-42"] != "staging" ||
		got.Meta.TotalItems != int64(len(got.Data)) || got.Data[0].ID != "sess-99" {
		t.Errorf("sessions %v, meta %+v, first %s", envs, got.Meta, got.Data[0].ID)
	}
	lfOK(t, srv, fx.read, "/api/public/sessions?limit=2&page=2&fromTimestamp=2025-12-31T00:00:00Z", "PaginatedSessions", &got)
	if len(got.Data) != 2 || got.Meta.Page != 2 || got.Meta.TotalItems != int64(len(envs)) {
		t.Errorf("page 2: %+v", got)
	}
	lfOK(t, srv, fx.read, "/api/public/sessions?environment=production&fromTimestamp=2025-12-31T00:00:00Z", "PaginatedSessions", &got)
	if len(got.Data) != 1 || got.Data[0].ID != "sess-50" {
		t.Errorf("production: %+v", got.Data)
	}
	lfOK(t, srv, fx.read, "/api/public/sessions", "PaginatedSessions", &got)
	if len(got.Data) != 1 || got.Data[0].ID != "sess-99" {
		t.Errorf("the default window: %+v", got.Data)
	}

	var one struct {
		ID          string        `json:"id"`
		Environment string        `json:"environment"`
		Traces      []lfTraceItem `json:"traces"`
	}
	lfOK(t, srv, fx.read, "/api/public/sessions/sess-42", "SessionWithTraces", &one)
	if one.ID != "sess-42" || one.Environment != "staging" || len(one.Traces) != 2 || one.Traces[0].ID != agentTrace ||
		one.Traces[1].ID != agentTrace2 || one.Traces[0].Input != nil || one.Traces[0].Observations != nil {
		t.Errorf("sess-42: %+v", one)
	}
	resp, body := lfRead(t, srv, fx.read, "/api/public/sessions/nope")
	lfError(t, resp, body, http.StatusNotFound, "Session not found within authorized project")
	resp, body = lfRead(t, srv, fx.read, "/api/public/sessions/"+strings.Repeat("s", 257))
	lfError(t, resp, body, http.StatusNotFound, "Session not found within authorized project")
	resp, body = lfRead(t, srv, fx.read, "/api/public/sessions/%ff")
	lfError(t, resp, body, http.StatusNotFound, "Session not found within authorized project")
}

// Acceptance step 39, the list: by trace and type, pages, the parent filter, and the 200-trace limit without traceId.
func TestLangfuseObservations(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	var got lfObservations
	lfOK(t, srv, fx.read, "/api/public/observations?traceId="+agentTrace+"&type=TOOL", "ObservationsViews", &got)
	if !reflect.DeepEqual(got.ids(), []string{lfS3, lfS5}) || got.Data[1].Level != "ERROR" || got.Data[0].Level != "DEFAULT" {
		t.Errorf("TOOL: %v %+v", got.ids(), got.Data)
	}
	seen := map[string]bool{}
	for page, want := range []int{3, 3, 1} {
		lfOK(t, srv, fx.read, fmt.Sprintf("/api/public/observations?traceId=%s&limit=3&page=%d", agentTrace, page+1), "ObservationsViews", &got)
		if len(got.Data) != want || got.Meta.TotalItems != 7 || got.Meta.TotalPages != 3 {
			t.Errorf("page %d: %v %+v", page+1, got.ids(), got.Meta)
		}
		for _, id := range got.ids() {
			seen[id] = true
		}
	}
	if len(seen) != 7 {
		t.Errorf("pages 1 to 3: %d distinct ids, want 7", len(seen))
	}
	lfOK(t, srv, fx.read, "/api/public/observations?traceId="+agentTrace+"&parentObservationId="+lfS6, "ObservationsViews", &got)
	if !reflect.DeepEqual(got.ids(), []string{fx.node}) {
		t.Errorf("under S6: %v", got.ids())
	}
	lfOK(t, srv, fx.read, "/api/public/observations?traceId="+agentTrace+"&level=ERROR&name=execute_tool%20refund", "ObservationsViews", &got)
	if !reflect.DeepEqual(got.ids(), []string{lfS5}) {
		t.Errorf("level ERROR and a name: %v", got.ids())
	}
	lfOK(t, srv, fx.read, "/api/public/observations?traceId=ffffffffffffffffffffffffffffffff", "ObservationsViews", &got)
	if len(got.Data) != 0 || got.Meta.TotalItems != 0 {
		t.Errorf("an unknown trace: %+v", got)
	}
	lfOK(t, srv, fx.read, "/api/public/observations?traceId=%ff", "ObservationsViews", &got)
	if len(got.Data) != 0 || got.Meta.TotalItems != 0 {
		t.Errorf("a trace id that is not UTF-8: %+v", got)
	}
	lfOK(t, srv, fx.read, "/api/public/observations?userId=user-7&type=TOOL&fromStartTime=2025-12-31T00:00:00Z&toStartTime=2026-01-03T00:00:00Z",
		"ObservationsViews", &got)
	if len(got.Data) != 3 || got.Meta.TotalItems != 3 {
		t.Errorf("user-7's tools over a window: %v", got.ids())
	}

	var many []core.SpanRecord
	day := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = fmt.Sprintf("8a%030x", i+1)
		many = append(many, lfSpan(ids[i], 100+i, day.Add(time.Duration(i)*time.Minute)))
	}
	putLangfuseTraces(t, srv, many, ids...)
	resp, body := lfRead(t, srv, fx.read, "/api/public/observations?fromStartTime=2025-06-01T00:00:00Z&toStartTime=2025-06-02T00:00:00Z")
	lfError(t, resp, body, http.StatusBadRequest, "narrow the time range or set traceId: observations without traceId read at most 200 traces")
	lfOK(t, srv, fx.read, "/api/public/observations?fromStartTime=2025-06-01T00:00:00Z&toStartTime=2025-06-01T03:20:00Z&limit=100&page=2",
		"ObservationsViews", &got)
	if got.Meta.TotalItems != 200 || len(got.Data) != 100 {
		t.Errorf("200 traces: %+v", got.Meta)
	}
}

// Acceptance step 39, one: the gateway call's node, a span with its text, and 404s.
func TestLangfuseGetObservation(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	var node langfuse.Observation
	lfOK(t, srv, fx.read, "/api/public/observations/"+fx.node, "ObservationsViewSingle", &node)
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?trace_id="+agentTrace, "")
	var rows struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &rows); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("calls: %d %s", resp.StatusCode, body)
	}
	var cost int64
	for _, r := range rows.Calls {
		if r.CallID == fx.callID {
			cost += nanos(r.CostUSD)
		}
	}
	var attempts []map[string]any
	b, _ := json.Marshal(node.Metadata["bobr.attempts"])
	_ = json.Unmarshal(b, &attempts)
	if node.Type != "GENERATION" || *node.Name != "support.reply" || *node.ParentObservationID != lfS6 || cost <= 0 ||
		nanos(*node.CalculatedTotalCost) != cost || len(attempts) != 2 || attempts[0]["vendor"] != "fake-a" || attempts[1]["vendor"] != "fake-b" ||
		node.Metadata["bobr.call_id"] != fx.callID || *node.TraceID != agentTrace {
		t.Errorf("the node: %+v, cost %d nanos, attempts %v", node, cost, attempts)
	}
	var s3 langfuse.Observation
	lfOK(t, srv, fx.read, "/api/public/observations/"+lfS3, "ObservationsViewSingle", &s3)
	if string(s3.Input) != `{"order_id":"1234"}` || string(s3.Output) != `{"status":"shipped"}` || s3.Type != "TOOL" {
		t.Errorf("S3: input %s, output %s", s3.Input, s3.Output)
	}
	var s5 langfuse.Observation
	lfOK(t, srv, fx.read, "/api/public/observations/"+lfS5, "ObservationsViewSingle", &s5)
	if s5.StatusMessage == nil || *s5.StatusMessage == "" || s5.Level != "ERROR" {
		t.Errorf("S5: status %v, level %s", s5.StatusMessage, s5.Level)
	}
	for _, id := range []string{"ffffffffffffffff", "00F067AA0BA90202", "nope"} {
		resp, body := lfRead(t, srv, fx.read, "/api/public/observations/"+id)
		lfError(t, resp, body, http.StatusNotFound, "Observation "+id+" not found within authorized project")
	}
}

// Acceptance step 41: auth, the 404, and every limit and refused parameter.
func TestLangfuseReadErrors(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	resp, body := lfRead(t, srv, "", "/api/public/traces")
	lfError(t, resp, body, http.StatusUnauthorized, "")
	resp, body = lfRead(t, srv, keys[core.RoleCall], "/api/public/traces")
	lfError(t, resp, body, http.StatusForbidden, "")
	resp, body = lfRead(t, srv, keys[core.RoleRead], "/api/public/traces/ffffffffffffffffffffffffffffffff")
	lfError(t, resp, body, http.StatusNotFound, "Trace ffffffffffffffffffffffffffffffff not found within authorized project")
	resp, body = lfRead(t, srv, keys[core.RoleRead], "/api/public/traces/not-a-trace")
	lfError(t, resp, body, http.StatusNotFound, "Trace not-a-trace not found within authorized project")
	for path, msg := range map[string]string{
		"/api/public/traces?limit=101":          "limit must be from 1 to 100",
		"/api/public/traces?limit=0":            "limit must be from 1 to 100",
		"/api/public/traces?page=0":             "page must be an integer from 1",
		"/api/public/traces?page=2001&limit=50": "page times limit is at most 100000: narrow the time range",
		// page × limit wraps to 84 in 64 bits: still refused, never a negative skip
		"/api/public/traces?page=184467440737095517&limit=100":                                   "page times limit is at most 100000: narrow the time range",
		"/api/public/observations?page=184467440737095517&limit=100":                             "page times limit is at most 100000: narrow the time range",
		"/api/public/sessions?page=184467440737095517&limit=100":                                 "page times limit is at most 100000: narrow the time range",
		"/api/public/traces?orderBy=name":                                                        "orderBy must be timestamp.asc or timestamp.desc",
		"/api/public/traces?fields=all":                                                          "fields takes core, io, scores, observations and metrics",
		"/api/public/traces?version=1":                                                           "version is not a trace filter in bobr: filter by release",
		"/api/public/traces?filter=[]":                                                           "filter is answered on /api/public/v2/observations only",
		"/api/public/traces/" + agentTrace + "?filter=[]":                                        "filter is answered on /api/public/v2/observations only",
		"/api/public/observations?level=info":                                                    "level must be DEBUG, DEFAULT, WARNING or ERROR",
		"/api/public/traces?fromTimestamp=yesterday":                                             "fromTimestamp must be an ISO 8601 date-time",
		"/api/public/observations?toStartTime=2026-13-01":                                        "toStartTime must be an ISO 8601 date-time",
		"/api/public/sessions?page=1&limit=x":                                                    "limit must be from 1 to 100",
		"/api/public/sessions?environment=Prod":                                                  "environment must be lowercase letters, digits, - and _",
		"/api/public/traces?userId=a%22b":                                                        "userId must not hold a double quote, a backslash or a line break",
		"/api/public/traces?fromTimestamp=2026-01-02T00:00:00Z&toTimestamp=2026-01-01T00:00:00Z": "fromTimestamp must be before toTimestamp",
		"/api/public/traces?fromTimestamp=2024-01-01T00:00:00Z&toTimestamp=2026-01-01T00:00:00Z": "",
	} {
		resp, body := lfRead(t, srv, keys[core.RoleRead], path)
		lfError(t, resp, body, http.StatusBadRequest, msg)
	}
	resp, body = lfRead(t, srv, keys[core.RoleRead], "/api/public/traces?page=2000&limit=50")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("page 2000 of 50: %d %s, want 200", resp.StatusCode, body)
	}
}

// A trace of another project is 404 on every one-item route and absent from every list.
func TestLangfuseReadsOnlyProject(t *testing.T) {
	fx := lfSetup(t)
	srv := fx.srv
	other := otherProjectKey(t, srv)
	resp, body := lfRead(t, srv, other, "/api/public/traces/"+agentTrace)
	lfError(t, resp, body, http.StatusNotFound, "Trace "+agentTrace+" not found within authorized project")
	resp, body = lfRead(t, srv, other, "/api/public/observations/"+lfS3)
	lfError(t, resp, body, http.StatusNotFound, "Observation "+lfS3+" not found within authorized project")
	resp, body = lfRead(t, srv, other, "/api/public/observations/"+fx.node)
	lfError(t, resp, body, http.StatusNotFound, "Observation "+fx.node+" not found within authorized project")
	resp, body = lfRead(t, srv, other, "/api/public/sessions/sess-42")
	lfError(t, resp, body, http.StatusNotFound, "Session not found within authorized project")
	for _, path := range []string{"/api/public/traces?" + lfWindow, "/api/public/observations?traceId=" + agentTrace,
		"/api/public/observations?fromStartTime=2025-12-31T00:00:00Z&toStartTime=2026-01-03T00:00:00Z",
		"/api/public/sessions?fromTimestamp=2025-12-31T00:00:00Z"} {
		resp, body := lfRead(t, srv, other, path)
		var page struct {
			Data []json.RawMessage `json:"data"`
			Meta langfuse.Meta     `json:"meta"`
		}
		if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != http.StatusOK || len(page.Data) != 0 || page.Meta.TotalItems != 0 {
			t.Errorf("%s with the other project's key: %d %s", path, resp.StatusCode, body)
		}
	}
	// The same lists with this project's key hold them.
	var got lfTraces
	lfOK(t, srv, fx.read, "/api/public/traces?"+lfWindow, "Traces", &got)
	if !slices.Contains(got.ids(), agentTrace) {
		t.Errorf("this project's list: %v", got.ids())
	}
}
