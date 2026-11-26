// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// TestRunnerCheck runs bobr runner check against the fake runner. It sets environment variables the fake
// reads, so it does not run in parallel.
func TestRunnerCheck(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-runner")
	goBin := "go"
	if root := runtime.GOROOT(); root != "" {
		goBin = filepath.Join(root, "bin", "go")
	}
	if out, err := exec.Command(goBin, "build", "-o", fake, "../eval/subscription/cmd/fake-runner").CombinedOutput(); err != nil {
		t.Fatalf("build the fake runner: %v\n%s", err, out)
	}
	missing := filepath.Join(dir, "missing")
	env := map[string]string{"BOBR_RUNNER_CLAUDE_BIN": fake, "BOBR_RUNNER_CODEX_BIN": missing, "BOBR_RUNNER_OPENCODE_BIN": missing}
	run := func(args ...string) (stdout, stderr string, code int) {
		var out, errOut bytes.Buffer
		code = cli.Main(context.Background(), cli.Env{Args: args, Getenv: func(k string) string { return env[k] },
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Version: "test"})
		return out.String(), errOut.String(), code
	}

	out, errOut, code := run("runner", "check", "claude")
	if code != cli.ExitOK || !strings.Contains(out, `claude fake-runner 1.0.0: subscription: yes (apiKeySource "none")`) ||
		!strings.Contains(out, "(untested version)") || !strings.Contains(out, "next: bobr eval run --suite <suite> --candidate runner:claude/<model>\n") {
		t.Errorf("runner check claude: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}

	out, _, code = run("runner", "check", "claude", "--json")
	var doc struct {
		Runners []struct {
			Runner       string `json:"runner"`
			Installed    bool   `json:"installed"`
			Version      string `json:"version"`
			Tested       bool   `json:"tested"`
			Subscription bool   `json:"subscription"`
			Detail       string `json:"detail"`
		} `json:"runners"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != cli.ExitOK || len(doc.Runners) != 1 {
		t.Fatalf("runner check claude --json: exit %d, %v\n%s", code, err, out)
	}
	if r := doc.Runners[0]; r.Runner != "claude" || !r.Installed || !r.Subscription || r.Version != "fake-runner 1.0.0" || r.Tested ||
		r.Detail != `apiKeySource "none"` {
		t.Errorf("runner check claude --json: %+v", r)
	}

	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	out, _, code = run("runner", "check", "claude")
	if code != cli.ExitError || !strings.Contains(out, `claude fake-runner 1.0.0: subscription: no (apiKeySource "ANTHROPIC_API_KEY")`) ||
		!strings.Contains(out, "next: sign in to claude with its own login command, then bobr runner check claude\n") {
		t.Errorf("runner check claude with an API key: exit %d\n%s", code, out)
	}
	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "none")

	out, errOut, code = run("runner", "check", "gemini")
	if code != cli.ExitUsage || !strings.Contains(errOut, `unknown runner "gemini"`) {
		t.Errorf("runner check gemini: exit %d, stdout %q, stderr %q; want 2", code, out, errOut)
	}

	// With no name, a runner that is not installed is not a failure.
	out, _, code = run("runner", "check")
	if code != cli.ExitOK || !strings.Contains(out, "codex: not installed\n") || !strings.Contains(out, "opencode: not installed\n") ||
		!strings.Contains(out, "claude fake-runner 1.0.0: subscription: yes") {
		t.Errorf("runner check: exit %d\n%s", code, out)
	}
	// A named runner that is not installed is.
	out, _, code = run("runner", "check", "codex")
	if code != cli.ExitError || !strings.Contains(out, "codex: not installed\n") {
		t.Errorf("runner check codex, not installed: exit %d\n%s", code, out)
	}
}
