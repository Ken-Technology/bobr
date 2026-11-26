// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/mcp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The trace of examples/traces/agent-run.json and its failed refund span.
const (
	cmtTrace = "0af7651916cd43dd8448eb211c80319c"
	cmtSpan  = "00f067aa0ba90204"
)

// cmtServer is bobr with agent-run.json posted, its spans kept (they start on 2026-01-01).
func cmtServer(t *testing.T) *servertest.Server {
	t.Helper()
	// No summary job: it takes a trace's dirty mark before it writes the summary, and a session comment in
	// between finds neither, so sess-42, which only the spans carry, would read as unknown.
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "observability.traces" })
	})
	srv.MustCLI(t, "traces", "settings", "--keep-days", "3650", "--reason", "test")
	run, err := os.ReadFile("../../examples/traces/agent-run.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(run)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	return srv
}

// cliStdin runs the CLI with stdin as standard input.
func cliStdin(srv *servertest.Server, stdin string, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	code := cli.Main(context.Background(), cli.Env{Args: args, Getenv: func(k string) string { return srv.Env[k] },
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut, Version: "test"})
	return out.String(), errOut.String(), code
}

func TestCommentCommands(t *testing.T) {
	srv := cmtServer(t)

	// The acceptance step: a change key comments on a span; a read key is refused.
	key := func(name, role string) string {
		var k struct {
			Key string `json:"key"`
		}
		if out := srv.MustCLI(t, "key", "create", name, "--role", role, "--json"); json.Unmarshal([]byte(out), &k) != nil || k.Key == "" {
			t.Fatalf("key create %s: %s", name, out)
		}
		return k.Key
	}
	change, read := key("reviewer", "change"), key("viewer", "read")
	srv.Env["BOBR_KEY"] = change
	out := srv.MustCLI(t, "comment", "add", "--trace", cmtTrace, "--span", cmtSpan, "--text", "refund tool lacks permission", "--json")
	var c core.TraceComment
	if err := json.Unmarshal([]byte(out), &c); err != nil || !core.ValidID(c.ID) || c.Author != "reviewer" ||
		c.Text != "refund tool lacks permission" {
		t.Fatalf("comment add --json: %v\n%s", err, out)
	}
	srv.Env["BOBR_KEY"] = read
	if _, errOut, code := srv.CLI(t, "comment", "add", "--trace", cmtTrace, "--text", "x"); code != 5 || !strings.Contains(errOut, "forbidden") &&
		!strings.Contains(errOut, "403") {
		t.Fatalf("a read key's comment: exit %d, stderr %q", code, errOut)
	}

	// --text - reads standard input; the line names the target.
	srv.Env["BOBR_KEY"] = change
	out, errOut, code := cliStdin(srv, "  user asked twice\nsecond line\n", "comment", "add", "--session", "sess-42", "--text", "-")
	if code != 0 || !regexp.MustCompile(`^comment [0-9a-f-]{36} on session sess-42\nnext: bobr comment list --session sess-42\n$`).MatchString(out) {
		t.Fatalf("comment add --text -: exit %d %q %q", code, out, errOut)
	}
	out = srv.MustCLI(t, "comment", "add", "--trace", cmtTrace, "--text", "whole run looks fine")
	if !regexp.MustCompile(`^comment ([0-9a-f-]{36}) on trace ` + cmtTrace + `\nnext: bobr comment list --trace ` + cmtTrace + `\n$`).MatchString(out) {
		t.Fatalf("comment add: %q", out)
	}
	out = srv.MustCLI(t, "comment", "add", "--trace", cmtTrace, "--span", cmtSpan, "--text", "and again")
	if !strings.HasPrefix(out, "comment ") || !strings.Contains(out, " on trace "+cmtTrace+" span "+cmtSpan+"\n") {
		t.Fatalf("comment add on a span: %q", out)
	}

	// list: one line per comment, oldest first; the session's text shows its first line.
	srv.Env["BOBR_KEY"] = read
	out = srv.MustCLI(t, "comment", "list", "--trace", cmtTrace)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	line := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ (reviewer): (.*)$`)
	if len(lines) != 3 || line.FindStringSubmatch(lines[0])[2] != "refund tool lacks permission" ||
		line.FindStringSubmatch(lines[1])[2] != "whole run looks fine" || line.FindStringSubmatch(lines[2])[2] != "and again" {
		t.Fatalf("comment list --trace:\n%s", out)
	}
	if out = srv.MustCLI(t, "comment", "list", "--session", "sess-42"); !strings.HasSuffix(out, " reviewer: user asked twice\n") {
		t.Fatalf("comment list --session: %q", out)
	}
	var listed struct {
		Comments []core.TraceComment `json:"comments"`
	}
	if out = srv.MustCLI(t, "comment", "list", "--trace", cmtTrace, "--span", cmtSpan, "--json"); json.Unmarshal([]byte(out), &listed) != nil ||
		len(listed.Comments) != 2 || listed.Comments[0].ID != c.ID {
		t.Fatalf("comment list --span --json: %s", out)
	}
	if out = srv.MustCLI(t, "comment", "list", "--trace", "1af7651916cd43dd8448eb211c80319c"); out != "no comments on this trace or session\n" {
		t.Fatalf("no comments: %q", out)
	}

	// delete: the author's own.
	srv.Env["BOBR_KEY"] = change
	if out = srv.MustCLI(t, "comment", "delete", c.ID); out != "comment "+c.ID+" deleted\n" {
		t.Fatalf("comment delete: %q", out)
	}
	if _, errOut, code := srv.CLI(t, "comment", "delete", c.ID); code != 5 || !strings.Contains(errOut, "does not exist") {
		t.Fatalf("delete again: exit %d %q", code, errOut)
	}

	// Usage errors.
	for _, args := range [][]string{
		{"comment", "add", "--trace", cmtTrace, "--session", "sess-42", "--text", "x"},
		{"comment", "add", "--span", cmtSpan, "--text", "x"},
		{"comment", "add", "--text", "x"},
		{"comment", "list", "--span", cmtSpan},
	} {
		_, errOut, code := srv.CLI(t, args...)
		if code != 2 || !strings.Contains(errOut, "name one target: --trace or --session") && !strings.Contains(errOut, "--span needs --trace") {
			t.Errorf("%v: exit %d, stderr %q; want a usage error", args, code, errOut)
		}
	}

	// list shows a text's first line, cut to 200 characters.
	srv.MustCLI(t, "comment", "add", "--session", "sess-42", "--text", strings.Repeat("é", 250)+"\nsecond line")
	if out = srv.MustCLI(t, "comment", "list", "--session", "sess-42"); !strings.HasSuffix(out, " reviewer: "+strings.Repeat("é", 200)+"\n") {
		t.Fatalf("comment list of a long text: %q", out)
	}
}

// add and delete store data, list only reads: the MCP tools say so.
func TestCommentToolsOnMCP(t *testing.T) {
	byName := map[string]mcp.Tool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		byName[tool.Name] = tool
	}
	for name, readOnly := range map[string]bool{"comment_add": false, "comment_list": true, "comment_delete": false} {
		tool, ok := byName[name]
		if !ok || tool.Annotations.ReadOnlyHint != readOnly {
			t.Errorf("tool %s: found %v, read-only %v; want read-only %v", name, ok, tool.Annotations.ReadOnlyHint, readOnly)
		}
	}
}
