// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const showTrace = "0af7651916cd43dd8448eb211c80319c" // examples/traces/agent-run.json

// traces show builds GET /admin/v1/traces/<id>, with text=true for --text, or one span's route for --span.
func TestTracesShowBuild(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"traces", "show"})
	if !ok || cmd.Write || cmd.Mutates || cmd.CLIOnly || catalog.ToolName(cmd) != "traces_show" {
		t.Fatalf("traces show: found %v, write %v, mutates %v, CLI only %v; want the read tool traces_show", ok, cmd.Write, cmd.Mutates, cmd.CLIOnly)
	}
	req, err := cmd.Prepare(catalog.Values{"trace-id": showTrace, "text": true})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/traces/"+showTrace || req.Query.Get("text") != "true" {
		t.Fatalf("--text: %v %s %s %v", err, req.Method, req.Path, req.Query)
	}
	if req, err = cmd.Prepare(catalog.Values{"trace-id": showTrace}); err != nil || len(req.Query) != 0 {
		t.Fatalf("no --text: %v %v", err, req.Query)
	}
	req, err = cmd.Prepare(catalog.Values{"trace-id": showTrace, "span": "00f067aa0ba90204"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/traces/"+showTrace+"/spans/00f067aa0ba90204" {
		t.Fatalf("--span: %v %s %s", err, req.Method, req.Path)
	}
	if req, err = cmd.Prepare(catalog.Values{"trace-id": "a/b"}); err != nil || req.Path != "/admin/v1/traces/a%2Fb" {
		t.Fatalf("escaping: %v %s", err, req.Path)
	}
	if _, err := cmd.Prepare(catalog.Values{}); err == nil || !strings.HasPrefix(err.Error(), "<trace-id> is required: bobr traces show") {
		t.Fatalf("no id: %v", err)
	}
}

