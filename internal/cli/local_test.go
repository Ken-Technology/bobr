// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"flag"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// The commands the CLI runs itself are registered like any other local command, and listed sorted.
func TestLocalCommandsAreRegistered(t *testing.T) {
	var got []string
	for _, c := range localCommands() {
		got = append(got, strings.Join(c.path, " "))
		if c.usage == "" || c.summary == "" || c.run == nil {
			t.Errorf("%v: usage %q, summary %q", c.path, c.usage, c.summary)
		}
	}
	if !slices.IsSorted(got) {
		t.Fatalf("localCommands is not sorted: %q", got)
	}
	for _, want := range []string{"help", "init", "serve", "version"} {
		if !slices.Contains(got, want) {
			t.Errorf("no local command %q: %q", want, got)
		}
	}
	if c, rest, ok := findLocal([]string{"version", "--json"}); !ok || c.path[0] != "version" || !slices.Equal(rest, []string{"--json"}) {
		t.Fatalf("findLocal(version --json): %v %v %v", c.path, rest, ok)
	}
	if _, _, ok := findLocal([]string{"vendor", "add"}); ok {
		t.Fatal("findLocal found a catalog command")
	}
	var help bytes.Buffer
	printLocalUsage(&help)
	for _, want := range []string{"  init --project <name> ", "create the first project", "  serve ", "  version ", "  help "} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("the usage has no line %q:\n%s", want, help.String())
		}
	}

	before := len(locals)
	defer func() {
		if recover() == nil {
			t.Fatal("registerLocal of a taken path did not panic")
		}
		if len(locals) != before {
			t.Fatal("a duplicate was added")
		}
	}()
	registerLocal(localCommand{path: []string{"version"}})
}

// A local command gets --json and the error path of a catalog command: the same key rule, the same words
// for a server that cannot be reached, and an error answer printed the same way.
func TestLocalCommandHelpers(t *testing.T) {
	var gotAuth, gotType, gotBody string
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		gotAuth, gotType = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(r.Body)
		gotBody = b.String()
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"conflict","message":"it changed"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	// probe is a local command written the usual way: its own flag, localParse, localSend, localFail.
	probe := localCommand{path: []string{"probe"}, usage: "probe <path> [--times N] [--reason R] [--json]", summary: "send one request"}
	probe.run = func(ctx context.Context, env Env, args []string) int {
		fs := flag.NewFlagSet("bobr probe", flag.ContinueOnError)
		times := fs.Int("times", 1, "how many times")
		reason := fs.String("reason", "", "sent as X-Bobr-Reason")
		pos, code, ok := localParse(env, probe, fs, args)
		if !ok {
			return code
		}
		if len(pos) != 1 || *times < 1 {
			return localUsageError(env, probe, fs, "probe takes one path")
		}
		asJSON := fs.Lookup("json").Value.String() == "true"
		var header map[string]string
		if *reason != "" {
			header = map[string]string{"X-Bobr-Reason": *reason}
		}
		status, body, err := localSend(ctx, env, localRequest{Method: "POST", Path: pos[0], Header: header, Body: []byte(`{"n":1}`)})
		if err != nil {
			return localUnreachable(env, err)
		}
		if status >= 400 {
			return localFail(env, asJSON, status, body)
		}
		if asJSON || localGiven(fs)["times"] {
			localPrintJSON(env.Stdout, body)
			return ExitOK
		}
		localWriteJSON(env.Stdout, map[string]int{"status": status})
		return ExitOK
	}
	run := func(env map[string]string, args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := probe.run(context.Background(), Env{Args: append([]string{"probe"}, args...),
			Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: &errOut}, args)
		return out.String(), errOut.String(), code
	}
	env := map[string]string{"BOBR_URL": srv.URL, "BOBR_KEY": "bobr_test"}

	stdout, stderr, code := run(env, "/ok")
	if code != ExitOK || !strings.Contains(stdout, `"status": 200`) || stderr != "" || gotAuth != "Bearer bobr_test" || gotType != "application/json" || gotBody != `{"n":1}` {
		t.Fatalf("ok: %d %q %q, auth %q, type %q, body %q", code, stdout, stderr, gotAuth, gotType, gotBody)
	}
	// --json is there though the command declared no such flag.
	if stdout, _, code = run(env, "/ok", "--json"); code != ExitOK || !strings.Contains(stdout, `"ok": true`) {
		t.Fatalf("--json: %d %q", code, stdout)
	}
	if stdout, _, code = run(env, "/ok", "--times", "2"); code != ExitOK || !strings.Contains(stdout, `"ok": true`) {
		t.Fatalf("localGiven: %d %q", code, stdout)
	}
	// An error answer: one line on stderr, or the body on stdout under --json, as a catalog command prints it.
	if stdout, stderr, code = run(env, "/fail"); code != ExitAPI || stdout != "" || stderr != "error: conflict: it changed\n" {
		t.Fatalf("error answer: %d %q %q", code, stdout, stderr)
	}
	if stdout, stderr, code = run(env, "/fail", "--json"); code != ExitAPI || !strings.Contains(stdout, `"code": "conflict"`) || stderr != "" {
		t.Fatalf("error answer under --json: %d %q %q", code, stdout, stderr)
	}
	// Usage: a bad flag is exit 2 with the usage on stderr; --help is exit 0 with it on stdout.
	if stdout, stderr, code = run(env, "/ok", "--nope"); code != ExitUsage || stdout != "" || !strings.Contains(stderr, "bobr probe: ") || !strings.Contains(stderr, "Usage: bobr probe <path>") {
		t.Fatalf("bad flag: %d %q %q", code, stdout, stderr)
	}
	if stdout, stderr, code = run(env, "--help"); code != ExitOK || !strings.Contains(stdout, "Usage: bobr probe <path>") || !strings.Contains(stdout, "-times") || !strings.Contains(stdout, "-json") || stderr != "" {
		t.Fatalf("help: %d %q %q", code, stdout, stderr)
	}
	if _, stderr, code = run(env); code != ExitUsage || !strings.Contains(stderr, "probe takes one path") {
		t.Fatalf("no path: %d %q", code, stderr)
	}
	// A server that cannot be reached, in a catalog command's words.
	_, stderr, code = run(map[string]string{"BOBR_URL": "http://127.0.0.1:9", "BOBR_KEY": "k"}, "/ok")
	if code != ExitNetwork || !strings.HasPrefix(stderr, "error: cannot reach bobr at http://127.0.0.1:9: ") {
		t.Fatalf("unreachable: %d %q", code, stderr)
	}
	// A URL that is not http:// or https:// is the config's fault, not a server to wait for.
	_, stderr, code = run(map[string]string{"BOBR_URL": "localhost:8080", "BOBR_KEY": "k"}, "/ok")
	if code != ExitConfig || !strings.Contains(stderr, `bobr URL "localhost:8080"`) {
		t.Fatalf("a URL without http://: %d %q", code, stderr)
	}
	// A header HTTP cannot carry, like a reason of two lines, is the command's fault: exit 2, never a retry,
	// and nothing is sent.
	hits = 0
	stdout, stderr, code = run(env, "/ok", "--reason", "switch model\nbecause of cost", "--json")
	if code != ExitUsage || !strings.Contains(stdout, `"code": "usage"`) || !strings.Contains(stdout, "X-Bobr-Reason cannot hold a line break") || stderr != "" || hits != 0 {
		t.Fatalf("a header with a line break: %d %q %q, %d requests", code, stdout, stderr, hits)
	}
	if _, stderr, code = run(env, "/ok", "--reason", "two\nlines"); code != ExitUsage || !strings.HasPrefix(stderr, "X-Bobr-Reason cannot hold") || hits != 0 {
		t.Fatalf("a header with a line break, as text: %d %q, %d requests", code, stderr, hits)
	}
	// The saved key goes only to the saved URL, for a local command as for any other.
	home := t.TempDir()
	if err := writeConfig(configPath(func(string) string { return home }), fileConfig{URL: "http://saved.example.com", Key: "bobr_saved"}); err != nil {
		t.Fatal(err)
	}
	gotAuth = ""
	_, stderr, code = run(map[string]string{"BOBR_URL": srv.URL, "HOME": home}, "/ok")
	if code != ExitConfig || !strings.Contains(stderr, "set BOBR_KEY") || gotAuth != "" {
		t.Fatalf("saved key to another server: %d %q, the server got %q", code, stderr, gotAuth)
	}
}

// A command whose words fill bobr help's 24-character column keeps two spaces before its summary, so the two
// never run together: a local command's line and a catalog command's alike.
func TestHelpLineKeepsTheSummaryApart(t *testing.T) {
	var b strings.Builder
	helpLine(&b, "version", "print the bobr version")
	helpLine(&b, strings.Repeat("w", 23), "one short of the column")
	helpLine(&b, strings.Repeat("w", 24), "fills the column")
	want := "  version                  print the bobr version\n" +
		"  wwwwwwwwwwwwwwwwwwwwwww  one short of the column\n" +
		"  wwwwwwwwwwwwwwwwwwwwwwww  fills the column\n"
	if b.String() != want {
		t.Fatalf("helpLine wrote\n%q\nwant\n%q", b.String(), want)
	}

	var help strings.Builder
	usage(&help)
	lines := []string{"  model lane add MODEL --vendor V --lane flex|batch --tier N  Add a flex or batch entry to a model's route\n"}
	for _, c := range catalog.All() {
		if line := commandLine(c); len(line) >= 24 {
			lines = append(lines, "  "+line+"  "+c.Summary+"\n")
		}
	}
	for _, line := range lines {
		if !strings.Contains(help.String(), line) {
			t.Errorf("bobr help has no line %q", line)
		}
	}
}
