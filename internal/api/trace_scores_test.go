// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The spans of agent-run.json the score tests use: the root, its first model call and a tool span.
const (
	agentRoot = "b7ad6b7169203331"
	agentChat = "00f067aa0ba90201"
	agentTool = "00f067aa0ba90202"
)

// otlpExport is an OTLP JSON export of shop-agent with the given spans, each a JSON object.
func otlpExport(spans ...string) string {
	return `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"shop-agent"}}]},` +
		`"scopeSpans":[{"scope":{"name":"test"},"spans":[` + strings.Join(spans, ",") + `]}]}]}`
}

// otlpStep is one internal span that started a minute ago, with bobr.sensitive when sensitive.
func otlpStep(trace, span string, sensitive bool) string {
	start := time.Now().Add(-time.Minute)
	attrs := `{"key":"app.step","value":{"stringValue":"lookup"}}`
	if sensitive {
		attrs += `,{"key":"bobr.sensitive","value":{"boolValue":true}}`
	}
	return fmt.Sprintf(`{"traceId":%q,"spanId":%q,"name":"step","kind":1,"startTimeUnixNano":"%d","endTimeUnixNano":"%d",`+
		`"attributes":[%s],"status":{}}`, trace, span, start.UnixNano(), start.Add(time.Second).UnixNano(), attrs)
}

func postOTLP(t *testing.T, srv *servertest.Server, body string) {
	t.Helper()
	if resp, got := srv.Do(t, "POST", "/otlp/v1/traces", body); resp.StatusCode != http.StatusOK {
		t.Fatalf("post spans: %d %s", resp.StatusCode, got)
	}
}

// targetScores lists path's scores with key, or fails the test.
func targetScores(t *testing.T, srv *servertest.Server, key, path string) []core.Score {
	t.Helper()
	resp, got := srv.Do(t, "GET", path, "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, got)
	}
	var out struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal(got, &out); err != nil || out.Scores == nil {
		t.Fatalf("GET %s: %v: %s", path, err, got)
	}
	return out.Scores
}

func scoreNames(scores []core.Score) string {
	out := make([]string, len(scores))
	for i, sc := range scores {
		out[i] = sc.Name
	}
	return strings.Join(out, ",")
}

// agentCall is the call id of agent-run.json's first model call, from its stored span.
func agentCall(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	for _, s := range traceSpansOf(t, srv, agentTrace) {
		if s.SpanID == agentChat && core.ValidID(s.CallID) {
			return s.CallID
		}
	}
	t.Fatal("the chat span holds no call id")
	return ""
}

func traceSpansOf(t *testing.T, srv *servertest.Server, trace string) []core.SpanRecord {
	t.Helper()
	spans, err := srv.Store.TraceSpans(t.Context(), srv.Project, trace)
	if err != nil {
		t.Fatal(err)
	}
	return spans
}

