// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package mcp serves the command catalog as MCP tools, except its CLI-only commands (the ones that set a
// secret): the JSON-RPC messages of the Model Context Protocol, answered one at a time with no state kept
// between them. The CLI's local commands, such as price set and the imports, are not in the catalog.
package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// Versions are the MCP revisions bobr speaks, newest first. The first is the modern revision (every
// request carries its version in _meta); the others are legacy (an initialize handshake).
var Versions = []string{"2026-07-28", "2025-11-25", "2025-06-18"}

const (
	modernVersion = "2026-07-28" // Versions[0]
	latestLegacy  = "2025-11-25" // what initialize answers to a version bobr does not speak

	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo   = "io.modelcontextprotocol/serverInfo"

	instructions = "bobr's admin commands as tools. Every tool that changes config is an audited write: " +
		"add a note to say why (optional), and on-behalf-of when you act for an issue or a person. Set dry-run to true to see a " +
		"change before you make it. Prices and ledger imports are changed with the CLI (bobr price set, " +
		"bobr price import, bobr ledger import), not with these tools."
)

// The JSON-RPC error codes bobr answers, and the two of MCP's own it uses.
const (
	codeParse              = -32700
	codeInvalidRequest     = -32600
	codeMethodNotFound     = -32601
	codeInvalidParams      = -32602
	codeHeaderMismatch     = -32020
	codeUnsupportedVersion = -32022
)

// Server answers MCP messages for a set of catalog commands.
type Server struct {
	tools   []Tool                     // sorted by name
	cmds    map[string]catalog.Command // by tool name
	version string
}

