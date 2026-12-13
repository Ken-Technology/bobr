// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/mcp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// sessions list builds GET /admin/v1/sessions with q, limit and the window; show escapes the id; show needs one.
func TestSessionsBuild(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"sessions", "list"})
	if !ok || cmd.Write || cmd.Mutates || cmd.CLIOnly {
		t.Fatalf("sessions list: found %v, write %v, mutates %v, CLI only %v; want a read on MCP", ok, cmd.Write, cmd.Mutates, cmd.CLIOnly)
	}
	req, err := cmd.Prepare(catalog.Values{"where": "user:u1", "since": "1h", "limit": 10, "cursor": "c1"})
	if err != nil {
		t.Fatal(err)
	}
	q := req.Query
	since, err := time.Parse(time.RFC3339, q.Get("since"))
	if req.Method != "GET" || req.Path != "/admin/v1/sessions" || q.Get("q") != "user:u1" || q.Get("limit") != "10" ||
		q.Get("cursor") != "c1" || q.Has("until") || err != nil || since.Sub(time.Now().Add(-time.Hour)).Abs() > 2*time.Second {
		t.Fatalf("%s %s %v", req.Method, req.Path, q)
	}
	if _, err := cmd.Prepare(catalog.Values{"until": "soon"}); err == nil || !strings.Contains(err.Error(), "--until takes an RFC 3339 time") {
		t.Fatalf("--until soon: %v", err)
	}

	users, _, _ := catalog.Find([]string{"users", "list"})
	if req, err := users.Prepare(catalog.Values{"until": "2026-01-02T15:04:05Z", "limit": 5}); err != nil ||
		req.Path != "/admin/v1/users" || req.Query.Get("until") != "2026-01-02T15:04:05Z" || req.Query.Get("limit") != "5" {
		t.Fatalf("users list: %+v %v", req, err)
	}
	show, _, _ := catalog.Find([]string{"sessions", "show"})
	if req, err := show.Prepare(catalog.Values{"session-id": "a/b"}); err != nil || req.Method != "GET" ||
		req.Path != "/admin/v1/sessions/a%2Fb" {
		t.Fatalf("sessions show a/b: %+v %v", req, err)
	}
	userShow, _, _ := catalog.Find([]string{"users", "show"})
	if req, err := userShow.Prepare(catalog.Values{"user-id": "user 7"}); err != nil || req.Path != "/admin/v1/users/user%207" {
		t.Fatalf("users show: %+v %v", req, err)
	}
	if _, err := userShow.Prepare(catalog.Values{}); err == nil || err.Error() != "<user-id> is required: bobr users show <user-id>" {
		t.Fatalf("users show without an id: %v", err)
	}
}

// sessRoot is a root span of session sess-42 and user user-7 in project demo, started ago before now.
func sessRoot(traceID string, n int, status string, ago time.Duration) core.SpanRecord {
	start := time.Now().UTC().Add(-ago).Truncate(time.Millisecond)
	return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8006-%012x", n), Project: "demo", TraceID: traceID,
		SpanID: fmt.Sprintf("%016x", 0x6a00+n), Name: "invoke_agent support-bot", Type: core.SpanTypeAgent, Kind: "internal",
		StartedAt: start, EndedAt: start.Add(1500 * time.Millisecond), LatencyMS: 1500, Status: status,
		Level: core.SpanLevelDefault, UserID: "user-7", SessionID: "sess-42", ReceivedAt: start.Add(2 * time.Second)}
}