// Acceptance step 11: traces show T --text prints the failing steps first, S5 with its error text, then the tree with
// the gateway call and its two attempts under S6; the MCP tool traces_show answers what --json prints.
func TestTracesShowCLI(t *testing.T) {
	srv := servertest.Start(t)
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
	if resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderTraceParent, "00-"+showTrace+"-00f067aa0ba90205-01"); resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	// The stored summary, so two reads answer the same trace (a summary built on the spot carries its time).
	for deadline := time.Now().Add(20 * time.Second); ; {
		if _, err := srv.Store.RefreshTraces(t.Context(), 1000); err != nil {
			t.Fatal(err)
		}
		if s, err := srv.Store.GetTrace(t.Context(), "demo", showTrace); err == nil && s.Calls == 2 && s.Spans == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no summary of 6 spans and 2 calls after 20 seconds")
		}
		time.Sleep(50 * time.Millisecond)
	}

	out := srv.MustCLI(t, "traces", "show", showTrace, "--text")
	lines := strings.Split(out, "\n")
	if !strings.HasPrefix(lines[0], "TRACE "+showTrace+"  invoke_agent support-bot  error  ") || lines[1] != "FAILING" {
		t.Fatalf("header:\n%s", out)
	}
	if !strings.Contains(lines[2], "execute_tool refund") || !strings.Contains(lines[2], "PermissionDenied") ||
		!strings.Contains(lines[2], "refund not allowed for order 1234") {
		t.Fatalf("first failing line %q", lines[2])
	}
	tree := strings.Index(out, "\nTREE\n")
	if tree < strings.Index(out, "FAILING") {
		t.Fatalf("no TREE after FAILING:\n%s", out)
	}
	var spans, s6 int
	tl := strings.Split(out[tree+len("\nTREE\n"):], "\n")
	for i, l := range tl {
		f := strings.TrimSpace(l)
		for _, typ := range []string{"agent ", "generation ", "tool ", "retriever "} {
			if strings.HasPrefix(f, typ) {
				spans++
			}
		}
		if strings.HasPrefix(f, "generation chat") {
			s6 = i // the second chat span, S6, is the last
		}
	}
	if spans != 6 || s6+3 >= len(tl) {
		t.Fatalf("%d span lines:\n%s", spans, out)
	}
	call, tier0, tier1 := strings.TrimSpace(tl[s6+1]), strings.TrimSpace(tl[s6+2]), strings.TrimSpace(tl[s6+3])
	if !strings.HasPrefix(call, "call support.reply  ok  ") || !strings.HasSuffix(call, "  fell back") ||
		!strings.HasPrefix(tier0, "tier 0  fake-a  ") || !strings.Contains(tier0, "rate_limit") || !strings.HasPrefix(tier1, "tier 1  fake-b  ") ||
		indent(tl[s6+1]) != indent(tl[s6])+2 || indent(tl[s6+2]) != indent(tl[s6])+4 {
		t.Fatalf("under S6:\n%s\n%s\n%s\n%s", tl[s6], tl[s6+1], tl[s6+2], tl[s6+3])
	}
	if !strings.Contains(out, "in:  {\"gen_ai.tool.call.arguments\"") {
		t.Errorf("--text: no input of S3:\n%s", out)
	}

	// The MCP tool answers the body traces show --text --json prints.
	cli := srv.MustCLI(t, "traces", "show", showTrace, "--text", "--json")
	const version = "2026-07-28"
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "traces_show", "arguments": map[string]any{"trace-id": showTrace, "text": true},
		"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientCapabilities": map[string]any{}},
	}})
	resp, body := srv.Do(t, "POST", "/mcp", string(raw), "Accept", "application/json, text/event-stream", "MCP-Protocol-Version", version,
		"Mcp-Method", "tools/call", "Mcp-Name", "traces_show")
	var res struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &res); err != nil || resp.StatusCode != http.StatusOK || res.Result.IsError || len(res.Result.Content) == 0 {
		t.Fatalf("traces_show: %d %s", resp.StatusCode, body)
	}
	var fromCLI, fromMCP map[string]any
	if json.Unmarshal([]byte(cli), &fromCLI) != nil || json.Unmarshal([]byte(res.Result.Content[0].Text), &fromMCP) != nil ||
		!reflect.DeepEqual(fromCLI, fromMCP) {
		t.Fatalf("traces_show differs from --json:\n%s\n%s", res.Result.Content[0].Text, cli)
	}
	failing, _ := fromMCP["failing"].([]any)
	if first, _ := failing[0].(map[string]any); first["name"] != "execute_tool refund" || first["error_text"] != "refund not allowed for order 1234" {
		t.Fatalf("traces_show failing %v", failing)
	}

	// --span prints the one span's answer as JSON.
	out = srv.MustCLI(t, "traces", "show", showTrace, "--span", "00f067aa0ba90204")
	var span struct {
		Span       core.SpanRecord `json:"span"`
		TextFormat string          `json:"text_format"`
	}
	if err := json.Unmarshal([]byte(out), &span); err != nil || span.Span.Name != "execute_tool refund" || span.TextFormat != "span" {
		t.Fatalf("--span: %v\n%s", err, out)
	}
}

// Text apps send cannot drive the terminal: escape codes, bell and bidi overrides in a failing step's error text,
// a span's name and output, and a call node's fields print as U+FFFD.
func TestTracesShowPrintable(t *testing.T) {
	cmd, _, _ := catalog.Find([]string{"traces", "show"})
	const evil = `order \u001b[2K\u001b[1A\u001b]0;pwned\u0007 hidden \u202eevil`
	body := `{"trace":{"trace_id":"` + showTrace + `","name":"run ` + evil + `","status":"error"},
		"failing":[{"id":"00f067aa0ba90204","kind":"span","type":"tool","name":"refund ` + evil + `","error_type":"E` + evil + `","error_text":"` + evil + `"}],
		"spans":[{"span_id":"b7ad6b7169203331","type":"agent","name":"root ` + evil + `","status":"error","model":"m` + evil + `","input":"in","output":"line 1\n` + evil + `"}],
		"calls":[{"node_id":"aa","parent_span_id":"b7ad6b7169203331","operation":"op ` + evil + `","status":"error","model":"m` + evil + `",
			"attempts":[{"tier":0,"vendor":"v` + evil + `","vendor_model":"vm` + evil + `","status":"error","error_kind":"k` + evil + `"}],"output":"` + evil + `"}]}`
	var out strings.Builder
	if err := cmd.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.ContainsAny(got, "\x1b\x07\u202e") {
		t.Fatalf("control characters reach the terminal:\n%q", got)
	}
	if !strings.Contains(got, "order \ufffd[2K") || !strings.Contains(got, "hidden \ufffdevil") {
		t.Fatalf("output:\n%s", got)
	}
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }
