// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const agentTrace = "0af7651916cd43dd8448eb211c80319c"

// postAgentRun posts examples/traces/agent-run.json with bobr.test as a gateway host, keeping spans 3650 days:
// the server's clock is the real one, and the fixture's spans start on 2026-01-01. tweaks change the server's parts.
func postAgentRun(t *testing.T, tweaks ...func(*api.Parts)) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	run, err := os.ReadFile("../../examples/traces/agent-run.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(run)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	return srv
}

// The six spans of agent-run.json come back in tree order with a summary built from them.
func TestGetTrace(t *testing.T) {
	srv := postAgentRun(t)
	keys := rolesKeys(t, srv)
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace, "", "Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var got struct {
		Trace   map[string]any   `json:"trace"`
		Spans   []map[string]any `json:"spans"`
		Calls   []any            `json:"calls"`
		Steps   []any            `json:"steps"`
		Failing []any            `json:"failing"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	var names, types []string
	for _, s := range got.Spans {
		names, types = append(names, s["name"].(string)), append(types, s["type"].(string))
		if _, ok := s["cost_usd"].(float64); !ok || s["trace_id"] != agentTrace {
			t.Errorf("span %v", s)
		}
	}
	if want := []string{"invoke_agent support-bot", "chat", "execute_tool lookup_order", "retrieval", "execute_tool refund", "chat"}; !slices.Equal(names, want) {
		t.Fatalf("names %v, want %v", names, want)
	}
	if want := []string{"agent", "generation", "tool", "retriever", "tool", "generation"}; !slices.Equal(types, want) {
		t.Fatalf("types %v, want %v", types, want)
	}
	if got.Spans[1]["call_id"] == nil || got.Spans[5]["call_id"] != nil || got.Spans[5]["via_gateway"] != true ||
		got.Spans[4]["status"] != "error" {
		t.Errorf("spans: %v", got.Spans)
	}
	tr := got.Trace
	if tr["trace_id"] != agentTrace || tr["name"] != "invoke_agent support-bot" || tr["root_span_id"] != "b7ad6b7169203331" ||
		tr["spans"] != 6.0 || tr["errors"] != 1.0 || tr["status"] != "error" ||
		tr["duration_ms"] != 2000.0 || tr["started_at"] != "2026-01-01T00:00:00Z" || tr["ended_at"] != "2026-01-01T00:00:02Z" {
		t.Errorf("trace: %v", tr)
	}
	for _, list := range []string{"tags", "operations", "models", "names", "tools", "agents", "failed_steps"} {
		if _, ok := tr[list].([]any); !ok {
			t.Errorf("trace.%s: %v, want a list", list, tr[list])
		}
	}
	if _, ok := tr["metadata"].(map[string]any); !ok {
		t.Errorf("trace.metadata: %v, want an object", tr["metadata"])
	}
	// Task 47 fills calls, steps and failing (trace_detail_test.go): this trace has no gateway call.
	if got.Calls == nil || got.Steps == nil || got.Failing == nil || len(got.Calls) != 0 {
		t.Errorf("calls %v, steps %v, failing %v", got.Calls, got.Steps, got.Failing)
	}

	// The ledger holds one otel row of the trace: S2's.
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?trace_id="+agentTrace, "")
	v := decode(t, body)
	rows, _ := v["calls"].([]any)
	if resp.StatusCode != http.StatusOK || len(rows) != 1 || at(rows[0], "id") != got.Spans[1]["call_id"] || at(rows[0], "source") != "otel" {
		t.Fatalf("calls: %d %s", resp.StatusCode, body)
	}
}

func TestGetTraceErrors(t *testing.T) {
	srv := postAgentRun(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/0AF7651916CD43DD8448EB211C80319C", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/00000000000000000000000000000000", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/1af7651916cd43dd8448eb211c80319c", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "trace 1af7651916cd43dd8448eb211c80319c is not stored")
	resp, _ = srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace, "", "Authorization", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no key: %d", resp.StatusCode)
	}
}