// bobr sessions and users over the API: --json prints the body, the tables have their headers and a line per
// session, users show prints the user's line, and the MCP server lists the four tools.
func TestSessionsCLI(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	const t1, t2 = "6a000000000000000000000000000001", "6a000000000000000000000000000002"
	if _, err := srv.Store.PutSpans(ctx, []core.SpanRecord{sessRoot(t1, 1, core.SpanStatusError, 10*time.Minute),
		sessRoot(t2, 2, core.SpanStatusOK, 5*time.Minute)}, nil); err != nil {
		t.Fatal(err)
	}
	// A gateway call of session sess-99 made with no traceparent: no parent span, its own trace id.
	id := "0190a000-0000-7000-8006-000000000099"
	row := core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: time.Now().UTC().Add(-time.Minute),
		Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", Status: "ok", CostUSD: 0.000021,
		CostSource: core.CostPriceTable, LatencyMS: 100, TraceID: strings.ReplaceAll(id, "-", ""), SessionID: "sess-99",
		CacheStatus: core.CacheOff, Lane: core.LaneSync, Payer: core.PayerOperator, Source: "gateway"}
	if _, err := srv.Store.InsertCalls(ctx, []core.CallRow{row}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		_, err1 := srv.Store.GetTrace(ctx, "demo", t1)
		_, err2 := srv.Store.GetTrace(ctx, "demo", t2)
		if err1 == nil && err2 == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summaries after 20 seconds: %v %v", err1, err2)
		}
		time.Sleep(50 * time.Millisecond)
	}

	out := srv.MustCLI(t, "sessions", "list", "--since", "1h", "--json")
	var got struct {
		Sessions []core.SessionSummary `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Sessions) != 2 || got.Sessions[0].SessionID != "sess-99" ||
		got.Sessions[0].Traces != 0 || got.Sessions[0].Calls != 1 || got.Sessions[1].SessionID != "sess-42" || got.Sessions[1].Traces != 2 {
		t.Fatalf("--json: %v %s", err, out)
	}

	out = srv.MustCLI(t, "sessions", "list", "--since", "1h")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "SESSION FIRST LAST TRACES CALLS COST ERRORS USER" ||
		!strings.HasPrefix(lines[1], "sess-99 ") || !strings.HasSuffix(strings.Join(strings.Fields(lines[1]), " "), " 0 1 0.000021 0") ||
		!strings.HasSuffix(strings.Join(strings.Fields(lines[2]), " "), " 2 0 0 1 user-7") {
		t.Fatalf("the table:\n%s", out)
	}
	if out := srv.MustCLI(t, "sessions", "list", "--limit", "1"); !strings.Contains(out, "next cursor: ") {
		t.Fatalf("a page of one: no next cursor:\n%s", out)
	}
	if _, errOut, code := srv.CLI(t, "sessions", "list", "--where", "status:error"); code == 0 || !strings.Contains(errOut, "unknown key status") {
		t.Fatalf("status:error: exit %d, %s", code, errOut)
	}

	out = srv.MustCLI(t, "sessions", "show", "sess-42")
	if !strings.HasPrefix(out, "SESSION sess-42  traces 2  calls 0  cost 0  errors 1  user user-7\n\nTRACES\n") ||
		strings.Index(out, t1) > strings.Index(out, t2) || strings.Contains(out, "CALLS") {
		t.Fatalf("sessions show sess-42:\n%s", out)
	}
	if out := srv.MustCLI(t, "sessions", "show", "sess-99"); !strings.Contains(out, "\nCALLS\n") || !strings.Contains(out, id) {
		t.Fatalf("sessions show sess-99:\n%s", out)
	}
	out = srv.MustCLI(t, "users", "show", "user-7")
	if !strings.HasPrefix(out, "USER user-7  traces 2  sessions 1  cost 0  errors 1\n\nSESSIONS\n") || !strings.Contains(out, "sess-42 ") {
		t.Fatalf("users show user-7:\n%s", out)
	}
	out = srv.MustCLI(t, "users", "list")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 2 ||
		strings.Join(strings.Fields(lines[0]), " ") != "USER TRACES SESSIONS COST ERRORS FIRST LAST" || !strings.HasPrefix(lines[1], "user-7 ") {
		t.Fatalf("users list:\n%s", out)
	}
	if _, errOut, code := srv.CLI(t, "users", "show", "nope"); code == 0 || !strings.Contains(errOut, "user nope is not stored") {
		t.Fatalf("users show nope: exit %d, %s", code, errOut)
	}

	want := map[string]bool{"sessions_list": false, "sessions_show": false, "users_list": false, "users_show": false}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		if _, ok := want[tool.Name]; ok {
			want[tool.Name] = tool.Annotations.ReadOnlyHint
		}
	}
	for name, listed := range want {
		if !listed {
			t.Errorf("the MCP tools hold no read-only %s", name)
		}
	}
}
