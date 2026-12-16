// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// mcpVersion is the modern MCP revision these tests speak.
const mcpVersion = "2026-07-28"

// mcpSend posts one modern request to /mcp with the admin key and the headers a modern client sends,
// changed by the name, value pairs in extra ("" drops the header). It returns the status and the decoded body.
func mcpSend(t *testing.T, srv *servertest.Server, method string, params map[string]any, extra ...string) (int, map[string]any) {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    mcpVersion,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	header := []string{"Accept", "application/json, text/event-stream", "MCP-Protocol-Version", mcpVersion, "Mcp-Method", method}
	if name, ok := params["name"].(string); ok {
		header = append(header, "Mcp-Name", name)
	}
	resp, body := srv.Do(t, "POST", "/mcp", string(raw), append(header, extra...)...)
	var out map[string]any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("%s: the answer is not JSON: %v: %s", method, err, body)
		}
	}
	return resp.StatusCode, out
}

// mcpTool calls one tool and returns its result. It fails the test unless the answer is 200 with a result.
func mcpTool(t *testing.T, srv *servertest.Server, name string, args map[string]any) map[string]any {
	t.Helper()
	status, out := mcpSend(t, srv, "tools/call", map[string]any{"name": name, "arguments": args})
	res, _ := out["result"].(map[string]any)
	if status != http.StatusOK || res == nil {
		t.Fatalf("tools/call %s: status %d, answer %v", name, status, out)
	}
	return res
}

// mcpText is the text of a tool result's first content block.
func mcpText(res map[string]any) string {
	content, _ := res["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	return text
}

// mcpNewestChange is the newest change row of one object.
func mcpNewestChange(t *testing.T, srv *servertest.Server, kind core.Kind, name string) core.Change {
	t.Helper()
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, kind, name, 0, 1)
	if err != nil || len(changes) == 0 {
		t.Fatalf("the changes of %s %s: %v, %d rows", kind, name, err, len(changes))
	}
	return changes[0]
}

// mcpSameAudit fails unless the MCP change row says what the CLI's says: who, as what, why, for whom, of what kind.
func mcpSameAudit(t *testing.T, cli, viaMCP core.Change) {
	t.Helper()
	if viaMCP.Actor != cli.Actor || viaMCP.ActorKind != cli.ActorKind || viaMCP.Reason != cli.Reason ||
		viaMCP.OnBehalfOf != cli.OnBehalfOf || viaMCP.Kind != cli.Kind {
		t.Errorf("the MCP change row differs from the CLI's:\n cli %+v\n mcp %+v", cli, viaMCP)
	}
}

// TestMCPSwitchMatchesCLI is acceptance step 14: a coding agent lists the tools over MCP and changes an
// operation with a reason, and the change row is the one the same change from the CLI writes.
func TestMCPSwitchMatchesCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	status, out := mcpSend(t, srv, "tools/list", nil)
	res, _ := out["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	var names []string
	for _, x := range tools {
		tool, _ := x.(map[string]any)
		name, _ := tool["name"].(string)
		names = append(names, name)
	}
	for _, c := range catalog.All() {
		if c.CLIOnly {
			continue // not a tool
		}
		if want := catalog.ToolName(c); !slices.Contains(names, want) {
			t.Errorf("tools/list: status %d, no tool %q among %q", status, want, names)
		}
	}

	// The same change, once from the CLI and once from an agent over MCP.
	srv.MustCLI(t, "op", "add", "support.draft", "--group", "support", "--model", "small-1",
		"--reason", "agent test", "--on-behalf-of", "OPS-7")
	res = mcpTool(t, srv, "op_add", map[string]any{"name": "support.summary", "group": "support",
		"model": "small-1", "reason": "agent test", "on-behalf-of": "OPS-7"})
	if res["isError"] == true {
		t.Fatalf("op_add: %s", mcpText(res))
	}
	cliRow := mcpNewestChange(t, srv, core.KindOperation, "support.draft")
	mcpRow := mcpNewestChange(t, srv, core.KindOperation, "support.summary")
	mcpSameAudit(t, cliRow, mcpRow)
	var cliAfter, mcpAfter any
	_ = json.Unmarshal(cliRow.After, &cliAfter)
	_ = json.Unmarshal(mcpRow.After, &mcpAfter)
	if !reflect.DeepEqual(cliAfter, mcpAfter) {
		t.Errorf("the MCP change wrote %s, the CLI %s", mcpRow.After, cliRow.After)
	}

	// A dry run over MCP writes nothing.
	res = mcpTool(t, srv, "group_add", map[string]any{"name": "billing", "reason": "try", "dry-run": true})
	if res["isError"] == true {
		t.Fatalf("group_add dry run: %s", mcpText(res))
	}
	if _, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindGroup, "billing"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a dry run over MCP wrote group billing: %v", err)
	}

	// A write needs no note: it is written, and its change has none.
	if res = mcpTool(t, srv, "group_add", map[string]any{"name": "billing"}); res["isError"] == true {
		t.Errorf("group_add without a note: %v", res)
	}
	if chs, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindGroup, "billing", 0, 1); err != nil || len(chs) != 1 || chs[0].Reason != "" {
		t.Errorf("group_add without a note: changes %+v, %v; want one with no note", chs, err)
	}

	// An error answer is a tool error the agent can read.
	res = mcpTool(t, srv, "op_add", map[string]any{"name": "support.draft", "group": "support", "model": "small-1", "reason": "again"})
	if res["isError"] != true || !strings.Contains(mcpText(res), `"conflict"`) {
		t.Errorf("op_add of an operation that exists: %v", res)
	}

	// Step 14 as the spec words it, once the op set command is on main.
	if _, _, ok := catalog.Find([]string{"op", "set", "support.reply"}); ok {
		srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2",
			"--thinking-levels", "low,medium,high")
		srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-2", "--reason", "test")
		cliRow = mcpNewestChange(t, srv, core.KindOperation, "support.reply")
		res = mcpTool(t, srv, "op_set", map[string]any{"name": "support.reply", "model": "small-1", "reason": "test"})
		if res["isError"] == true {
			t.Fatalf("op_set: %s", mcpText(res))
		}
		mcpRow = mcpNewestChange(t, srv, core.KindOperation, "support.reply")
		if mcpRow.ID == cliRow.ID {
			t.Fatal("op_set over MCP wrote no change row")
		}
		mcpSameAudit(t, cliRow, mcpRow)
	}
}

