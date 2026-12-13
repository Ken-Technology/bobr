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

// traces list builds GET /admin/v1/traces: --where as q, --since and --until as RFC 3339, the rest as given.
func TestTracesListBuild(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"traces", "list"})
	if !ok || cmd.Write || cmd.Mutates || cmd.CLIOnly {
		t.Fatalf("traces list: found %v, write %v, mutates %v, CLI only %v; want a read on MCP", ok, cmd.Write, cmd.Mutates, cmd.CLIOnly)
	}
	req, err := cmd.Prepare(catalog.Values{"where": "status:error", "since": "1h", "limit": 10, "order": "-cost_usd", "cursor": "c1"})
	if err != nil {
		t.Fatal(err)
	}
	q := req.Query
	since, err := time.Parse(time.RFC3339, q.Get("since"))
	if req.Method != "GET" || req.Path != "/admin/v1/traces" || q.Get("q") != "status:error" || q.Get("limit") != "10" ||
		q.Get("order") != "-cost_usd" || q.Get("cursor") != "c1" || q.Has("until") || err != nil ||
		since.Sub(time.Now().Add(-time.Hour)).Abs() > 2*time.Second {
		t.Fatalf("%s %s %v", req.Method, req.Path, q)
	}
	req, err = cmd.Prepare(catalog.Values{"until": "2026-01-02T15:04:05Z"})
	if err != nil || req.Query.Get("until") != "2026-01-02T15:04:05Z" || len(req.Query) != 1 {
		t.Fatalf("--until: %v %v", req.Query, err)
	}
	for flag, want := range map[string]string{
		"since": "--since takes an RFC 3339 time or a duration like 1h or 7d",
		"until": "--until takes an RFC 3339 time or a duration like 1h or 7d",
	} {
		if _, err := cmd.Prepare(catalog.Values{flag: "soon"}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("--%s soon: %v, want %q", flag, err, want)
		}
	}
}

// listSpan is a root span of trace traceID in project demo, started ago before now.
func listSpan(traceID string, n int, status string, ago time.Duration) core.SpanRecord {
	start := time.Now().UTC().Add(-ago).Truncate(time.Millisecond)
	return core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8000-%012x", n), Project: "demo", TraceID: traceID,
		SpanID: fmt.Sprintf("%016x", n), Name: "invoke_agent support-bot", Type: core.SpanTypeAgent, Kind: "internal",
		StartedAt: start, EndedAt: start.Add(1500 * time.Millisecond), LatencyMS: 1500, Status: status,
		Level: core.SpanLevelDefault, UserID: "user-7", SessionID: "sess-42", ReceivedAt: start.Add(2 * time.Second)}
}

// bobr traces list over the API: --json prints the body, the table has its header and a line per trace, and the
// MCP server lists the tool traces_list.
func TestTracesListCLI(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	const failed, ok = "0af7651916cd43dd8448eb211c80319c", "1af7651916cd43dd8448eb211c80319c"
	spans := []core.SpanRecord{listSpan(failed, 1, core.SpanStatusError, 10*time.Minute), listSpan(ok, 2, core.SpanStatusOK, 5*time.Minute),
		listSpan("2af7651916cd43dd8448eb211c80319c", 3, core.SpanStatusError, 2*time.Hour)} // failed, but before --since 1h
	if _, err := srv.Store.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		list, _, err := srv.Store.ListTraces(ctx, "demo", core.TraceFilter{})
		if err == nil && len(list) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summaries after 20 seconds: %v %v", list, err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	out := srv.MustCLI(t, "traces", "list", "--where", "status:error", "--since", "1h", "--json")
	var got struct {
		Traces []core.TraceSummary `json:"traces"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Traces) != 1 || got.Traces[0].TraceID != failed {
		t.Fatalf("--json: %v %s", err, out)
	}

	out = srv.MustCLI(t, "traces", "list", "--where", "status:error", "--since", "1h")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "STARTED NAME STATUS DURATION SPANS CALLS COST ERRORS USER SESSION" ||
		!strings.HasSuffix(strings.Join(strings.Fields(lines[1]), " "), " invoke_agent support-bot error 1.5s 1 0 0 1 user-7 sess-42") {
		t.Fatalf("the table:\n%s", out)
	}

	out = srv.MustCLI(t, "traces", "list", "--limit", "1")
	if !strings.Contains(out, "next cursor: ") {
		t.Fatalf("a page of one: no next cursor:\n%s", out)
	}
	if _, errOut, code := srv.CLI(t, "traces", "list", "--where", "colour:red"); code == 0 || !strings.Contains(errOut, "unknown key colour") {
		t.Fatalf("colour:red: exit %d, %s", code, errOut)
	}

	var listed bool
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		if tool.Name == "traces_list" {
			listed = tool.Annotations.ReadOnlyHint
		}
	}
	if !listed {
		t.Fatal("the MCP tools hold no read-only traces_list")
	}
}