func TestPostScoresNewTargets(t *testing.T) {
	srv := servertest.Start(t)
	key := rolesKeys(t, srv)[core.RoleCall]
	trace := "4bf92f3577b34da6a3ce929d0e0e4736"
	got := postScoresOK(t, srv, key, `{"scores":[`+
		`{"trace_id":"`+trace+`","name":"resolved","value":1},`+
		`{"trace_id":"`+trace+`","span_id":"00f067aa0ba902b7","name":"correct","choice":"yes"},`+
		`{"session_id":"s1","name":"satisfied","value":0.5}]}`)
	if len(got) != 3 || got[0].TraceID != trace || got[0].SpanID != "" || got[1].TraceID != trace ||
		got[1].SpanID != "00f067aa0ba902b7" || got[1].CallID != "" || got[1].Choice != "yes" || got[2].SessionID != "s1" ||
		got[2].TraceID != "" || got[0].Source != core.ScoreSourceFeedback || got[2].State != core.StateScored {
		t.Fatalf("answered: %+v", got)
	}
	for _, sc := range got {
		if !core.ValidID(sc.ID) || sc.CreatedAt.IsZero() {
			t.Fatalf("not stored: %+v", sc)
		}
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/traces/"+trace+"/scores"); scoreNames(list) != "resolved,correct" {
		t.Fatalf("the trace's list: %+v", list)
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/sessions/s1/scores"); scoreNames(list) != "satisfied" ||
		list[0].SessionID != "s1" {
		t.Fatalf("the session's list: %+v", list)
	}
}

func TestPostScoresTargetChecks(t *testing.T) {
	srv := servertest.Start(t)
	key := rolesKeys(t, srv)[core.RoleCall]
	trace := "4bf92f3577b34da6a3ce929d0e0e4736"
	one := func(target string) string { return `{"scores":[{` + target + `"name":"correct","value":1}]}` }
	for _, c := range []struct{ body, want string }{
		{one(``), "scores[0]: set call_id, trace_id or session_id"},
		{one(`"call_id":"` + core.NewID() + `","trace_id":"` + trace + `",`), "scores[0]: set one of call_id, trace_id and session_id"},
		{one(`"session_id":"s1","span_id":"00f067aa0ba902b7",`), "scores[0]: span_id needs trace_id"},
		{one(`"trace_id":"` + trace[:31] + `",`), "scores[0]: trace_id must be 32 lowercase hex characters, not all zeros"},
		{one(`"trace_id":"` + trace + `","span_id":"00F067AA0BA902B7",`), "scores[0]: span_id must be 16 lowercase hex characters, not all zeros"},
		{one(`"trace_id":"` + strings.Repeat("0", 32) + `",`), "scores[0]: trace_id must be 32 lowercase hex characters, not all zeros"},
		{one(`"session_id":"` + strings.Repeat("s", 257) + `",`),
			"scores[0]: session_id must be at most 256 bytes of valid UTF-8, with no control characters"},
		{`{"scores":[{"trace_id":"` + trace + `","name":"correct","value":1},{"session_id":"s1","name":"Bad Name","value":1}]}`,
			"scores[1]: name must be"},
	} {
		resp, body := srv.Do(t, "POST", "/v1/scores", c.body, "Authorization", "Bearer "+key)
		msg, _ := at(decode(t, body), "error", "message").(string)
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" || !strings.HasPrefix(msg, c.want) {
			t.Errorf("want 400 %q: %d %s", c.want, resp.StatusCode, body)
		}
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/traces/"+trace+"/scores"); len(list) != 0 {
		t.Fatalf("a refused request stored %+v", list)
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/sessions/s1/scores"); len(list) != 0 {
		t.Fatalf("a refused request stored %+v", list)
	}
	// A session id of exactly 256 bytes is fine.
	postScoresOK(t, srv, key, one(`"session_id":"`+strings.Repeat("s", 256)+`",`))
}

// A score on a span that became a ledger row gets the row's call id, so the call's own list shows it.
func TestPostScoresSpanOfModelCall(t *testing.T) {
	srv := postAgentRun(t)
	call := agentCall(t, srv)
	got := postScoresOK(t, srv, srv.AdminKey, `{"scores":[{"trace_id":"`+agentTrace+`","span_id":"`+agentChat+`","name":"correct","value":0}]}`)
	if len(got) != 1 || got[0].CallID != call || got[0].TraceID != agentTrace || got[0].SpanID != agentChat {
		t.Fatalf("answered: %+v, want call %s", got, call)
	}
	list := callScores(t, srv, srv.AdminKey, call)
	if len(list) != 1 || list[0].ID != got[0].ID || list[0].SpanID != agentChat {
		t.Fatalf("the call's list: %+v", list)
	}
}

