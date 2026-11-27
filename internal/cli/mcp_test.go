// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// mcpRunCLI runs bobr with args, the environment env and stdin, as a coding agent starts it.
func mcpRunCLI(env map[string]string, stdin string, args ...string) (stdout, stderr string, code int) {
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{
		Args:    args,
		Getenv:  func(k string) string { return env[k] },
		Stdin:   strings.NewReader(stdin),
		Stdout:  &out,
		Stderr:  &errOut,
		Version: "test",
	})
	return out.String(), errOut.String(), code
}

// TestMCPStdio drives bobr mcp as a coding agent does: a legacy handshake, a write with a reason, and a
// modern tools/list, one message per line, each answer one line on stdout.
func TestMCPStdio(t *testing.T) {
	srv := servertest.Start(t)
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-agent","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"group_add","arguments":{"name":"support","reason":"from an agent","on-behalf-of":"OPS-7"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{` + meta + `}}`,
	}, "\n") + "\n"
	stdout, stderr, code := mcpRunCLI(srv.Env, in, "mcp")
	if code != 0 {
		t.Fatalf("bobr mcp: exit %d\nstderr: %s\nstdout: %s", code, stderr, stdout)
	}
	if !strings.HasSuffix(stdout, "\n") {
		t.Errorf("stdout does not end with a newline: %q", stdout)
	}
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines on stdout, want 3:\n%s", len(lines), stdout)
	}
	type answer struct {
		ID     int            `json:"id"`
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	var answers []answer
	for i, line := range lines {
		var a answer
		if err := json.Unmarshal([]byte(line), &a); err != nil || a.ID != i+1 || a.Error != nil {
			t.Fatalf("line %d is not the answer to id %d: %v: %s", i+1, i+1, err, line)
		}
		answers = append(answers, a)
	}
	if answers[0].Result["protocolVersion"] != "2025-11-25" {
		t.Errorf("initialize: %s", lines[0])
	}
	if answers[1].Result["isError"] != false {
		t.Errorf("group_add: %s", lines[1])
	}
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindGroup, "support", 0, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("the changes of group support: %v, %d rows", err, len(changes))
	}
	if c := changes[0]; c.Reason != "from an agent" || c.OnBehalfOf != "OPS-7" || c.ActorKind != "key" {
		t.Errorf("the change row of group support: %+v", c)
	}
	var listed []string
	tools, _ := answers[2].Result["tools"].([]any)
	for _, x := range tools {
		tool, _ := x.(map[string]any)
		name, _ := tool["name"].(string)
		listed = append(listed, name)
	}
	if answers[2].Result["resultType"] != "complete" || !strings.Contains(strings.Join(listed, " "), "group_add") {
		t.Errorf("tools/list: resultType %v, tools %v", answers[2].Result["resultType"], listed)
	}

	// bobr mcp is a local command: --help, a stray word, and a connection that cannot be read.
	if stdout, _, code := mcpRunCLI(srv.Env, "", "mcp", "--help"); code != 0 || !strings.Contains(stdout, "Usage: bobr mcp") {
		t.Errorf("bobr mcp --help: exit %d, stdout %q", code, stdout)
	}
	if stdout, stderr, code := mcpRunCLI(srv.Env, "", "mcp", "extra"); code != 2 || stdout != "" || !strings.Contains(stderr, "extra") {
		t.Errorf("bobr mcp extra: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "bobr"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "bobr", "config.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := map[string]string{"HOME": home}
	if stdout, stderr, code := mcpRunCLI(broken, in, "mcp"); code != 1 || stdout != "" || !strings.Contains(stderr, "config.json") {
		t.Errorf("bobr mcp with a broken config file: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if stdout, _, _ := mcpRunCLI(srv.Env, "", "help"); !strings.Contains(stdout, "  mcp ") {
		t.Errorf("bobr help does not list mcp:\n%s", stdout)
	}
}

// TestMCPSummaryNamesCLIOnly: bobr help's line for bobr mcp names every CLI-only command of the catalog, the
// commands bobr mcp does not serve.
func TestMCPSummaryNamesCLIOnly(t *testing.T) {
	stdout, stderr, code := mcpRunCLI(nil, "", "help", "--json")
	if code != 0 {
		t.Fatalf("bobr help --json: exit %d, stderr %q", code, stderr)
	}
	var doc struct {
		Commands []struct {
			Words   []string `json:"words"`
			Summary string   `json:"summary"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("bobr help --json: %v", err)
	}
	summary := ""
	for _, c := range doc.Commands {
		if strings.Join(c.Words, " ") == "mcp" {
			summary = c.Summary
		}
	}
	if summary == "" {
		t.Fatal("bobr help --json has no mcp command")
	}
	// The summary ends "(not a, b, ... or z)".
	_, list, _ := strings.Cut(summary, "(not ")
	list, _, _ = strings.Cut(list, ")")
	named := map[string]bool{}
	for _, words := range strings.Split(strings.ReplaceAll(list, " or ", ", "), ", ") {
		named[words] = true
	}
	n := 0
	for _, c := range catalog.All() {
		if !c.CLIOnly {
			continue
		}
		n++
		if words := strings.Join(c.Path, " "); !named[words] {
			t.Errorf("the mcp summary does not name the CLI-only %q: %s", words, summary)
		}
	}
	if n == 0 {
		t.Fatal("the catalog has no CLI-only command")
	}
}
