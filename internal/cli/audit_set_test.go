// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bobr audit write-set reads its body from standard input with -, and an agent writes and reads a set through the
// MCP tools audit_write_set and audit_set.
func TestAuditWriteSetStdinAndMCP(t *testing.T) {
	srv := servertest.Start(t)
	body := `{"title":"Add two groups","writes":[{"kind":"group","name":"billing","spec":{}},{"kind":"group","name":"sales","spec":{}}]}`
	out, errOut, code := run(srv.Env, body, "audit", "write-set", "-", "--reason", "from stdin")
	m := regexp.MustCompile(`^change set (\d+): Add two groups \(2 changes\)\n`).FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("audit write-set -: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	file, err := json.Marshal(`{"title":"Add two more","writes":[{"kind":"group","name":"north","spec":{}},{"kind":"group","name":"south","spec":{}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-agent","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"audit_write_set","arguments":{"file":` + string(file) + `,"reason":"from an agent"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"audit_set","arguments":{"set-id":"` + m[1] + `"}}}`,
	}, "\n") + "\n"
	stdout, stderr, code := mcpRunCLI(srv.Env, in, "mcp")
	if code != 0 {
		t.Fatalf("bobr mcp: exit %d\nstderr: %s\nstdout: %s", code, stderr, stdout)
	}
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines on stdout, want 3:\n%s", len(lines), stdout)
	}
	// A tool answers the route's JSON.
	for i, want := range []string{`\"title\": \"Add two more\"`, `\"id\": ` + m[1] + `,\n    \"project\": \"demo\",\n    \"title\": \"Add two groups\"`} {
		var a struct {
			Result map[string]any `json:"result"`
			Error  map[string]any `json:"error"`
		}
		line := lines[i+1]
		if err := json.Unmarshal([]byte(line), &a); err != nil || a.Error != nil || a.Result["isError"] != false ||
			!strings.Contains(line, want) {
			t.Errorf("tools/call %d: want %q: %s", i+2, want, line)
		}
	}
}
