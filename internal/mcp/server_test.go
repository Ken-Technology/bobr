// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// mcpTestCommands are two commands made for these tests; they are not in the catalog.
func mcpTestCommands() []catalog.Command {
	return []catalog.Command{
		{
			Path: []string{"thing", "show"}, Summary: "Show a thing",
			Args: []catalog.Arg{{Name: "name", Kind: catalog.ArgString, Positional: true, Required: true, Help: "thing name"}},
			Build: func(v catalog.Values) (catalog.Request, error) {
				return catalog.Request{Method: "GET", Path: "/admin/v1/objects/thing/" + v.String("name")}, nil
			},
		},
		{
			Path: []string{"thing", "add"}, Summary: "Add a thing", Write: true,
			Args: []catalog.Arg{
				{Name: "name", Kind: catalog.ArgString, Positional: true, Required: true},
				{Name: "max-tokens", Kind: catalog.ArgInt, Default: "512"},
				{Name: "owner", Kind: catalog.ArgList},
				{Name: "notes", Kind: catalog.ArgString, File: true, Help: "a file of notes, or - for standard input"},
			},
			Build: func(v catalog.Values) (catalog.Request, error) {
				return catalog.Request{Method: "PUT", Path: "/admin/v1/objects/thing/" + v.String("name"),
					Body: map[string]any{"max_tokens": v.Int("max-tokens"), "owners": v.List("owner")}}, nil
			},
		},
	}
}

// mcpFakeDoer records each request and answers with status and body, or with err.
type mcpFakeDoer struct {
	got    []catalog.Request
	status int
	body   string
	err    error
}

func (d *mcpFakeDoer) Do(_ context.Context, req catalog.Request) (int, []byte, error) {
	d.got = append(d.got, req)
	if d.err != nil {
		return 0, nil, d.err
	}
	return d.status, []byte(d.body), nil
}

// mcpMeta is the _meta a modern request carries.
func mcpMeta(version string) map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
}

// mcpMessage is one JSON-RPC message; a nil id makes it a notification.
func mcpMessage(id any, method string, params map[string]any) []byte {
	m := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != nil {
		m["id"] = id
	}
	if params != nil {
		m["params"] = params
	}
	b, _ := json.Marshal(m)
	return b
}

// mcpHeaders is the header of a modern HTTP request, changed by name, value pairs ("" drops the name).
func mcpHeaders(method string, pairs ...string) http.Header {
	h := http.Header{}
	h.Set("MCP-Protocol-Version", "2026-07-28")
	h.Set("Mcp-Method", method)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			h.Del(pairs[i])
		} else {
			h.Set(pairs[i], pairs[i+1])
		}
	}
	return h
}

// mcpAnswer decodes a reply: its JSON-RPC error code (0 when it has none) and its result.
func mcpAnswer(t *testing.T, r mcp.Reply) (int, map[string]any) {
	t.Helper()
	var out struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil {
		t.Fatalf("the reply is not JSON: %v: %q", err, r.Body)
	}
	if out.Error != nil {
		return out.Error.Code, nil
	}
	return 0, out.Result
}

// TestHandleHTTPRules checks the modern Streamable HTTP rules, one message at a time.
func TestHandleHTTPRules(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "test")
	list := map[string]any{"_meta": mcpMeta("2026-07-28")}
	show := map[string]any{"name": "thing_show", "arguments": map[string]any{"name": "a"}, "_meta": mcpMeta("2026-07-28")}
	cases := []struct {
		name   string
		msg    []byte
		h      http.Header
		status int
		code   int // the JSON-RPC error code; 0 for a result
	}{
		{"discover", mcpMessage(7, "server/discover", list), mcpHeaders("server/discover"), 200, 0},
		{"list", mcpMessage(7, "tools/list", list), mcpHeaders("tools/list"), 200, 0},
		{"call", mcpMessage(7, "tools/call", show), mcpHeaders("tools/call", "Mcp-Name", "thing_show"), 200, 0},
		{"Mcp-Name in base64", mcpMessage("x-1", "tools/call", show), mcpHeaders("tools/call", "Mcp-Name", "=?base64?dGhpbmdfc2hvdw==?="), 200, 0},
		{"no Mcp-Name", mcpMessage(7, "tools/call", show), mcpHeaders("tools/call"), 400, -32020},
		{"Mcp-Name not base64", mcpMessage(7, "tools/call", show), mcpHeaders("tools/call", "Mcp-Name", "=?base64?!!thing_show?="), 400, -32020},
		{"another Mcp-Name", mcpMessage(7, "tools/call", show), mcpHeaders("tools/call", "Mcp-Name", "thing_add"), 400, -32020},
		{"no Mcp-Method", mcpMessage(7, "tools/list", list), mcpHeaders("tools/list", "Mcp-Method", ""), 400, -32020},
		{"another Mcp-Method", mcpMessage(7, "tools/list", list), mcpHeaders("tools/call"), 400, -32020},
		{"no version header", mcpMessage(7, "tools/list", list), mcpHeaders("tools/list", "MCP-Protocol-Version", ""), 400, -32020},
		{"unsupported version", mcpMessage(7, "tools/list", map[string]any{"_meta": mcpMeta("1900-01-01")}),
			mcpHeaders("tools/list", "MCP-Protocol-Version", "1900-01-01"), 400, -32022},
		{"no client capabilities", mcpMessage(7, "tools/list", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28"}}),
			mcpHeaders("tools/list"), 400, -32602},
		{"ping is gone", mcpMessage(7, "ping", list), mcpHeaders("ping"), 404, -32601},
		{"unknown tool", mcpMessage(7, "tools/call", map[string]any{"name": "nope", "_meta": mcpMeta("2026-07-28")}),
			mcpHeaders("tools/call", "Mcp-Name", "nope"), 400, -32602},
		{"null id", []byte(`{"jsonrpc":"2.0","id":null,"method":"tools/list"}`), mcpHeaders("tools/list"), 400, -32600},
		{"batch", []byte("[" + string(mcpMessage(7, "tools/list", list)) + "]"), mcpHeaders("tools/list"), 400, -32600},
		{"not JSON", []byte(`{"jsonrpc":`), mcpHeaders("tools/list"), 400, -32700},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &mcpFakeDoer{status: 200, body: `{"name": "a"}`}
			r := s.Handle(context.Background(), d, c.msg, c.h)
			if code, _ := mcpAnswer(t, r); r.Status != c.status || code != c.code {
				t.Errorf("status %d, code %d; want %d and %d\nbody: %s", r.Status, code, c.status, c.code, r.Body)
			}
		})
	}

	r := s.Handle(context.Background(), &mcpFakeDoer{}, mcpMessage(nil, "notifications/initialized", nil), http.Header{})
	if r.Status != http.StatusAccepted || r.Body != nil {
		t.Errorf("a notification: status %d, body %q; want 202 and no body", r.Status, r.Body)
	}
}