// New returns a Server for cmds. version is bobr's version, sent as serverInfo. It skips a CLIOnly command:
// it is neither listed nor served, and a call naming it is an unknown tool. It panics when two of the other
// commands make the same tool name or a name is not valid.
func New(cmds []catalog.Command, version string) *Server {
	s := &Server{cmds: map[string]catalog.Command{}, version: version}
	for _, c := range cmds {
		if c.CLIOnly {
			continue
		}
		t := newTool(c)
		if !toolName.MatchString(t.Name) {
			panic(fmt.Sprintf("mcp: bobr %s makes the tool name %q, which is not 1 to 128 of A-Z, a-z, 0-9, _, . and -",
				strings.Join(c.Path, " "), t.Name))
		}
		if _, dup := s.cmds[t.Name]; dup {
			panic("mcp: two commands make the tool name " + t.Name)
		}
		s.cmds[t.Name] = c
		s.tools = append(s.tools, t)
	}
	slices.SortFunc(s.tools, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	return s
}

// Tools returns the tools, sorted by name.
func (s *Server) Tools() []Tool { return slices.Clone(s.tools) }

// Reply is the answer to one message: the HTTP status, and the JSON-RPC response. Body is nil for a
// notification, with Status 202.
type Reply struct {
	Status int
	Body   []byte
}

// rpcError is a JSON-RPC error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// message is one parsed JSON-RPC request or notification.
type message struct {
	id     json.RawMessage // as it came; nil for a notification
	method string
	params map[string]json.RawMessage // nil when absent
	meta   map[string]json.RawMessage // params._meta; nil when absent or not an object
}

// Handle answers one JSON-RPC message. h is the HTTP request's header, or nil on stdio, where the header
// checks are skipped. A tool call sends its request through do.
func (s *Server) Handle(ctx context.Context, do Doer, msg []byte, h http.Header) Reply {
	m, bad := parse(msg)
	if bad != nil {
		return answer(m.id, nil, bad, http.StatusBadRequest)
	}
	if m.id == nil {
		return Reply{Status: http.StatusAccepted} // a notification: accepted, never answered
	}
	_, hasVersion := m.meta[metaVersion]
	if m.method != "initialize" && (hasVersion || (h != nil && h.Get("MCP-Protocol-Version") == modernVersion)) {
		return s.modern(ctx, do, m, h)
	}
	return s.legacy(ctx, do, m, h)
}

// modern serves a message of the 2026-07-28 revision: the _meta, header and version checks, then the method.
func (s *Server) modern(ctx context.Context, do Doer, m message, h http.Header) Reply {
	fail := func(e *rpcError) Reply {
		status := http.StatusBadRequest
		if e.Code == codeMethodNotFound {
			status = http.StatusNotFound
		}
		return answer(m.id, nil, e, status)
	}
	var version string
	if raw, ok := m.meta[metaVersion]; !ok || json.Unmarshal(raw, &version) != nil {
		return fail(&rpcError{Code: codeInvalidParams, Message: "missing _meta " + metaVersion})
	}
	if raw, ok := m.meta[metaCapabilities]; !ok || !isObject(raw) {
		return fail(&rpcError{Code: codeInvalidParams, Message: "missing _meta " + metaCapabilities})
	}
	if h != nil {
		if problem := headerMismatch(m, version, h); problem != "" {
			return fail(&rpcError{Code: codeHeaderMismatch, Message: "header mismatch: " + problem})
		}
	}
	if version != modernVersion {
		return fail(&rpcError{Code: codeUnsupportedVersion, Message: "unsupported protocol version " + version,
			Data: map[string]any{"supported": Versions, "requested": version}})
	}

	var result map[string]any
	switch m.method {
	case "server/discover":
		result = map[string]any{"supportedVersions": Versions, "capabilities": map[string]any{"tools": map[string]any{}},
			"instructions": instructions, "ttlMs": 3600000, "cacheScope": "public"}
	case "tools/list":
		if e := checkCursor(m); e != nil {
			return fail(e)
		}
		result = map[string]any{"tools": s.tools, "ttlMs": 300000, "cacheScope": "public"}
	case "tools/call":
		var e *rpcError
		if result, e = s.toolsCall(ctx, do, m); e != nil {
			return fail(e)
		}
	default:
		return fail(&rpcError{Code: codeMethodNotFound, Message: "method not found: " + m.method})
	}
	result["resultType"] = "complete"
	result["_meta"] = map[string]any{metaServerInfo: s.serverInfo()}
	return answer(m.id, result, nil, http.StatusOK)
}

// legacy serves a message of the 2025-11-25 or 2025-06-18 revision. Only a message bobr cannot read is
// answered with an HTTP error status; every other answer, an error included, is 200.
func (s *Server) legacy(ctx context.Context, do Doer, m message, h http.Header) Reply {
	fail := func(e *rpcError) Reply {
		status := http.StatusOK
		if e.Code == codeInvalidRequest {
			status = http.StatusBadRequest
		}
		return answer(m.id, nil, e, status)
	}
	if h != nil {
		if v := h.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(Versions[1:], v) {
			return fail(&rpcError{Code: codeInvalidRequest, Message: "unsupported MCP-Protocol-Version " + v})
		}
	}
	var result map[string]any
	switch m.method {
	case "initialize":
		var asked string
		_ = json.Unmarshal(m.params["protocolVersion"], &asked)
		version := latestLegacy
		if slices.Contains(Versions[1:], asked) {
			version = asked
		}
		result = map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": s.serverInfo(), "instructions": instructions}
	case "tools/list":
		if e := checkCursor(m); e != nil {
			return fail(e)
		}
		result = map[string]any{"tools": s.tools}
	case "tools/call":
		var e *rpcError
		if result, e = s.toolsCall(ctx, do, m); e != nil {
			return fail(e)
		}
	case "ping":
		result = map[string]any{}
	default:
		return fail(&rpcError{Code: codeMethodNotFound, Message: "method not found: " + m.method})
	}
	return answer(m.id, result, nil, http.StatusOK)
}

func (s *Server) serverInfo() map[string]any {
	return map[string]any{"name": "bobr", "version": s.version}
}

// toolsCall reads params.name and params.arguments and runs the tool. A missing name, arguments that are not
// an object and an unknown tool are protocol errors; anything wrong with the arguments themselves is a tool error.
func (s *Server) toolsCall(ctx context.Context, do Doer, m message) (map[string]any, *rpcError) {
	var name string
	if raw, ok := m.params["name"]; !ok || json.Unmarshal(raw, &name) != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "params.name must be a string: the tool to call"}
	}
	c, ok := s.cmds[name]
	if !ok {
		return nil, &rpcError{Code: codeInvalidParams, Message: "unknown tool: " + name}
	}
	var args map[string]any
	if raw, ok := m.params["arguments"]; ok && !isNull(raw) {
		if !isObject(raw) {
			return nil, &rpcError{Code: codeInvalidParams, Message: "params.arguments must be an object"}
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "params.arguments: " + err.Error()}
		}
	}
	return callTool(ctx, do, c, args), nil
}

// checkCursor refuses a tools/list cursor: bobr lists every tool on one page and never hands one out.
func checkCursor(m message) *rpcError {
	if raw, ok := m.params["cursor"]; ok && !isNull(raw) {
		return &rpcError{Code: codeInvalidParams, Message: "unknown cursor"}
	}
	return nil
}

