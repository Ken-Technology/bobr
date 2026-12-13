// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The traces of session sess-42.
const (
	sessTrace1 = "4a000000000000000000000000000001"
	sessTrace2 = "4a000000000000000000000000000002"
)

// sessFixture is what sessionsSetup stored.
type sessFixture struct {
	t1, t2     core.TraceSummary
	rootID     string         // the record id of T1's root span: its text's capture id
	chat       []core.CallRow // the rows of the chat call of session sess-99
	since      time.Time      // an hour before the setup
	otelCallID string         // the call id of T1's model-call row, which has no parent span
}

// sessSpanAt is a span of trace traceID in project demo, n making its ids unique, from start for ms milliseconds.
func sessSpanAt(traceID string, n int, parent string, start time.Time, ms int) core.SpanRecord {
	return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8004-%012x", n), Project: "demo", TraceID: traceID,
		SpanID: fmt.Sprintf("%016x", 0x4a00+n), ParentSpanID: parent, Name: "invoke_agent support-bot", Type: core.SpanTypeAgent,
		Kind: "internal", StartedAt: start, EndedAt: start.Add(time.Duration(ms) * time.Millisecond), LatencyMS: int64(ms),
		Status: core.SpanStatusOK, Level: core.SpanLevelDefault, ReceivedAt: start.Add(time.Minute)}
}

// sessCallRow is a priced ledger row of call n in session session and trace traceID, made inside span parent.
func sessCallRow(n int, session, traceID, parent string, start time.Time, cost float64) core.CallRow {
	id := fmt.Sprintf("0190a000-0000-7000-8004-%012x", 0x100000+n)
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: start, Operation: "support.reply",
		Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: "ok", CostUSD: cost, CostSource: core.CostPriceTable,
		LatencyMS: 100, TraceID: traceID, ParentSpanID: parent, SessionID: session, CacheStatus: core.CacheOff,
		Lane: core.LaneSync, Payer: core.PayerOperator, Source: "gateway"}
}