// TestToolCalls checks how tools/call turns arguments into one admin request, and the answer into a result.
func TestToolCalls(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "test")
	call := func(d *mcpFakeDoer, name string, args map[string]any) (bool, string) {
		t.Helper()
		params := map[string]any{"name": name, "arguments": args, "_meta": mcpMeta("2026-07-28")}
		r := s.Handle(context.Background(), d, mcpMessage(7, "tools/call", params), nil)
		code, res := mcpAnswer(t, r)
		if code != 0 {
			t.Fatalf("tools/call %s: error %d: %s", name, code, r.Body)
		}
		content, _ := res["content"].([]any)
		if len(content) != 1 {
			t.Fatalf("tools/call %s: content %v, want one block", name, res["content"])
		}
		block, _ := content[0].(map[string]any)
		text, _ := block["text"].(string)
		isErr, _ := res["isError"].(bool)
		return isErr, text
	}

	d := &mcpFakeDoer{status: 200, body: `{"changed":true}`}
	isErr, text := call(d, "thing_add", map[string]any{"name": "a", "owner": []any{"x", "y"}, "reason": "why", "dry-run": true})
	if isErr || !strings.Contains(text, `"changed": true`) || len(d.got) != 1 {
		t.Fatalf("thing_add: isError %v, text %q, %d requests", isErr, text, len(d.got))
	}
	req := d.got[0]
	body, _ := json.Marshal(req.Body)
	if req.Method != "PUT" || req.Header["X-Bobr-Reason"] != "why" || req.Query.Get("dry_run") != "true" ||
		string(body) != `{"max_tokens":512,"owners":["x","y"]}` {
		t.Errorf("thing_add sent %+v with body %s", req, body)
	}

	for _, c := range []struct {
		name string
		args map[string]any
		want string // a word the usage message must hold
	}{
		{"a string for an int", map[string]any{"name": "a", "reason": "r", "max-tokens": "3"}, "max-tokens"},
		{"a fraction for an int", map[string]any{"name": "a", "reason": "r", "max-tokens": 3.5}, "max-tokens"},
		{"an unknown argument", map[string]any{"name": "a", "reason": "r", "colour": "red"}, "colour"},
		{"no name", map[string]any{"reason": "r"}, "name"},
		{"- for a File argument", map[string]any{"name": "a", "reason": "r", "notes": "-"}, "notes"},
		{"a line break in reason", map[string]any{"name": "a", "reason": "why\nnot"}, "note must not hold control characters"},
		{"a line break in note", map[string]any{"name": "a", "note": "why\nnot"}, "note must not hold control characters"},
		{"a line break in on-behalf-of", map[string]any{"name": "a", "reason": "r", "on-behalf-of": "OPS\r\n7"}, "on-behalf-of must not hold control characters"},
		{"a string for a bool", map[string]any{"name": "a", "reason": "r", "dry-run": "yes"}, "dry-run"},
		{"a number in a list", map[string]any{"name": "a", "reason": "r", "owner": []any{"x", 1}}, "owner"},
		{"a string for a list", map[string]any{"name": "a", "reason": "r", "owner": "x"}, "owner"},
	} {
		d := &mcpFakeDoer{status: 200, body: `{}`}
		if isErr, text := call(d, "thing_add", c.args); !isErr || !strings.Contains(text, `"usage"`) || !strings.Contains(text, c.want) || len(d.got) != 0 {
			t.Errorf("%s: isError %v, text %q, %d requests; want a usage error naming %s and no request", c.name, isErr, text, len(d.got), c.want)
		}
	}

	// The note is optional: with none, or a blank one, the write is sent with no X-Bobr-Reason. note wins over
	// reason, its older name.
	for _, c := range []struct {
		name string
		args map[string]any
		want string // "" means no header
	}{
		{"no note", map[string]any{"name": "a"}, ""},
		{"a blank note", map[string]any{"name": "a", "note": "  "}, ""},
		{"a note", map[string]any{"name": "a", "note": " swap "}, "swap"},
		{"the older name", map[string]any{"name": "a", "reason": "old"}, "old"},
		{"note wins", map[string]any{"name": "a", "note": "n", "reason": "r"}, "n"},
	} {
		d := &mcpFakeDoer{status: 200, body: `{}`}
		isErr, text := call(d, "thing_add", c.args)
		if isErr || len(d.got) != 1 {
			t.Errorf("%s: isError %v, text %q, %d requests; want one request", c.name, isErr, text, len(d.got))
			continue
		}
		if got, has := d.got[0].Header["X-Bobr-Reason"]; got != c.want || (c.want == "" && has) {
			t.Errorf("%s: sent X-Bobr-Reason %q (set %v), want %q", c.name, got, has, c.want)
		}
	}

	// A File argument takes the content itself, and its description says so.
	d = &mcpFakeDoer{status: 200, body: `{}`}
	if isErr, text := call(d, "thing_add", map[string]any{"name": "a", "reason": "r", "notes": "line one\nline two"}); isErr || len(d.got) != 1 {
		t.Errorf("a File argument's content: isError %v, text %q, %d requests", isErr, text, len(d.got))
	}
	add, _ := s.Tools()[0].InputSchema["properties"].(map[string]any)
	if notes, _ := add["notes"].(map[string]any); notes["description"] != "a file of notes, or - for standard input. Give the file's content, not a path." {
		t.Errorf("notes: description %q", notes["description"])
	}

	d = &mcpFakeDoer{status: 404, body: `{"error":{"code":"not_found","message":"no thing a"}}`}
	if isErr, text := call(d, "thing_show", map[string]any{"name": "a"}); !isErr || !strings.Contains(text, "not_found") {
		t.Errorf("an error answer: isError %v, text %q; want a tool error with the body", isErr, text)
	}
	// A redirect is the router's, before any route ran: never a success.
	for _, status := range []int{301, 307, 308} {
		d = &mcpFakeDoer{status: status}
		if isErr, text := call(d, "thing_add", map[string]any{"name": "..", "reason": "r"}); !isErr || !strings.Contains(text, `"not_found"`) {
			t.Errorf("a %d answer: isError %v, text %q; want a not_found tool error", status, isErr, text)
		}
	}
	// An empty answer body is {}.
	d = &mcpFakeDoer{status: 204}
	if isErr, text := call(d, "thing_show", map[string]any{"name": "a"}); isErr || text != "{}" {
		t.Errorf("an empty answer: isError %v, text %q; want {}", isErr, text)
	}
	d = &mcpFakeDoer{err: errors.New("cannot reach bobr at http://127.0.0.1:9: connection refused")}
	if isErr, text := call(d, "thing_show", map[string]any{"name": "a"}); !isErr || !strings.Contains(text, `"unreachable"`) {
		t.Errorf("no answer: isError %v, text %q; want an unreachable tool error", isErr, text)
	}
}