// Security rule: a comment is stored only on a target bobr holds and knows is not sensitive; the score is
// stored either way.
func TestCommentDroppedOnSensitiveTarget(t *testing.T) {
	srv := postAgentRun(t)
	sensitiveTrace, zdrTrace := "5bf92f3577b34da6a3ce929d0e0e4736", "6bf92f3577b34da6a3ce929d0e0e4736"
	postOTLP(t, srv, otlpExport(otlpStep(sensitiveTrace, "1000000000000001", true), otlpStep(sensitiveTrace, "1000000000000002", false)))
	resp, body := srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{
		"external_id": "zdr-trace", "trace_id": zdrTrace, "privacy": "zdr"})))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, body)
	}
	for _, c := range []struct {
		name, target string
		keep         bool
	}{
		{"sensitive_trace", `"trace_id":"` + sensitiveTrace + `"`, false},
		{"zdr_trace", `"trace_id":"` + zdrTrace + `"`, false},
		{"unknown_trace", `"trace_id":"7bf92f3577b34da6a3ce929d0e0e4736"`, false},
		{"sensitive_span", `"trace_id":"` + sensitiveTrace + `","span_id":"1000000000000001"`, false},
		{"unknown_span", `"trace_id":"` + agentTrace + `","span_id":"1000000000000009"`, false},
		{"unknown_session", `"session_id":"sess-42"`, false}, // GetSession is not built yet (task 48), so every session is unknown
		{"plain_trace", `"trace_id":"` + agentTrace + `"`, true},
		{"plain_span", `"trace_id":"` + agentTrace + `","span_id":"` + agentTool + `"`, true},
		{"plain_model_span", `"trace_id":"` + agentTrace + `","span_id":"` + agentChat + `"`, true},
	} {
		got := postScoresOK(t, srv, srv.AdminKey, `{"scores":[{`+c.target+`,"name":"`+c.name+`","value":1,"comment":"private words"}]}`)
		if len(got) != 1 || !core.ValidID(got[0].ID) {
			t.Fatalf("%s: not stored: %+v", c.name, got)
		}
		if kept := got[0].Comment == "private words"; kept != c.keep {
			t.Errorf("%s: comment %q, want kept %v", c.name, got[0].Comment, c.keep)
		}
	}
	for _, path := range []string{"/admin/v1/traces/" + sensitiveTrace + "/scores", "/admin/v1/traces/" + zdrTrace + "/scores",
		"/admin/v1/sessions/sess-42/scores"} {
		list := targetScores(t, srv, srv.AdminKey, path)
		if len(list) == 0 {
			t.Fatalf("%s: no score stored", path)
		}
		for _, sc := range list {
			if sc.Comment != "" {
				t.Fatalf("%s: listed %+v", path, sc)
			}
		}
	}

	// A model-call span whose call fails the call rule keeps no comment, though the span itself is plain:
	// here its operation becomes sensitive after the span was stored. A tool span of the trace is not a
	// call, so it still keeps its comment.
	rows, _, err := srv.Store.ListCalls(t.Context(), srv.Project, core.CallFilter{CallID: agentCall(t, srv), Limit: 1})
	if err != nil || len(rows) != 1 {
		t.Fatalf("the chat span's row: %v %+v", err, rows)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/"+rows[0].Operation,
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1"},"sensitive":true}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mark %s sensitive: %d %s", rows[0].Operation, resp.StatusCode, body)
	}
	for _, c := range []struct {
		span string
		keep bool
	}{{agentChat, false}, {agentTool, true}} {
		got := postScoresOK(t, srv, srv.AdminKey, `{"scores":[{"trace_id":"`+agentTrace+`","span_id":"`+c.span+
			`","name":"after_sensitive","value":1,"comment":"private words"}]}`)
		if len(got) != 1 || (got[0].Comment == "private words") != c.keep {
			t.Errorf("span %s: %+v, want the comment kept %v", c.span, got, c.keep)
		}
	}
}