// putSummarized stores spans and rows and waits until every trace in want is summarized.
func putSummarized(t *testing.T, srv *servertest.Server, spans []core.SpanRecord, rows []core.CallRow, want ...string) {
	t.Helper()
	ctx := context.Background()
	if _, err := srv.Store.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	if len(rows) > 0 {
		if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
			t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		missing := 0
		for _, id := range want {
			if _, err := srv.Store.GetTrace(ctx, "demo", id); err != nil {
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

// sessionsSetup is acceptance steps 8 and 9's setup: T1 and T2 of session sess-42 and user user-7 (T1 with a
// failed span, and a model-call span with no parent span whose otel row has none either; T2 later, with a gateway
// row made inside it), and one chat call with X-Bobr-Session: sess-99 and no traceparent.
func sessionsSetup(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, sessFixture) {
	t.Helper()
	srv, _ := slice(t, tweaks...)
	now := time.Now().UTC().Truncate(time.Millisecond)
	root1 := sessSpanAt(sessTrace1, 1, "", now.Add(-10*time.Minute), 2000)
	root1.SessionID, root1.UserID, root1.HasText = "sess-42", "user-7", true
	failed := sessSpanAt(sessTrace1, 2, root1.SpanID, root1.StartedAt.Add(100*time.Millisecond), 200)
	failed.Status, failed.Type = core.SpanStatusError, core.SpanTypeTool
	model := sessSpanAt(sessTrace1, 3, "", root1.StartedAt.Add(400*time.Millisecond), 300)
	model.Type, model.Model = core.SpanTypeGeneration, "small-1"
	otel := sessCallRow(1, "sess-42", sessTrace1, "", model.StartedAt, 0.000123456)
	otel.Source, otel.LatencyMS = "otel", 300
	model.CallID = otel.CallID
	model.ID = otel.CallID
	root2 := sessSpanAt(sessTrace2, 4, "", now.Add(-5*time.Minute), 1000)
	root2.SessionID, root2.UserID = "sess-42", "user-7"
	inT2 := sessCallRow(2, "sess-42", sessTrace2, root2.SpanID, root2.StartedAt.Add(100*time.Millisecond), 0.00005)
	putSummarized(t, srv, []core.SpanRecord{root1, failed, model, root2}, []core.CallRow{otel, inT2}, sessTrace1, sessTrace2)

	resp, body := chat(t, srv, sayHi, core.HeaderSession, "sess-99")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	fx := sessFixture{rootID: root1.ID, chat: rowsOf(t, srv, resp), since: now.Add(-time.Hour), otelCallID: otel.CallID}
	for _, row := range fx.chat {
		if row.SessionID != "sess-99" || row.ParentSpanID != "" {
			t.Fatalf("the chat row: %+v", row)
		}
	}
	ctx := context.Background()
	for _, tr := range []struct {
		id  string
		dst *core.TraceSummary
	}{{sessTrace1, &fx.t1}, {sessTrace2, &fx.t2}} {
		got, err := srv.Store.GetTrace(ctx, "demo", tr.id)
		if err != nil {
			t.Fatal(err)
		}
		*tr.dst = *got
	}
	return srv, fx
}

// getJSON answers the 200 body of a GET with key, decoded into out.
func getJSON(t *testing.T, srv *servertest.Server, key, path string, out any) {
	t.Helper()
	resp, body := srv.Do(t, "GET", path, "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	reflect.ValueOf(out).Elem().SetZero() // a field the body leaves out is zero, not the last answer's
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("GET %s: %v %s", path, err, body)
	}
}

type sessListAnswer struct {
	Sessions   []core.SessionSummary `json:"sessions"`
	NextCursor *string               `json:"next_cursor"`
}

func findSession(list []core.SessionSummary, id string) (core.SessionSummary, bool) {
	for _, s := range list {
		if s.SessionID == id {
			return s, true
		}
	}
	return core.SessionSummary{}, false
}

// TestSessionsAndUsers: acceptance steps 8 and 9 over the API, and every bad parameter is a 400.
func TestSessionsAndUsers(t *testing.T) {
	srv, fx := sessionsSetup(t)
	read := rolesKeys(t, srv)[core.RoleRead]
	var chatCost float64
	for _, row := range fx.chat {
		chatCost += row.CostUSD
	}

	var list sessListAnswer
	getJSON(t, srv, read, "/admin/v1/sessions?since="+url.QueryEscape(fx.since.Format(time.RFC3339)), &list)
	s42, ok42 := findSession(list.Sessions, "sess-42")
	s99, ok99 := findSession(list.Sessions, "sess-99")
	if !ok42 || !ok99 || len(list.Sessions) != 2 || list.Sessions[0].SessionID != "sess-99" || list.NextCursor != nil {
		t.Fatalf("sessions: %+v", list)
	}
	if s42.Traces != 2 || math.Abs(s42.CostUSD-(fx.t1.CostUSD+fx.t2.CostUSD)) > 1e-9 || s42.Calls != fx.t1.Calls+fx.t2.Calls ||
		s42.Calls != 2 || s42.Errors != 1 || s42.UserID != "user-7" || !s42.FirstAt.Equal(fx.t1.StartedAt) {
		t.Errorf("sess-42: %+v, traces %+v %+v", s42, fx.t1, fx.t2)
	}
	if s99.Traces != 0 || s99.Calls != 1 || math.Abs(s99.CostUSD-chatCost) > 1e-9 || s99.UserID != "" {
		t.Errorf("sess-99: %+v, want the chat call's cost %v", s99, chatCost)
	}
	// A filter, and pages of one.
	getJSON(t, srv, read, "/admin/v1/sessions?q="+url.QueryEscape("user:user-7"), &list)
	if len(list.Sessions) != 1 || list.Sessions[0].SessionID != "sess-42" {
		t.Errorf("q=user:user-7: %+v", list)
	}
	getJSON(t, srv, read, "/admin/v1/sessions?limit=1", &list)
	if len(list.Sessions) != 1 || list.NextCursor == nil || list.Sessions[0].SessionID != "sess-99" {
		t.Fatalf("limit=1: %+v", list)
	}
	getJSON(t, srv, read, "/admin/v1/sessions?limit=1&cursor="+*list.NextCursor, &list)
	if len(list.Sessions) != 1 || list.NextCursor != nil || list.Sessions[0].SessionID != "sess-42" {
		t.Fatalf("the second page: %+v", list)
	}

	var user struct {
		User     core.UserSummary      `json:"user"`
		Sessions []core.SessionSummary `json:"sessions"`
	}
	getJSON(t, srv, read, "/admin/v1/users/user-7", &user)
	if u := user.User; u.UserID != "user-7" || u.Traces != 2 || u.Sessions != 1 || u.Errors != 1 || u.CostUSD != s42.CostUSD ||
		len(user.Sessions) != 1 || user.Sessions[0] != s42 {
		t.Errorf("user-7: %+v, want the cost of %+v", user, s42)
	}
	var users struct {
		Users      []core.UserSummary `json:"users"`
		NextCursor *string            `json:"next_cursor"`
	}
	getJSON(t, srv, read, "/admin/v1/users?since="+url.QueryEscape(fx.since.Format(time.RFC3339))+"&limit=200", &users)
	if len(users.Users) != 1 || users.Users[0] != user.User || users.NextCursor != nil {
		t.Errorf("users: %+v, want [%+v]", users, user.User)
	}

	long := strings.Repeat("s", 257)
	const badSession = "session_id must be at most 256 bytes of valid UTF-8, with no control characters"
	const badUser = "user_id must be at most 256 bytes of valid UTF-8, with no control characters"
	for path, want := range map[string]struct {
		status       int
		code, prefix string
	}{
		"/admin/v1/sessions?q=status:error":                                        {400, "invalid", "unknown key status; the keys are cost, env, environment, tag, user"},
		"/admin/v1/sessions?q=user:%3E1":                                           {400, "invalid", "only cost takes >, >=, < and <="},
		"/admin/v1/sessions?q=" + strings.Repeat("u", 2049):                        {400, "invalid", "q takes at most 2048 bytes"},
		"/admin/v1/sessions?limit=201":                                             {400, "invalid", "limit must be from 1 to 200"},
		"/admin/v1/users?limit=0":                                                  {400, "invalid", "limit must be from 1 to 200"},
		"/admin/v1/sessions?cursor=abc":                                            {400, "invalid", "cursor is not one this list gave"},
		"/admin/v1/users?cursor=abc":                                               {400, "invalid", "cursor is not one this list gave"},
		"/admin/v1/users?since=yesterday":                                          {400, "invalid", "since must be an RFC 3339 time"},
		"/admin/v1/sessions?since=2026-01-02T00:00:00Z&until=2026-01-01T00:00:00Z": {400, "invalid", "since must be before until"},
		"/admin/v1/sessions/" + long:                                               {400, "invalid", badSession},
		"/admin/v1/users/" + long:                                                  {400, "invalid", badUser},
		"/admin/v1/sessions/%00":                                                   {400, "invalid", badSession},
		"/admin/v1/sessions/a%1Fb":                                                 {400, "invalid", badSession},
		"/admin/v1/sessions/%FF%FE":                                                {400, "invalid", badSession},
		"/admin/v1/users/%00":                                                      {400, "invalid", badUser},
		"/admin/v1/users/%FF":                                                      {400, "invalid", badUser},
		"/admin/v1/sessions/" + long[1:]:                                           {404, "not_found", "session " + long[1:] + " is not stored"},
		"/admin/v1/users/" + long[1:]:                                              {404, "not_found", "user " + long[1:] + " is not stored"},
		"/admin/v1/sessions/nope":                                                  {404, "not_found", "session nope is not stored"},
		"/admin/v1/users/nope":                                                     {404, "not_found", "user nope is not stored"},
	} {
		resp, body := srv.Do(t, "GET", path, "", "Authorization", "Bearer "+read)
		v := decode(t, body)
		msg, _ := at(v, "error", "message").(string)
		if resp.StatusCode != want.status || at(v, "error", "code") != want.code || !strings.HasPrefix(msg, want.prefix) {
			t.Errorf("%s: %d %s, want %d %s %q", path[:min(len(path), 60)], resp.StatusCode, body, want.status, want.code, want.prefix)
		}
	}
	// A q of 2,048 bytes is taken.
	getJSON(t, srv, read, "/admin/v1/sessions?q="+"user:"+strings.Repeat("u", 2043), &list)
	if len(list.Sessions) != 0 {
		t.Errorf("a 2048-byte q: %+v", list)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/users", "", "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}

type sessDetail struct {
	Session core.SessionSummary `json:"session"`
	Traces  []map[string]any    `json:"traces"`
	Calls   []core.CallRow      `json:"calls"`
}

// captureText stores a span's text as task 44 does, under its record id, and waits until it reads back.
func captureText(t *testing.T, srv *servertest.Server, id, input, output string) {
	t.Helper()
	ctx := context.Background()
	if !srv.Parts.Capturer.Capture(ctx, core.CallRow{ID: id, CallID: id, Project: "demo"}, []byte(input), []byte(output)) {
		t.Fatal("the capture was refused")
	}
	srv.Settle(t)
	rd, ok := srv.Parts.Capturer.(interface {
		Read(ctx context.Context, project, callID string) ([]byte, []byte, bool, error)
	})
	if !ok {
		t.Fatal("the capturer does not read")
	}
	if req, _, _, err := rd.Read(ctx, "demo", id); err != nil || string(req) != input {
		t.Fatalf("the capture of %s reads %q %v", id, req, err)
	}
}

// wholeTraceStore refuses TraceSpans: a session's detail reads only its traces' root spans, never every span of
// a trace.
type wholeTraceStore struct{ core.Store }

func (wholeTraceStore) TraceSpans(context.Context, string, string) ([]core.SpanRecord, error) {
	return nil, errors.New("a session's detail read every span of a trace")
}

// TestSessionShowText: a session's traces in start order with their root text (cut to 2,000 characters a side,
// none for a sensitive trace), read from the root spans alone, and its calls, none of which belong to its traces.
func TestSessionShowText(t *testing.T) {
	srv, fx := sessionsSetup(t, func(p *api.Parts) { p.Store = wholeTraceStore{p.Store} })
	read := rolesKeys(t, srv)[core.RoleRead]
	captureText(t, srv, fx.rootID, `{"input":"where is order 1234"}`, `{"output":"it shipped"}`)

	var d sessDetail
	getJSON(t, srv, read, "/admin/v1/sessions/sess-42", &d)
	if len(d.Traces) != 2 || d.Traces[0]["trace_id"] != sessTrace1 || d.Traces[1]["trace_id"] != sessTrace2 {
		t.Fatalf("traces: %+v", d.Traces)
	}
	if d.Traces[0]["input"] != `{"input":"where is order 1234"}` || d.Traces[0]["output"] != `{"output":"it shipped"}` {
		t.Errorf("T1's text: %v %v", d.Traces[0]["input"], d.Traces[0]["output"])
	}
	for _, k := range []string{"input", "output"} {
		if v, ok := d.Traces[1][k]; !ok || v != nil {
			t.Errorf("T2 (its root kept no text): %s is %v, want null", k, v)
		}
	}
	if d.Session.Traces != 2 || d.Session.SessionID != "sess-42" || d.Calls == nil || len(d.Calls) != 0 {
		t.Errorf("session %+v, calls %+v: want no call of its traces", d.Session, d.Calls)
	}

	// sess-77: T3's output of 3,000 characters is cut to 2,000; T4 has a sensitive span, so no text at all.
	now := time.Now().UTC().Truncate(time.Millisecond)
	t3, t4 := "4a000000000000000000000000000003", "4a000000000000000000000000000004"
	root3 := sessSpanAt(t3, 5, "", now.Add(-3*time.Minute), 100)
	root4 := sessSpanAt(t4, 6, "", now.Add(-2*time.Minute), 100)
	secret := sessSpanAt(t4, 7, root4.SpanID, root4.StartedAt, 50)
	secret.Sensitive = true
	for _, s := range []*core.SpanRecord{&root3, &root4} {
		s.SessionID, s.HasText = "sess-77", true
	}
	putSummarized(t, srv, []core.SpanRecord{root3, root4, secret}, nil, t3, t4)
	long := strings.Repeat("ü", 3000)
	captureText(t, srv, root3.ID, "q", long)
	captureText(t, srv, root4.ID, `{"input":"my card"}`, `{"output":"noted"}`)
	getJSON(t, srv, read, "/admin/v1/sessions/sess-77", &d)
	if len(d.Traces) != 2 || d.Traces[1]["sensitive"] != true {
		t.Fatalf("sess-77: %+v", d.Traces)
	}
	if out, _ := d.Traces[0]["output"].(string); utf8.RuneCountInString(out) != 2000 || out != long[:4000] || d.Traces[0]["input"] != "q" {
		t.Errorf("T3's output: %d characters, input %v", utf8.RuneCountInString(out), d.Traces[0]["input"])
	}
	if d.Traces[1]["input"] != nil || d.Traces[1]["output"] != nil {
		t.Errorf("the sensitive trace's text: %v %v", d.Traces[1]["input"], d.Traces[1]["output"])
	}
}

// TestSessionCallsOutside: a session of calls made with X-Bobr-Session and no tracing answers them with every
// attempt, and no trace. A row whose trace has a summary, even another session's, is not one of them, as the
// session's totals count it.
func TestSessionCallsOutside(t *testing.T) {
	srv, fx := sessionsSetup(t)
	var d sessDetail
	getJSON(t, srv, srv.AdminKey, "/admin/v1/sessions/sess-99", &d)
	if d.Traces == nil || len(d.Traces) != 0 || len(d.Calls) != len(fx.chat) || d.Calls[0].CallID != fx.chat[0].CallID ||
		d.Session.Traces != 0 || d.Session.Calls != 1 {
		t.Fatalf("sess-99: %+v, want the rows %+v", d, fx.chat)
	}

	// sess-x: a call outside traces, and a row with no parent span in T2, which is summarized under sess-42.
	now := time.Now().UTC().Truncate(time.Millisecond)
	outside := sessCallRow(20, "sess-x", fmt.Sprintf("%032x", 0x7777), "", now.Add(-2*time.Minute), 0.00001)
	inT2 := sessCallRow(21, "sess-x", sessTrace2, "", now.Add(-time.Minute), 0.00001)
	if _, err := srv.Store.InsertCalls(context.Background(), []core.CallRow{outside, inT2}); err != nil {
		t.Fatal(err)
	}
	getJSON(t, srv, srv.AdminKey, "/admin/v1/sessions/sess-x", &d)
	if d.Session.Calls != 1 || len(d.Calls) != 1 || d.Calls[0].CallID != outside.CallID {
		t.Fatalf("sess-x: %d calls (%+v), totals %+v: want only the call outside traces", len(d.Calls), d.Calls, d.Session)
	}
}

// TestSessionLimits: a session answers 500 calls outside traces, reading at most 2,000 rows of it, and the root text
// of its first 100 traces; a user answers 200 sessions.
func TestSessionLimits(t *testing.T) {
	srv, _ := slice(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)

	// 501 calls outside traces: 500 answered, newest first.
	var rows []core.CallRow
	for i := range 501 {
		rows = append(rows, sessCallRow(1000+i, "sess-many", fmt.Sprintf("%032x", 0x1000+i), "", now.Add(time.Duration(i-600)*time.Second), 0.000001))
	}
	// 2,000 rows made in app spans, newer than one call outside traces: the read stops before it.
	for i := range 2000 {
		rows = append(rows, sessCallRow(3000+i, "sess-deep", "4b000000000000000000000000000001", "00000000000000aa", now.Add(time.Duration(i-2000)*time.Millisecond), 0))
	}
	rows = append(rows, sessCallRow(9000, "sess-deep", fmt.Sprintf("%032x", 0x9000), "", now.Add(-time.Hour), 0.000001))
	if _, err := srv.Store.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	var d sessDetail
	getJSON(t, srv, srv.AdminKey, "/admin/v1/sessions/sess-many", &d)
	if len(d.Calls) != 500 || d.Session.Calls != 501 || d.Calls[0].CallID != rows[500].CallID || d.Calls[499].CallID != rows[1].CallID {
		t.Fatalf("sess-many: %d calls, the line %+v", len(d.Calls), d.Session)
	}
	getJSON(t, srv, srv.AdminKey, "/admin/v1/sessions/sess-deep", &d)
	if len(d.Calls) != 0 || d.Session.Calls < 1 {
		t.Fatalf("sess-deep: %d calls, the line %+v: the call past 2,000 rows was read", len(d.Calls), d.Session)
	}

	// 101 traces with root text: the first 100 answer it.
	var spans []core.SpanRecord
	var ids []string
	for i := range 101 {
		id := fmt.Sprintf("4c%030x", i)
		root := sessSpanAt(id, 100+i, "", now.Add(time.Duration(i-200)*time.Second), 10)
		root.SessionID, root.HasText = "sess-text", true
		spans, ids = append(spans, root), append(ids, id)
	}
	putSummarized(t, srv, spans, nil, ids...)
	captureText(t, srv, spans[99].ID, "in 100", "out 100")
	captureText(t, srv, spans[100].ID, "in 101", "out 101")
	getJSON(t, srv, srv.AdminKey, "/admin/v1/sessions/sess-text", &d)
	if len(d.Traces) != 101 || d.Traces[99]["input"] != "in 100" || d.Traces[100]["input"] != nil || d.Traces[100]["output"] != nil {
		t.Fatalf("sess-text: %d traces, the 100th %v, the 101st %v", len(d.Traces), d.Traces[99]["input"], d.Traces[100]["input"])
	}

	// A user of 201 sessions answers 200 of them.
	if _, err := srv.Store.Pool().Exec(ctx, `INSERT INTO traces (project, trace_id, started_at, ended_at, user_id, session_id)
		SELECT 'demo', lpad(to_hex(i), 32, 'd'), $1::timestamptz - i * interval '1 second', $1::timestamptz - i * interval '1 second',
		'user-many', 'sess-u-' || i FROM generate_series(1, 201) AS i`, now); err != nil {
		t.Fatal(err)
	}
	var user struct {
		User     core.UserSummary      `json:"user"`
		Sessions []core.SessionSummary `json:"sessions"`
	}
	getJSON(t, srv, srv.AdminKey, "/admin/v1/users/user-many", &user)
	if user.User.Sessions != 201 || len(user.Sessions) != 200 || user.Sessions[0].SessionID != "sess-u-1" {
		t.Fatalf("user-many: %+v with %d sessions", user.User, len(user.Sessions))
	}
}

// slowUserSessions is a store where the read of a user's sessions ran past the statement timeout.
type slowUserSessions struct{ core.Store }

func (slowUserSessions) GetUser(_ context.Context, _, id string) (*core.UserSummary, error) {
	at := time.Now().UTC()
	return &core.UserSummary{UserID: id, Traces: 1, FirstAt: at, LastAt: at}, nil
}

func (slowUserSessions) ListSessions(context.Context, string, core.ListFilter) ([]core.SessionSummary, string, error) {
	return nil, "", core.Errorf(core.ErrInvalid, "the session list ran past 15 seconds; narrow the window or the filter")
}

// TestUserDetailTimeout: a user whose sessions take past the statement timeout to read answers a message about the
// user, not the list's advice to narrow a window or a filter the route does not take.
func TestUserDetailTimeout(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = slowUserSessions{Store: p.Store} })
	resp, body := srv.Do(t, "GET", "/admin/v1/users/user-7", "")
	v := decode(t, body)
	if resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != "invalid" ||
		at(v, "error", "message") != "user user-7 took more than 15 seconds to read" {
		t.Fatalf("GET /users/user-7: %d %s", resp.StatusCode, body)
	}
}

// slowSessionCalls is a store where the read of a session's calls outside traces ran past the statement timeout.
type slowSessionCalls struct{ core.Store }

func (slowSessionCalls) GetSession(_ context.Context, _, id string) (*core.SessionSummary, []core.TraceSummary, error) {
	return &core.SessionSummary{SessionID: id}, nil, nil
}

func (slowSessionCalls) ListCalls(context.Context, string, core.CallFilter) ([]core.CallRow, string, error) {
	return nil, "", core.Errorf(core.ErrInvalid, "the call list ran past 15 seconds; narrow the window or the filter")
}

// TestSessionDetailTimeout: a session whose calls take past the statement timeout to read answers a message about
// the session, not the call list's advice to narrow a window or a filter the route does not take.
func TestSessionDetailTimeout(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = slowSessionCalls{Store: p.Store} })
	resp, body := srv.Do(t, "GET", "/admin/v1/sessions/sess-7", "")
	v := decode(t, body)
	if resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != "invalid" ||
		at(v, "error", "message") != "session sess-7 took more than 15 seconds to read" {
		t.Fatalf("GET /sessions/sess-7: %d %s", resp.StatusCode, body)
	}
}