// mcpPostRaw posts body to /mcp with the admin key, changed by the name, value pairs in header, and returns
// the response and the decoded body (nil when it is empty).
func mcpPostRaw(t *testing.T, srv *servertest.Server, body string, header ...string) (*http.Response, map[string]any) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/mcp", body, header...)
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("the answer is not JSON: %v: %s", err, raw)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q, want application/json", ct)
		}
	}
	return resp, out
}

// mcpErrorCode is the code of a JSON-RPC error answer, or 0.
func mcpErrorCode(out map[string]any) int {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(float64)
	return int(code)
}

// TestMCPHTTPTransport checks the HTTP rules of POST /mcp: the key, the methods, Origin, the size limit, the
// header checks, and a 2025-era client that opens with initialize.
func TestMCPHTTPTransport(t *testing.T) {
	srv := servertest.Start(t)

	status, _ := mcpSend(t, srv, "tools/list", nil, "Authorization", "")
	if status != http.StatusUnauthorized {
		t.Errorf("no key: status %d, want 401", status)
	}

	for _, method := range []string{"GET", "DELETE"} {
		resp, _ := srv.Do(t, method, "/mcp", "", "Authorization", "")
		if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" {
			t.Errorf("%s /mcp: status %d, Allow %q; want 405 and POST", method, resp.StatusCode, resp.Header.Get("Allow"))
		}
	}

	status, out := mcpSend(t, srv, "tools/list", nil, "Origin", "http://evil.example")
	if e, _ := out["error"].(map[string]any); status != http.StatusForbidden || e["code"] != "forbidden" {
		t.Errorf("a foreign Origin: status %d, answer %v; want 403 forbidden", status, out)
	}
	if status, out = mcpSend(t, srv, "tools/list", nil, "Origin", srv.URL); status != http.StatusOK || out["result"] == nil {
		t.Errorf("Origin %s: status %d, answer %v; want 200", srv.URL, status, out)
	}

	resp, out := mcpPostRaw(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+strings.Repeat(" ", 16<<20))
	if e, _ := out["error"].(map[string]any); resp.StatusCode != http.StatusBadRequest || e["code"] != "invalid" {
		t.Errorf("a body over 16 MiB: status %d, answer %v; want 400 invalid", resp.StatusCode, out)
	}

	if status, out = mcpSend(t, srv, "tools/list", nil, "Mcp-Method", ""); status != http.StatusBadRequest || mcpErrorCode(out) != -32020 {
		t.Errorf("no Mcp-Method: status %d, answer %v; want 400 and -32020", status, out)
	}

	// The name ".." makes a path the router redirects before any route runs: a tool error, never a success.
	if res := mcpTool(t, srv, "group_add", map[string]any{"name": "..", "reason": "r"}); res["isError"] != true || !strings.Contains(mcpText(res), `"not_found"`) {
		t.Errorf("group_add of ..: %v", res)
	}

	// A 2025-era client: initialize, the initialized notification, then a tool call, with no session.
	resp, out = mcpPostRaw(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",`+
		`"capabilities":{},"clientInfo":{"name":"test-agent","version":"1"}}}`)
	res, _ := out["result"].(map[string]any)
	if resp.StatusCode != http.StatusOK || res["protocolVersion"] != "2025-06-18" || resp.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("initialize: status %d, session %q, answer %v", resp.StatusCode, resp.Header.Get("Mcp-Session-Id"), out)
	}
	resp, out = mcpPostRaw(t, srv, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, "MCP-Protocol-Version", "2025-06-18")
	if resp.StatusCode != http.StatusAccepted || out != nil {
		t.Errorf("notifications/initialized: status %d, answer %v; want 202 and no body", resp.StatusCode, out)
	}
	resp, out = mcpPostRaw(t, srv, `{"jsonrpc":"2.0","id":"two","method":"tools/call","params":{"name":"group_add",`+
		`"arguments":{"name":"legacy","reason":"old client"}}}`, "MCP-Protocol-Version", "2025-06-18", "Mcp-Session-Id", "abc")
	res, _ = out["result"].(map[string]any)
	if _, modern := res["resultType"]; resp.StatusCode != http.StatusOK || out["id"] != "two" || res["isError"] != false || modern {
		t.Fatalf("a legacy tools/call: status %d, answer %v", resp.StatusCode, out)
	}
	if c := mcpNewestChange(t, srv, core.KindGroup, "legacy"); c.Reason != "old client" || c.ActorKind != "key" {
		t.Errorf("group legacy: the change row is %+v", c)
	}
}