// Security rule: a trace score posted right after a sensitive gateway call of the trace, while the call's
// row still waits in the ledger, keeps no comment. The rule flushes the ledger before it reads the trace.
func TestTraceCommentSeesUnflushedCall(t *testing.T) {
	var ledger *heldLedger // ab_outcomes_test.go's
	srv, _ := nativeStart(t, func(p *api.Parts) {
		ledger = &heldLedger{Ledger: p.Ledger}
		p.Ledger = ledger
	})
	trace := "8bf92f3577b34da6a3ce929d0e0e4736"
	postOTLP(t, srv, otlpExport(otlpStep(trace, "1000000000000001", false)))
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"sensitive":true}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mark sensitive: %d %s", resp.StatusCode, body)
	}
	nativeCallOK(t, srv, nativeBody("support.reply", "", ""), core.HeaderTraceParent, "00-"+trace+"-00f067aa0ba90205-01")
	ledger.mu.Lock()
	held := len(ledger.rows)
	ledger.mu.Unlock()
	if held == 0 {
		t.Fatal("the call's row was not held")
	}
	// srv.Do would flush the ledger first, so post the score without it.
	req, err := http.NewRequest("POST", srv.URL+"/v1/scores",
		strings.NewReader(`{"scores":[{"trace_id":"`+trace+`","name":"resolved","value":1,"comment":"private words"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	raw, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Body.Close()
	var got struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.NewDecoder(raw.Body).Decode(&got); err != nil || raw.StatusCode != http.StatusOK || len(got.Scores) != 1 {
		t.Fatalf("post scores: %d %v %+v", raw.StatusCode, err, got)
	}
	if got.Scores[0].Comment != "" {
		t.Fatalf("a trace with a sensitive call kept the comment %q", got.Scores[0].Comment)
	}
}

// Limit: the trace rule reads at most 500 rows, so a trace with 500 rows or more keeps no comment, and
// one with 499 plain rows keeps it.
func TestTraceCommentRowLimit(t *testing.T) {
	srv := servertest.Start(t)
	at := time.Now().UTC().Add(-time.Hour)
	for _, c := range []struct {
		trace string
		rows  int
		keep  bool
	}{{"9af92f3577b34da6a3ce929d0e0e4736", 499, true}, {"9bf92f3577b34da6a3ce929d0e0e4736", 500, false}} {
		rows := make([]core.CallRow, c.rows)
		for i := range rows {
			rows[i] = exportRow(at, "fake-a", 0)
			rows[i].TraceID = c.trace
		}
		exportInsert(t, srv, rows)
		got := postScoresOK(t, srv, srv.AdminKey, `{"scores":[{"trace_id":"`+c.trace+`","name":"resolved","value":1,"comment":"plain words"}]}`)
		if len(got) != 1 || (got[0].Comment == "plain words") != c.keep {
			t.Errorf("a trace of %d rows: %+v, want the comment kept %v", c.rows, got, c.keep)
		}
	}
}

func TestListTraceScores(t *testing.T) {
	srv := postAgentRun(t)
	keys := rolesKeys(t, srv)
	call := agentCall(t, srv)
	postScoresOK(t, srv, keys[core.RoleCall], `{"scores":[`+
		`{"trace_id":"`+agentTrace+`","name":"resolved","value":1},`+
		`{"trace_id":"`+agentTrace+`","span_id":"`+agentTool+`","name":"tool_ok","value":1},`+
		`{"call_id":"`+call+`","name":"user_rating","value":1},`+
		`{"trace_id":"0af7651916cd43dd8448eb211c80319d","name":"other_trace","value":1}]}`)
	path := "/admin/v1/traces/" + agentTrace + "/scores"
	// The root span's gen_ai.evaluation.result event was imported when the spans were stored.
	if list := targetScores(t, srv, keys[core.RoleRead], path); scoreNames(list) != "helpfulness,resolved,tool_ok,user_rating" {
		t.Fatalf("the trace's list: %s", scoreNames(list))
	}
	if list := targetScores(t, srv, keys[core.RoleRead], path+"?span="+agentTool); scoreNames(list) != "tool_ok" {
		t.Fatalf("the tool span's list: %s", scoreNames(list))
	}
	if list := targetScores(t, srv, keys[core.RoleRead], path+"?span="+agentChat); scoreNames(list) != "user_rating" {
		t.Fatalf("the model span's list: %s", scoreNames(list))
	}
	if list := targetScores(t, srv, keys[core.RoleRead], path+"?span="+agentRoot); scoreNames(list) != "helpfulness" ||
		list[0].Source != core.ScoreSourceImported {
		t.Fatalf("the root span's list: %+v", list)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace[:31]+"/scores", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
	resp, body = srv.Do(t, "GET", path+"?span=B7AD6B7169203331", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "span_id must be 16 lowercase hex characters, not all zeros")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/7bf92f3577b34da6a3ce929d0e0e4736/scores", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"scores":[]}` {
		t.Fatalf("an unknown trace: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", path, "", "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}

func TestListSessionScores(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	postScoresOK(t, srv, keys[core.RoleCall], `{"scores":[{"session_id":"s1","name":"satisfied","value":1},`+
		`{"session_id":"s1","name":"resolved","choice":"yes"},{"session_id":"s2","name":"satisfied","value":0}]}`)
	if list := targetScores(t, srv, keys[core.RoleRead], "/admin/v1/sessions/s1/scores"); scoreNames(list) != "satisfied,resolved" {
		t.Fatalf("s1: %+v", list)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/sessions/s3/scores", "")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"scores":[]}` {
		t.Fatalf("an unknown session: %d %s", resp.StatusCode, body)
	}
}