// headerMismatch checks the headers a modern HTTP request mirrors from its body, and names the first that is
// missing or differs. Mcp-Param-* headers are not checked: no tool schema declares x-mcp-header.
func headerMismatch(m message, version string, h http.Header) string {
	switch v := h.Get("MCP-Protocol-Version"); {
	case v == "":
		return "the MCP-Protocol-Version header is missing"
	case v != version:
		return fmt.Sprintf("the MCP-Protocol-Version header %q differs from _meta %q", v, version)
	}
	switch v := h.Get("Mcp-Method"); {
	case v == "":
		return "the Mcp-Method header is missing"
	case v != m.method:
		return fmt.Sprintf("the Mcp-Method header %q differs from method %q", v, m.method)
	}
	if m.method != "tools/call" {
		return ""
	}
	var name string
	_ = json.Unmarshal(m.params["name"], &name)
	v := h.Get("Mcp-Name")
	if v == "" {
		return "the Mcp-Name header is missing"
	}
	if decoded, ok := decodeHeader(v); !ok || decoded != name {
		return fmt.Sprintf("the Mcp-Name header %q differs from params.name %q", v, name)
	}
	return ""
}

// decodeHeader decodes a header value sent as =?base64?<standard base64>?=; any other value is itself.
// ok is false when the value has that form but does not decode.
func decodeHeader(v string) (string, bool) {
	const prefix, suffix = "=?base64?", "?="
	if len(v) < len(prefix)+len(suffix) || !strings.HasPrefix(v, prefix) || !strings.HasSuffix(v, suffix) {
		return v, true
	}
	b, err := base64.StdEncoding.DecodeString(v[len(prefix) : len(v)-len(suffix)])
	if err != nil {
		return "", false
	}
	return string(b), true
}

// parse reads one JSON-RPC message. A message bobr cannot read gets an error, with the id when it was readable.
func parse(msg []byte) (message, *rpcError) {
	var m message
	b := bytes.TrimSpace(msg)
	switch {
	case !json.Valid(b):
		return m, &rpcError{Code: codeParse, Message: "parse error: the message is not JSON"}
	case b[0] == '[':
		return m, &rpcError{Code: codeInvalidRequest, Message: "batches are not supported"}
	case b[0] != '{':
		return m, &rpcError{Code: codeInvalidRequest, Message: "invalid request: the message is not a JSON object"}
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return m, &rpcError{Code: codeInvalidRequest, Message: "invalid request: " + err.Error()}
	}
	if raw, ok := top["id"]; ok {
		raw = bytes.TrimSpace(raw)
		if !validID(raw) {
			return m, &rpcError{Code: codeInvalidRequest, Message: "invalid request: id must be a string or a whole number"}
		}
		m.id = raw
	}
	var version string
	if err := json.Unmarshal(top["jsonrpc"], &version); err != nil || version != "2.0" {
		return m, &rpcError{Code: codeInvalidRequest, Message: `invalid request: jsonrpc must be "2.0"`}
	}
	if raw, ok := top["method"]; !ok || json.Unmarshal(raw, &m.method) != nil {
		return m, &rpcError{Code: codeInvalidRequest, Message: "invalid request: method must be a string"}
	}
	if raw, ok := top["params"]; ok {
		if !isObject(raw) {
			return m, &rpcError{Code: codeInvalidRequest, Message: "invalid request: params must be an object"}
		}
		_ = json.Unmarshal(raw, &m.params)
		if raw, ok := m.params["_meta"]; ok && isObject(raw) {
			_ = json.Unmarshal(raw, &m.meta)
		}
	}
	return m, nil
}

// validID reports whether raw is a JSON string or a whole number: digits with an optional leading "-".
func validID(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	if raw[0] == '"' {
		return true // json.Valid has passed the whole message, so the string is well formed
	}
	digits := bytes.TrimPrefix(raw, []byte("-"))
	if len(digits) == 0 {
		return false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// isObject reports whether raw is a JSON object.
func isObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}

// isNull reports whether raw is the JSON null.
func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// answer is a JSON-RPC response: the result or the error, with the id as it came (null when there is none).
func answer(id json.RawMessage, result map[string]any, e *rpcError, status int) Reply {
	resp := struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result,omitempty"` // set only on success, where {} is a result too
		Error   *rpcError       `json:"error,omitempty"`
	}{JSONRPC: "2.0", ID: id, Error: e}
	if e == nil {
		resp.Result = result
	}
	return Reply{Status: status, Body: marshal(resp)}
}

// marshal is json.Marshal without HTML escaping, so a message reads as it was written.
func marshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic("mcp: " + err.Error()) // every value marshaled here is made of maps, strings, numbers and Tools
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
