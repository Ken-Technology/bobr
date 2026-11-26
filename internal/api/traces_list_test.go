// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// agentTrace2 is the trace of examples/traces/agent-run-2.json: user-7's second run, with no failure.
const agentTrace2 = "1af7651916cd43dd8448eb211c80319c"

// postTwoRuns posts agent-run.json (T, failed) and agent-run-2.json, and waits until both are summarized.
func postTwoRuns(t *testing.T) *servertest.Server {
	t.Helper()
	srv := postAgentRun(t)
	run, err := os.ReadFile("../../examples/traces/agent-run-2.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(run)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	ctx := context.Background()
	for deadline := time.Now().Add(20 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		_, err1 := srv.Store.GetTrace(ctx, "demo", agentTrace)
		_, err2 := srv.Store.GetTrace(ctx, "demo", agentTrace2)
		if err1 == nil && err2 == nil {
			return srv
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summaries after 20 seconds: %v %v", err1, err2)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// traceList is a TraceList answer, its summaries kept as decoded JSON.
type traceList struct {
	Traces     []map[string]any `json:"traces"`
	NextCursor *string          `json:"next_cursor"`
}

func listTracesAs(t *testing.T, srv *servertest.Server, key string, query url.Values) traceList {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/traces?"+query.Encode(), "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/traces?%s: %d %s", query.Encode(), resp.StatusCode, body)
	}
	var out traceList
	if err := json.Unmarshal(body, &out); err != nil || out.Traces == nil {
		t.Fatalf("GET /admin/v1/traces?%s: %v %s, want a TraceList with a traces list", query.Encode(), err, body)
	}
	return out
}

// GET /admin/v1/traces answers TraceList for a read key, filtered by q, paged by limit and cursor; each bad
// parameter is a 400 invalid with its message.
func TestListTracesRoute(t *testing.T) {
	srv := postTwoRuns(t)
	read := rolesKeys(t, srv)[core.RoleRead]

	got := listTracesAs(t, srv, read, url.Values{"q": {"status:error"}})
	if len(got.Traces) != 1 || got.Traces[0]["trace_id"] != agentTrace || got.Traces[0]["status"] != "error" || got.NextCursor != nil {
		t.Fatalf("q=status:error: %+v", got)
	}
	// Acceptance step 10 over the ingested runs (the summaries' field mapping is task 42's).
	for q, want := range map[string][]any{
		"status:error tool:refund failed:refund env:staging tag:vip meta.plan:pro": {agentTrace},
		"user:user-7 cost:>0": {agentTrace2, agentTrace},
		"tool:nope":           {},
	} {
		var ids []any
		for _, s := range listTracesAs(t, srv, read, url.Values{"q": {q}}).Traces {
			ids = append(ids, s["trace_id"])
		}
		if len(ids) != len(want) || len(want) > 0 && !slices.Equal(ids, want) {
			t.Errorf("q=%s: %v, want %v", q, ids, want)
		}
	}
	for _, s := range listTracesAs(t, srv, read, url.Values{}).Traces {
		for _, k := range []string{"tags", "operations", "models", "names", "tools", "agents", "failed_steps"} {
			if _, ok := s[k].([]any); !ok {
				t.Errorf("trace %v: %s is %v, want a list", s["trace_id"], k, s[k])
			}
		}
	}
	if got := listTracesAs(t, srv, read, url.Values{"q": {"-status:error tool:lookup_order"}}); len(got.Traces) != 1 ||
		got.Traces[0]["trace_id"] != agentTrace2 {
		t.Fatalf("q=-status:error: %+v", got)
	}

	// Pages of one: the first has a cursor, the last has none; together they hold both traces.
	first := listTracesAs(t, srv, read, url.Values{"limit": {"1"}, "order": {"started_at"}})
	if len(first.Traces) != 1 || first.NextCursor == nil || *first.NextCursor == "" {
		t.Fatalf("limit=1: %+v", first)
	}
	second := listTracesAs(t, srv, read, url.Values{"limit": {"1"}, "order": {"started_at"}, "cursor": {*first.NextCursor}})
	if len(second.Traces) != 1 || second.NextCursor != nil || second.Traces[0]["trace_id"] == first.Traces[0]["trace_id"] {
		t.Fatalf("the second page: %+v after %+v", second, first)
	}

	// A q of 2,048 bytes is taken; 2,049 is not.
	long := "name:" + strings.Repeat("x", 2043)
	if got := listTracesAs(t, srv, read, url.Values{"q": {long}}); len(got.Traces) != 0 {
		t.Fatalf("a 2048-byte q: %+v", got)
	}
	for query, want := range map[string]string{
		"q=" + url.QueryEscape(long+"x"): "q takes at most 2048 bytes",
		"q=colour:red":                   "unknown key colour",
		"q=tool:%3E3":                    "only cost, duration, steps, calls and tokens take >, >=, < and <=",
		"limit=0":                        "limit must be from 1 to 200",
		"limit=201":                      "limit must be from 1 to 200",
		"limit=ten":                      "limit must be from 1 to 200",
		"order=cost":                     "order must be one of -started_at, started_at, -cost_usd, -duration_ms, -errors",
		"since=yesterday":                "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z",
		"until=2026-01-02":               "until must be an RFC 3339 time, like 2026-01-02T15:04:05Z",
		"since=2026-01-02T00:00:00Z&until=2026-01-02T00:00:00Z": "since must be before until",
		"cursor=abc":                  "cursor is not one this list gave",
		"cursor=" + *first.NextCursor: "cursor was made for order started_at, not -started_at",
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/traces?"+query, "", "Authorization", "Bearer "+read)
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if resp.StatusCode != http.StatusBadRequest || json.Unmarshal(body, &e) != nil || e.Error.Code != "invalid" ||
			!strings.HasPrefix(e.Error.Message, want) {
			t.Errorf("%s: %d %s, want 400 invalid %q", query, resp.StatusCode, body, want)
		}
		if query == "q=colour:red" && !strings.Contains(e.Error.Message, " tool,") {
			t.Errorf("colour:red: %q does not list the keys", e.Error.Message)
		}
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/traces", "", "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}