// mcpReply decodes a whole reply: the id as it came back, the error (nil when there is none) and the result.
func mcpReply(t *testing.T, r mcp.Reply) (id json.RawMessage, rpcErr map[string]any, result map[string]any) {
	t.Helper()
	var out struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  map[string]any  `json:"result"`
		Error   map[string]any  `json:"error"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil {
		t.Fatalf("the reply is not JSON: %v: %q", err, r.Body)
	}
	if out.JSONRPC != "2.0" {
		t.Errorf("the reply's jsonrpc is %q: %s", out.JSONRPC, r.Body)
	}
	return out.ID, out.Error, out.Result
}

// mcpToolNamed returns the tool called name from a tools/list result.
func mcpToolNamed(t *testing.T, res map[string]any, name string) map[string]any {
	t.Helper()
	tools, _ := res["tools"].([]any)
	for _, x := range tools {
		if tool, _ := x.(map[string]any); tool["name"] == name {
			return tool
		}
	}
	t.Fatalf("no tool %s in %v", name, res["tools"])
	return nil
}

// mcpJSON is v as it decodes from JSON, so it compares with what a reply decodes to.
func mcpJSON(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestListAndDiscover checks the modern tools/list and server/discover results and the tool schemas.
func TestListAndDiscover(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "1.2.3")
	ctx := context.Background()
	meta := map[string]any{"_meta": mcpMeta("2026-07-28")}
	serverInfo := map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "bobr", "version": "1.2.3"}}

	r := s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(1, "tools/list", meta), mcpHeaders("tools/list"))
	_, rpcErr, res := mcpReply(t, r)
	if r.Status != 200 || rpcErr != nil {
		t.Fatalf("tools/list: status %d: %s", r.Status, r.Body)
	}
	if res["resultType"] != "complete" || res["ttlMs"] != 300000.0 || res["cacheScope"] != "public" ||
		!reflect.DeepEqual(res["_meta"], serverInfo) {
		t.Errorf("tools/list: %s", r.Body)
	}
	if _, ok := res["nextCursor"]; ok {
		t.Errorf("tools/list has a nextCursor: %s", r.Body)
	}
	tools, _ := res["tools"].([]any)
	var names []string
	for _, x := range tools {
		tool, _ := x.(map[string]any)
		names = append(names, tool["name"].(string))
	}
	if !reflect.DeepEqual(names, []string{"thing_add", "thing_show"}) {
		t.Errorf("tools %v, want thing_add then thing_show", names)
	}

	add := mcpToolNamed(t, res, "thing_add")
	if add["title"] != "bobr thing add" || !strings.Contains(add["description"].(string), "An audited write: note (optional) says why") {
		t.Errorf("thing_add: title %v, description %v", add["title"], add["description"])
	}
	schema, _ := add["inputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Errorf("thing_add schema: %v", schema)
	}
	if want := mcpJSON(t, map[string]any{"type": "integer", "default": 512}); !reflect.DeepEqual(props["max-tokens"], want) {
		t.Errorf("thing_add max-tokens: %v, want %v", props["max-tokens"], want)
	}
	if want := mcpJSON(t, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}); !reflect.DeepEqual(props["owner"], want) {
		t.Errorf("thing_add owner: %v, want %v", props["owner"], want)
	}
	for _, name := range []string{"name", "note", "reason", "on-behalf-of", "dry-run"} {
		if props[name] == nil {
			t.Errorf("thing_add has no property %s: %v", name, props)
		}
	}
	if dry, _ := props["dry-run"].(map[string]any); dry["type"] != "boolean" {
		t.Errorf("thing_add dry-run: %v", props["dry-run"])
	}
	if !reflect.DeepEqual(schema["required"], []any{"name"}) {
		t.Errorf("thing_add required %v, want [name]", schema["required"])
	}
	if note, _ := props["note"].(map[string]any); note["description"] != catalog.NoteHelp {
		t.Errorf("thing_add note: %v, want the help %q", props["note"], catalog.NoteHelp)
	}
	if reason, _ := props["reason"].(map[string]any); reason["description"] != "the older name of note" {
		t.Errorf("thing_add reason: %v, want it named the older name of note", props["reason"])
	}
	if want := mcpJSON(t, map[string]any{"readOnlyHint": false, "destructiveHint": true}); !reflect.DeepEqual(add["annotations"], want) {
		t.Errorf("thing_add annotations %v, want %v", add["annotations"], want)
	}

	show := mcpToolNamed(t, res, "thing_show")
	showSchema, _ := show["inputSchema"].(map[string]any)
	if !reflect.DeepEqual(showSchema["required"], []any{"name"}) {
		t.Errorf("thing_show required %v, want [name]", showSchema["required"])
	}
	if showProps, _ := showSchema["properties"].(map[string]any); !reflect.DeepEqual(showProps["name"], mcpJSON(t, map[string]any{"type": "string", "description": "thing name"})) {
		t.Errorf("thing_show name: %v", showProps["name"])
	}
	if show["description"] != "Show a thing" {
		t.Errorf("thing_show description %q", show["description"])
	}
	if want := mcpJSON(t, map[string]any{"readOnlyHint": true, "destructiveHint": false}); !reflect.DeepEqual(show["annotations"], want) {
		t.Errorf("thing_show annotations %v, want %v", show["annotations"], want)
	}

	// The legacy tools/list carries the same tools.
	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(2, "tools/list", nil), nil)
	_, rpcErr, legacy := mcpReply(t, r)
	if rpcErr != nil || !reflect.DeepEqual(legacy["tools"], res["tools"]) {
		t.Errorf("legacy tools/list differs from the modern one: %s", r.Body)
	}

	// bobr hands out no cursor, so any cursor is unknown.
	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(3, "tools/list", map[string]any{"cursor": "x", "_meta": mcpMeta("2026-07-28")}), mcpHeaders("tools/list"))
	if code, _ := mcpAnswer(t, r); code != -32602 || r.Status != 400 {
		t.Errorf("a cursor: status %d, code %d; want 400 and -32602", r.Status, code)
	}

	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage("d", "server/discover", meta), mcpHeaders("server/discover"))
	id, rpcErr, res := mcpReply(t, r)
	if r.Status != 200 || rpcErr != nil || string(id) != `"d"` {
		t.Fatalf("server/discover: status %d: %s", r.Status, r.Body)
	}
	if !reflect.DeepEqual(res["supportedVersions"], mcpJSON(t, mcp.Versions)) ||
		!reflect.DeepEqual(res["capabilities"], mcpJSON(t, map[string]any{"tools": map[string]any{}})) ||
		res["resultType"] != "complete" || res["ttlMs"] != 3600000.0 || res["cacheScope"] != "public" ||
		!reflect.DeepEqual(res["_meta"], serverInfo) || !strings.Contains(res["instructions"].(string), "audited write") {
		t.Errorf("server/discover: %s", r.Body)
	}

	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(4, "tools/list", map[string]any{"_meta": mcpMeta("1900-01-01")}), nil)
	_, rpcErr, _ = mcpReply(t, r)
	data, _ := rpcErr["data"].(map[string]any)
	if rpcErr["code"] != -32022.0 || !reflect.DeepEqual(data["supported"], mcpJSON(t, mcp.Versions)) || data["requested"] != "1900-01-01" {
		t.Errorf("an unsupported version: %s", r.Body)
	}
}

// TestLegacy checks the 2025-era handshake and methods.
func TestLegacy(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "1.2.3")
	ctx := context.Background()
	initialize := func(version string) map[string]any {
		t.Helper()
		params := map[string]any{"protocolVersion": version, "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "test-agent", "version": "1"}}
		r := s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(1, "initialize", params), nil)
		_, rpcErr, res := mcpReply(t, r)
		if r.Status != 200 || rpcErr != nil {
			t.Fatalf("initialize %s: status %d: %s", version, r.Status, r.Body)
		}
		return res
	}
	res := initialize("2025-06-18")
	info, _ := res["serverInfo"].(map[string]any)
	if res["protocolVersion"] != "2025-06-18" || info["name"] != "bobr" || info["version"] != "1.2.3" {
		t.Errorf("initialize 2025-06-18: %v", res)
	}
	if !reflect.DeepEqual(res["capabilities"], mcpJSON(t, map[string]any{"tools": map[string]any{"listChanged": false}})) ||
		res["instructions"] == nil || res["resultType"] != nil || res["_meta"] != nil {
		t.Errorf("initialize: %v", res)
	}
	if res := initialize("2024-11-05"); res["protocolVersion"] != "2025-11-25" {
		t.Errorf("initialize 2024-11-05 answered %v, want 2025-11-25", res["protocolVersion"])
	}

	r := s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(2, "tools/list", nil), nil)
	_, _, res = mcpReply(t, r)
	for _, k := range []string{"resultType", "ttlMs", "cacheScope", "_meta"} {
		if _, ok := res[k]; ok {
			t.Errorf("legacy tools/list has %s: %s", k, r.Body)
		}
	}
	if tools, _ := res["tools"].([]any); len(tools) != 2 {
		t.Errorf("legacy tools/list: %s", r.Body)
	}

	call := mcpMessage(3, "tools/call", map[string]any{"name": "thing_show", "arguments": map[string]any{"name": "a"}})
	legacyHeader := http.Header{"Mcp-Protocol-Version": {"2025-06-18"}}
	for _, h := range []http.Header{nil, legacyHeader} {
		d := &mcpFakeDoer{status: 200, body: `{"name":"a"}`}
		r = s.Handle(ctx, d, call, h)
		_, rpcErr, res := mcpReply(t, r)
		if r.Status != 200 || rpcErr != nil || res["isError"] != false || len(d.got) != 1 || res["resultType"] != nil {
			t.Errorf("legacy tools/call with header %v: status %d: %s", h, r.Status, r.Body)
		}
	}

	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(4, "ping", nil), legacyHeader)
	if _, rpcErr, res := mcpReply(t, r); r.Status != 200 || rpcErr != nil || len(res) != 0 || !bytes.Contains(r.Body, []byte(`"result":{}`)) {
		t.Errorf("ping: status %d: %s", r.Status, r.Body)
	}

	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(5, "resources/list", nil), legacyHeader)
	if code, _ := mcpAnswer(t, r); code != -32601 || r.Status != 200 {
		t.Errorf("an unknown legacy method: status %d, code %d; want 200 and -32601", r.Status, code)
	}

	// A legacy unknown tool is a protocol error with status 200.
	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(6, "tools/call", map[string]any{"name": "nope"}), legacyHeader)
	if code, _ := mcpAnswer(t, r); code != -32602 || r.Status != 200 {
		t.Errorf("a legacy unknown tool: status %d, code %d; want 200 and -32602", r.Status, code)
	}

	r = s.Handle(ctx, &mcpFakeDoer{}, mcpMessage(7, "tools/list", nil), http.Header{"Mcp-Protocol-Version": {"1900-01-01"}})
	if code, _ := mcpAnswer(t, r); code != -32600 || r.Status != 400 {
		t.Errorf("an unknown version header: status %d, code %d; want 400 and -32600", r.Status, code)
	}
}

// TestJSONRPCRules checks the message checks both eras share.
func TestJSONRPCRules(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "test")
	for _, c := range []struct {
		name string
		msg  string
		code int
		id   string // the id the answer must carry
	}{
		{"a fraction id", `{"jsonrpc":"2.0","id":1.5,"method":"ping"}`, -32600, "null"},
		{"an object id", `{"jsonrpc":"2.0","id":{},"method":"ping"}`, -32600, "null"},
		{"jsonrpc 1.0", `{"jsonrpc":"1.0","id":3,"method":"ping"}`, -32600, "3"},
		{"no method", `{"jsonrpc":"2.0","id":"a"}`, -32600, `"a"`},
		{"params not an object", `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":[1]}`, -32600, "3"},
		{"not an object", `"ping"`, -32600, "null"},
		{"a big id", `{"jsonrpc":"2.0","id":-12345678901234567890,"method":"ping"}`, 0, "-12345678901234567890"},
		{"arguments not an object", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"thing_show","arguments":"a"}}`, -32602, "3"},
		{"no name", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"arguments":{}}}`, -32602, "3"},
	} {
		r := s.Handle(context.Background(), &mcpFakeDoer{status: 200}, []byte(c.msg), nil)
		id, rpcErr, _ := mcpReply(t, r)
		code := 0
		if rpcErr != nil {
			code = int(rpcErr["code"].(float64))
		}
		if code != c.code || string(id) != c.id {
			t.Errorf("%s: code %d, id %s; want %d and %s\nbody: %s", c.name, code, id, c.code, c.id, r.Body)
		}
	}

	// A notification gets no answer, whatever its method and era.
	for _, msg := range []string{`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
		`{"jsonrpc":"2.0","method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01"}}}`} {
		if r := s.Handle(context.Background(), &mcpFakeDoer{}, []byte(msg), mcpHeaders("x")); r.Status != 202 || r.Body != nil {
			t.Errorf("notification %s: status %d, body %s", msg, r.Status, r.Body)
		}
	}
}

// TestServeStdio checks one answer line per request line, in order, with no limit on a line's length.
func TestServeStdio(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "test")
	meta := mcpMeta("2026-07-28")
	meta["io.modelcontextprotocol/clientInfo"] = map[string]any{"name": strings.Repeat("a", 70000), "version": "1"}
	in := strings.Join([]string{
		string(mcpMessage(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}})),
		string(mcpMessage(nil, "notifications/initialized", nil)),
		"",
		string(mcpMessage("two", "tools/list", map[string]any{"_meta": meta})),
	}, "\n")
	var out bytes.Buffer
	if err := s.ServeStdio(context.Background(), strings.NewReader(in), &out, &mcpFakeDoer{}); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 || !strings.HasSuffix(out.String(), "\n") {
		t.Fatalf("%d lines out, want 2:\n%s", len(lines), out.String())
	}
	for i, want := range []string{"1", `"two"`} {
		id, rpcErr, res := mcpReply(t, mcp.Reply{Body: []byte(lines[i])})
		if string(id) != want || rpcErr != nil || res == nil {
			t.Errorf("line %d: id %s, want %s: %s", i+1, id, want, lines[i])
		}
	}
}

// TestCatalogTools builds the tools of the real catalog.
func TestCatalogTools(t *testing.T) {
	cmds := catalog.All()
	s := mcp.New(cmds, "test")
	tools := s.Tools()
	served := 0
	for _, c := range cmds {
		if !c.CLIOnly {
			served++
		}
	}
	if len(tools) != served {
		t.Fatalf("%d tools for %d commands served over MCP", len(tools), served)
	}
	valid := regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	byName := map[string]mcp.Tool{}
	for i, tool := range tools {
		if !valid.MatchString(tool.Name) {
			t.Errorf("tool name %q is not valid", tool.Name)
		}
		if i > 0 && tools[i-1].Name >= tool.Name {
			t.Errorf("tools are not sorted: %s before %s", tools[i-1].Name, tool.Name)
		}
		byName[tool.Name] = tool
	}
	for _, c := range cmds {
		if c.CLIOnly {
			continue
		}
		tool, ok := byName[catalog.ToolName(c)]
		if !ok {
			t.Errorf("no tool for bobr %s", strings.Join(c.Path, " "))
			continue
		}
		required, _ := tool.InputSchema["required"].([]string)
		if slices.Contains(required, "note") || slices.Contains(required, "reason") {
			t.Errorf("%s: write %v, required %v; a note is never required", tool.Name, c.Write, required)
		}
		if props, _ := tool.InputSchema["properties"].(map[string]any); c.Write && (props["note"] == nil || props["reason"] == nil) {
			t.Errorf("%s: a write without note or reason: %v", tool.Name, props)
		}
		if tool.Annotations.ReadOnlyHint == (c.Write || c.Mutates || c.Destructive) || tool.Annotations.DestructiveHint != (c.Write || c.Destructive) {
			t.Errorf("%s: write %v, mutates %v, destructive %v, annotations %+v", tool.Name, c.Write, c.Mutates, c.Destructive, tool.Annotations)
		}
	}
	// outcome_add stores an outcome and comment_add a comment without being audited writes: neither is read-only,
	// and neither is destructive.
	for _, name := range []string{"outcome_add", "comment_add"} {
		if a := byName[name].Annotations; a.ReadOnlyHint || a.DestructiveHint {
			t.Errorf("%s: annotations %+v, want neither read-only nor destructive", name, a)
		}
	}
	// view_delete deletes a view and view_save replaces one of the same name, a shared one too, without being
	// audited writes: both are destructive.
	for _, name := range []string{"view_delete", "view_save"} {
		if a := byName[name].Annotations; a.ReadOnlyHint || !a.DestructiveHint {
			t.Errorf("%s: annotations %+v, want destructive and not read-only", name, a)
		}
	}
	if a := byName["outcome_list"].Annotations; !a.ReadOnlyHint {
		t.Errorf("outcome_list: annotations %+v, want read-only", a)
	}

	defer func() {
		if recover() == nil {
			t.Error("New took two commands with one tool name")
		}
	}()
	mcp.New(append(mcpTestCommands(), mcpTestCommands()[0]), "test")
}

// TestCLIOnlyIsNotATool checks that a CLIOnly command is neither listed nor served: a call naming it is
// refused like a name no command makes, and sends nothing.
func TestCLIOnlyIsNotATool(t *testing.T) {
	open := catalog.Command{
		Path: []string{"thing", "open"}, Summary: "Open a thing in the browser", CLIOnly: true,
		Build: func(v catalog.Values) (catalog.Request, error) {
			return catalog.Request{Method: "GET", Path: "/admin/v1/objects/thing/a"}, nil
		},
	}
	if catalog.ToolName(open) != "thing_open" {
		t.Fatalf("ToolName = %q, want thing_open", catalog.ToolName(open))
	}
	s := mcp.New(append(mcpTestCommands(), open), "test")
	var names []string
	for _, tool := range s.Tools() {
		names = append(names, tool.Name)
	}
	if slices.Contains(names, "thing_open") {
		t.Errorf("Tools lists the CLI-only thing_open: %q", names)
	}
	for _, c := range mcpTestCommands() {
		if !slices.Contains(names, catalog.ToolName(c)) {
			t.Errorf("Tools has no %s: %q", catalog.ToolName(c), names)
		}
	}

	call := func(name string) (code float64, message string, d *mcpFakeDoer) {
		t.Helper()
		d = &mcpFakeDoer{status: 200, body: `{"name": "a"}`}
		params := map[string]any{"name": name, "arguments": map[string]any{}, "_meta": mcpMeta("2026-07-28")}
		_, rpcErr, result := mcpReply(t, s.Handle(context.Background(), d, mcpMessage(7, "tools/call", params), nil))
		if rpcErr == nil {
			t.Fatalf("tools/call %s: result %v; want a JSON-RPC error", name, result)
		}
		code, _ = rpcErr["code"].(float64)
		message, _ = rpcErr["message"].(string)
		return code, message, d
	}
	code, message, d := call("thing_open")
	if message != "unknown tool: thing_open" {
		t.Errorf("tools/call thing_open: message %q, want %q", message, "unknown tool: thing_open")
	}
	if len(d.got) != 0 {
		t.Errorf("tools/call thing_open sent %d requests; want none", len(d.got))
	}
	if unknownCode, unknownMessage, _ := call("no_such_tool"); code != unknownCode || unknownMessage != "unknown tool: no_such_tool" {
		t.Errorf("tools/call thing_open: code %v; no_such_tool: code %v, message %q; want the same code", code, unknownCode, unknownMessage)
	}
}

// TestNewIgnoresCLIOnlyNameClash checks that a CLIOnly command whose words make a served tool's name is skipped,
// not refused as a duplicate.
func TestNewIgnoresCLIOnlyNameClash(t *testing.T) {
	clash := mcpTestCommands()[0]
	clash.CLIOnly = true
	clash.Summary = "Show a thing in the browser"
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("New refused a CLI-only command whose name clashes with a served one: %v", r)
		}
	}()
	s := mcp.New(append(mcpTestCommands(), clash), "test")
	for _, tool := range s.Tools() {
		if tool.Name == "thing_show" && tool.Description != mcpTestCommands()[0].Summary {
			t.Errorf("thing_show is the CLI-only command's tool: %q", tool.Description)
		}
	}
	if got := len(s.Tools()); got != len(mcpTestCommands()) {
		t.Errorf("%d tools; want %d", got, len(mcpTestCommands()))
	}
}

// TestStdinArgument checks that a tool takes a Stdin argument's value as given, and refuses "-".
func TestStdinArgument(t *testing.T) {
	cmd := catalog.Command{
		Path: []string{"thing", "key", "set"}, Summary: "Store a thing's key", Write: true,
		Args: []catalog.Arg{
			{Name: "name", Kind: catalog.ArgString, Positional: true, Required: true},
			{Name: "value", Kind: catalog.ArgString, Required: true, Stdin: true, Help: "the key; - reads it from standard input"},
		},
		Build: func(v catalog.Values) (catalog.Request, error) {
			return catalog.Request{Method: "PUT", Path: "/admin/v1/secrets/" + v.String("name"), Body: map[string]string{"value": v.String("value")}}, nil
		},
	}
	s := mcp.New([]catalog.Command{cmd}, "test")
	props, _ := s.Tools()[0].InputSchema["properties"].(map[string]any)
	if value, _ := props["value"].(map[string]any); value["description"] != "the key; - reads it from standard input. Give the value itself; - reads standard input only on the CLI." {
		t.Errorf("value: description %q", value["description"])
	}
	for _, c := range []struct {
		value   string
		isError bool
	}{{"-", true}, {"sk-test", false}} {
		d := &mcpFakeDoer{status: 204}
		params := map[string]any{"name": "thing_key_set", "arguments": map[string]any{"name": "a", "value": c.value, "reason": "rotate"}}
		_, _, res := mcpReply(t, s.Handle(context.Background(), d, mcpMessage(1, "tools/call", params), nil))
		if res["isError"] != c.isError || (c.isError && len(d.got) != 0) || (!c.isError && len(d.got) != 1) {
			t.Errorf("value %q: result %v, %d requests", c.value, res, len(d.got))
		}
		if !c.isError {
			body, _ := json.Marshal(d.got[0].Body)
			if string(body) != `{"value":"sk-test"}` {
				t.Errorf("value %q sent %s", c.value, body)
			}
		}
	}
}

// TestNewRefusesBadNames checks that a command whose words make an invalid tool name panics.
func TestNewRefusesBadNames(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New took the tool name \"thing_show!\"")
		}
	}()
	cmds := mcpTestCommands()
	cmds[0].Path = []string{"thing", "show!"}
	mcp.New(cmds, "test")
}

// TestToolCallEdges checks the conversions and failures TestToolCalls leaves out: a null argument, a float,
// a Build that fails or panics. Each failure is a usage error, and no request is sent.
func TestToolCallEdges(t *testing.T) {
	cmd := catalog.Command{
		Path: []string{"thing", "tune"}, Summary: "Tune a thing",
		Args: []catalog.Arg{
			{Name: "mode", Kind: catalog.ArgString},
			{Name: "ratio", Kind: catalog.ArgFloat},
			{Name: "max-tokens", Kind: catalog.ArgInt, Default: "512"},
		},
		Build: func(v catalog.Values) (catalog.Request, error) {
			switch v.String("mode") {
			case "panic":
				panic("a bug in Build")
			case "fail":
				return catalog.Request{}, errors.New("mode fail is not a mode")
			}
			return catalog.Request{Method: "GET", Path: "/admin/v1/things",
				Body: map[string]any{"ratio": v["ratio"], "max_tokens": v["max-tokens"]}}, nil
		},
	}
	s := mcp.New([]catalog.Command{cmd}, "test")
	call := func(d *mcpFakeDoer, args map[string]any) (bool, string) {
		t.Helper()
		params := map[string]any{"name": "thing_tune", "arguments": args}
		_, rpcErr, res := mcpReply(t, s.Handle(context.Background(), d, mcpMessage(1, "tools/call", params), nil))
		if rpcErr != nil {
			t.Fatalf("tools/call: %v", rpcErr)
		}
		content, _ := res["content"].([]any)
		block, _ := content[0].(map[string]any)
		text, _ := block["text"].(string)
		return res["isError"] == true, text
	}

	// A null counts as absent, so max-tokens takes its default; a float is stored as float64.
	d := &mcpFakeDoer{status: 200, body: `{}`}
	if isErr, text := call(d, map[string]any{"ratio": 0.5, "max-tokens": nil, "mode": nil}); isErr || len(d.got) != 1 {
		t.Fatalf("null arguments: isError %v, text %q, %d requests", isErr, text, len(d.got))
	}
	if body, _ := json.Marshal(d.got[0].Body); string(body) != `{"max_tokens":512,"ratio":0.5}` {
		t.Errorf("null arguments sent %s", body)
	}
	if _, ok := d.got[0].Body.(map[string]any)["ratio"].(float64); !ok {
		t.Errorf("ratio is %T, want float64", d.got[0].Body.(map[string]any)["ratio"])
	}

	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"a string for a float", map[string]any{"ratio": "0.5"}, "ratio"},
		{"a Build error", map[string]any{"mode": "fail"}, "mode fail is not a mode"},
		{"a panic in Build", map[string]any{"mode": "panic"}, "a bug in Build"},
	} {
		d := &mcpFakeDoer{status: 200, body: `{}`}
		if isErr, text := call(d, c.args); !isErr || !strings.Contains(text, `"usage"`) || !strings.Contains(text, c.want) || len(d.got) != 0 {
			t.Errorf("%s: isError %v, text %q, %d requests; want a usage error naming %q and no request", c.name, isErr, text, len(d.got), c.want)
		}
	}
}

// TestToolCallFailedInside checks a 200 answer whose Exit says a call inside it failed (5 and 6, as prompt run
// gives for a refused column): a tool error with the answer as it came. A check's 7 and 8 are not.
func TestToolCallFailedInside(t *testing.T) {
	cmd := catalog.Command{
		Path: []string{"thing", "try"}, Summary: "Try a thing",
		Build: func(catalog.Values) (catalog.Request, error) {
			return catalog.Request{Method: "POST", Path: "/admin/v1/things/try"}, nil
		},
		Exit: func(body []byte) int {
			var b struct{ Exit int }
			_ = json.Unmarshal(body, &b)
			return b.Exit
		},
	}
	var run catalog.Command
	for _, c := range catalog.All() {
		if catalog.ToolName(c) == "prompt_run" {
			run = c
		}
	}
	if run.Exit == nil {
		t.Fatal("the catalog has no prompt_run with an Exit")
	}
	s := mcp.New([]catalog.Command{cmd, run}, "test")
	call := func(name, body string, args map[string]any) (bool, string) {
		t.Helper()
		d := &mcpFakeDoer{status: 200, body: body}
		params := map[string]any{"name": name, "arguments": args}
		_, rpcErr, res := mcpReply(t, s.Handle(context.Background(), d, mcpMessage(1, "tools/call", params), nil))
		if rpcErr != nil || len(d.got) != 1 {
			t.Fatalf("tools/call %s: %v, %d requests", name, rpcErr, len(d.got))
		}
		content, _ := res["content"].([]any)
		block, _ := content[0].(map[string]any)
		text, _ := block["text"].(string)
		return res["isError"] == true, text
	}
	for exit, want := range map[int]bool{0: false, 5: true, 6: true, 7: false, 8: false} {
		body := fmt.Sprintf(`{"exit":%d}`, exit)
		if isErr, text := call("thing_try", body, nil); isErr != want || !strings.Contains(text, fmt.Sprintf(`"exit": %d`, exit)) {
			t.Errorf("exit %d: isError %v, text %q; want %v and the answer", exit, isErr, text, want)
		}
	}

	args := map[string]any{"name": "support/reply-system", "model": "small-1"}
	refused := `{"run":"playground-x","columns":[{"call_id":"c","cost_usd":0,"latency_ms":1,` +
		`"error":{"status":429,"code":"budget_exceeded","message":"test spend cap reached","kind":"budget"}}]}`
	if isErr, text := call("prompt_run", refused, args); !isErr || !strings.Contains(text, "budget_exceeded") {
		t.Errorf("prompt_run with a refused column: isError %v, text %q; want a tool error with the answer", isErr, text)
	}
	answered := `{"run":"playground-x","columns":[{"call_id":"c","cost_usd":0.1,"latency_ms":1,"response":{"content":[]}}]}`
	if isErr, text := call("prompt_run", answered, args); isErr {
		t.Errorf("prompt_run with an answer: isError %v, text %q; want a result", isErr, text)
	}
}

// TestServeStdioStopsOnCancel checks that ServeStdio returns when ctx is done, even while standard input
// is open and sends nothing: bobr mcp must stop on its first SIGTERM.
func TestServeStdioStopsOnCancel(t *testing.T) {
	s := mcp.New(mcpTestCommands(), "test")
	in, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	r := mcpReadSignal{r: in, reads: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.ServeStdio(ctx, r, io.Discard, &mcpFakeDoer{}) }()
	<-r.reads // ServeStdio is reading standard input, which sends nothing
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ServeStdio returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeStdio did not return after its context was canceled, with standard input open")
	}
}

// mcpReadSignal is a reader that sends on reads as each Read starts.
type mcpReadSignal struct {
	r     io.Reader
	reads chan struct{}
}

func (s mcpReadSignal) Read(p []byte) (int, error) {
	select {
	case s.reads <- struct{}{}:
	default:
	}
	return s.r.Read(p)
}