// TestMCPChangeKeyNeedsOnBehalfOf checks the refusal of a change key's write without on-behalf-of: over MCP it names
// the argument, and over plain HTTP the header, as before. With on-behalf-of the same call writes.
func TestMCPChangeKeyNeedsOnBehalfOf(t *testing.T) {
	srv := servertest.Start(t)
	agent := viewsKey(t, srv, "agent", core.RoleChange)
	call := func(args map[string]any) map[string]any {
		t.Helper()
		status, out := mcpSend(t, srv, "tools/call", map[string]any{"name": "group_add", "arguments": args}, "Authorization", "Bearer "+agent)
		res, _ := out["result"].(map[string]any)
		if status != http.StatusOK || res == nil {
			t.Fatalf("tools/call group_add: status %d, answer %v", status, out)
		}
		return res
	}
	res := call(map[string]any{"name": "support", "reason": "a group for support"})
	if text := mcpText(res); res["isError"] != true || !strings.Contains(text, `"invalid"`) ||
		!strings.Contains(text, "on-behalf-of is required for a change key") || strings.Contains(text, core.HeaderOnBehalf) {
		t.Errorf("group_add without on-behalf-of: isError %v, %s", res["isError"], text)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`, "Authorization", "Bearer "+agent, core.HeaderReason, "r")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), core.HeaderOnBehalf+" is required for a change key") {
		t.Errorf("PUT without the header: %d %s", resp.StatusCode, body)
	}
	if res = call(map[string]any{"name": "support", "reason": "a group for support", "on-behalf-of": "OPS-7"}); res["isError"] != false {
		t.Errorf("group_add with on-behalf-of: %s", mcpText(res))
	}
}

// TestMCPListToolsAnswerLists checks the list tools whose route answers a whole object, against a real server: each
// answers {"<items>": [...]}, never the object.
func TestMCPListToolsAnswerLists(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "member", "set", "ana@example.com", "--role", "admin", "--reason", "first admin")
	for tool, want := range map[string]string{
		"member_list":        `{"members":[{"who":"ana@example.com","role":"admin"}]}`,
		"channel_list":       `{"channels":[]}`,
		"otel_exporter_list": `{"exporters":[]}`,
	} {
		res := mcpTool(t, srv, tool, map[string]any{})
		var got, exp any
		if err := json.Unmarshal([]byte(mcpText(res)), &got); err != nil || res["isError"] != false {
			t.Fatalf("%s: %v %s", tool, err, mcpText(res))
		}
		_ = json.Unmarshal([]byte(want), &exp)
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("%s: %s, want %s", tool, mcpText(res), want)
		}
	}
}
