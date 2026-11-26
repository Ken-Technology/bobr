// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package subscription_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/subscription"
)

// fakeBin is the fake runner TestMain builds.
var fakeBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fake-runner-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeBin = filepath.Join(dir, "fake-runner")
	cmd := exec.Command(goBin(), "build", "-o", fakeBin, "./cmd/fake-runner")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build the fake runner:", err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// goBin is the go binary of the toolchain running the tests.
func goBin() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "bin", "go")
	}
	return "go"
}

// newRunner answers a runner whose binary is the fake runner, with a short wait between attempts.
func newRunner(t *testing.T, name string) *subscription.Runner {
	t.Helper()
	env := map[string]string{"BOBR_RUNNER_" + strings.ToUpper(name) + "_BIN": fakeBin}
	r, err := subscription.New(name, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	subscription.SetLimits(r, 30*time.Second, 10*time.Millisecond)
	return r
}

// fakeEnv sets the fake runner's log and data folder for one test, and answers the log's path.
func fakeEnv(t *testing.T) (logPath string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FAKE_RUNNER_DATA", filepath.Join(dir, "data"))
	logPath = filepath.Join(dir, "log")
	t.Setenv("FAKE_RUNNER_LOG", logPath)
	return logPath
}

// starts counts the start lines in the fake runner's log and empties it.
func starts(t *testing.T, logPath string) int {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Remove(logPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Count(string(raw), "start ")
}

var ask = subscription.Prompt{Model: "haiku", System: "Be brief.", User: "Where is my order? [q01]"}

func TestClaudeOnSubscription(t *testing.T) {
	fakeEnv(t)
	ctx := context.Background()
	r := newRunner(t, subscription.Claude)
	if r.Name() != "claude" {
		t.Errorf("Name() = %q", r.Name())
	}
	p, err := r.Check(ctx)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !p.Subscription || p.Runner != "claude" || p.Version != "fake-runner 1.0.0" || p.Tested || p.Detail != `apiKeySource "none"` {
		t.Errorf("Check = %+v", p)
	}
	a, err := r.Run(ctx, ask)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Text != "GOOD reply" || a.VendorModel != "fake-haiku" || a.Usage.InputTokens <= 0 || a.Usage.OutputTokens <= 0 || a.LatencyMS < 0 {
		t.Errorf("Run = %+v", a)
	}
	bad := ask
	bad.User = "Where is my refund? [q12]"
	if a, err = r.Run(ctx, bad); err != nil || a.Text != "BAD reply" {
		t.Errorf("Run with [q12] = %+v, %v; want BAD reply", a, err)
	}
}

func TestClaudeProofFailsClosed(t *testing.T) {
	logPath := fakeEnv(t)
	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	ctx := context.Background()
	r := newRunner(t, subscription.Claude)
	want := `claude: apiKeySource is "ANTHROPIC_API_KEY", not "none"`
	p, err := r.Check(ctx)
	if !errors.Is(err, subscription.ErrProof) || err.Error() != want || p.Subscription || p.Detail != `apiKeySource "ANTHROPIC_API_KEY"` {
		t.Errorf("Check = %+v, %v; want ErrProof %q", p, err, want)
	}
	starts(t, logPath)
	_, err = r.Run(ctx, ask)
	if !errors.Is(err, subscription.ErrProof) || err.Error() != want {
		t.Errorf("Run: %v; want ErrProof %q", err, want)
	}
	if n := starts(t, logPath); n != 1 {
		t.Errorf("Run started the runner %d times; want 1, a proof error is never retried", n)
	}
}

// claude's check and a call whose init event shows an API key stop the process as soon as the init event
// is read, before any answer: the fake prints init, then sleeps 5s, and is killed before it logs an end.
func TestClaudeStopsAtInit(t *testing.T) {
	logPath := fakeEnv(t)
	t.Setenv("FAKE_RUNNER_SLEEP", "5s")
	ctx := context.Background()
	r := newRunner(t, subscription.Claude)
	stoppedAtInit := func(what string, start time.Time) {
		t.Helper()
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s took %s; want it stopped at the init event", what, d)
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(logPath); err != nil {
			t.Fatal(err)
		}
		if s, e := strings.Count(string(raw), "start "), strings.Count(string(raw), "end "); s != 1 || e != 0 {
			t.Errorf("%s: %d starts and %d ends in the log; want 1 start and no end", what, s, e)
		}
	}

	start := time.Now()
	if p, err := r.Check(ctx); err != nil || !p.Subscription {
		t.Errorf("Check = %+v, %v", p, err)
	}
	stoppedAtInit("Check", start)

	t.Setenv("FAKE_RUNNER_API_KEY_SOURCE", "ANTHROPIC_API_KEY")
	start = time.Now()
	if _, err := r.Run(ctx, ask); !errors.Is(err, subscription.ErrProof) {
		t.Errorf("Run with an API key: %v; want ErrProof", err)
	}
	stoppedAtInit("Run with an API key", start)
}

func TestCodexAndOpenCode(t *testing.T) {
	logPath := fakeEnv(t)
	ctx := context.Background()

	codex := newRunner(t, subscription.Codex)
	p, err := codex.Check(ctx)
	if err != nil || !p.Subscription || p.Version != "fake-runner 1.0.0" || !strings.Contains(p.Detail, "ChatGPT") {
		t.Errorf("codex Check = %+v, %v", p, err)
	}
	if a, err := codex.Run(ctx, subscription.Prompt{Model: "small-1", System: "Be brief.", User: "Hi [q01]"}); err != nil || a.Text != "GOOD reply" ||
		a.Usage.InputTokens <= 0 || a.Usage.OutputTokens <= 0 {
		t.Errorf("codex Run = %+v, %v", a, err)
	}
	// The prompt on stdin: the system text fenced, the fence longer than any run of backticks in it.
	in := subscription.StdinOf(codex, subscription.Prompt{Model: "m", System: "Use ``` for code.", User: "Hi"})
	if want := "System instructions:\n````\nUse ``` for code.\n````\n\nHi"; in != want {
		t.Errorf("codex stdin = %q, want %q", in, want)
	}
	if in := subscription.StdinOf(codex, subscription.Prompt{Model: "m", System: "Be brief.", User: "Hi"}); !strings.HasPrefix(in, "System instructions:\n```\n") {
		t.Errorf("codex stdin = %q, want it to start with System instructions and a fence", in)
	}
	if in := subscription.StdinOf(codex, subscription.Prompt{Model: "m", User: "Hi"}); in != "Hi" {
		t.Errorf("codex stdin with no system text = %q, want the user text alone", in)
	}
	t.Setenv("FAKE_RUNNER_LOGIN", "Logged in using an API key - sk-fake***1234")
	p, err = codex.Check(ctx)
	if !errors.Is(err, subscription.ErrProof) || p.Subscription || strings.Contains(err.Error(), "sk-") || strings.Contains(p.Detail, "sk-") ||
		!strings.Contains(err.Error(), "API key") {
		t.Errorf("codex Check with an API key = %+v, %v; want ErrProof naming an API key and no part of it", p, err)
	}
	t.Setenv("FAKE_RUNNER_LOGIN", "Not logged in")
	if _, err = codex.Check(ctx); !errors.Is(err, subscription.ErrProof) {
		t.Errorf("codex Check with no sign-in: %v; want ErrProof", err)
	}

	opencode := newRunner(t, subscription.OpenCode)
	p, err = opencode.Check(ctx)
	if err != nil || !p.Subscription || p.Detail != "auth for acme is an OAuth sign-in" {
		t.Errorf("opencode Check = %+v, %v", p, err)
	}
	if a, err := opencode.Run(ctx, subscription.Prompt{Model: "acme/model-1", System: "Be brief.", User: "Hi [q18]"}); err != nil || a.Text != "BAD reply" ||
		a.Usage.InputTokens <= 0 || a.Usage.OutputTokens <= 0 {
		t.Errorf("opencode Run = %+v, %v", a, err)
	}
	starts(t, logPath)
	if _, err := opencode.Run(ctx, subscription.Prompt{Model: "other/model-1", User: "Hi"}); !errors.Is(err, subscription.ErrProof) ||
		!strings.Contains(err.Error(), "no sign-in for other") {
		t.Errorf("opencode Run for a provider with no sign-in: %v; want ErrProof", err)
	}
	if _, err := opencode.Run(ctx, subscription.Prompt{Model: "model-1", User: "Hi"}); err == nil || errors.Is(err, subscription.ErrProof) {
		t.Errorf("opencode Run with no provider: %v; want an error that is not a proof error", err)
	}

	t.Setenv("FAKE_RUNNER_AUTH", "api")
	opencode = newRunner(t, subscription.OpenCode)
	p, err = opencode.Check(ctx)
	if want := "opencode: auth for acme is an API key"; !errors.Is(err, subscription.ErrProof) || err.Error() != want || p.Subscription ||
		strings.Contains(p.Detail, "fake-key") {
		t.Errorf("opencode Check with an API key = %+v, %v; want ErrProof %q", p, err, want)
	}
	if _, err := opencode.Run(ctx, subscription.Prompt{Model: "acme/model-1", User: "Hi"}); !errors.Is(err, subscription.ErrProof) {
		t.Errorf("opencode Run with an API key: %v; want ErrProof", err)
	}
	if n := starts(t, logPath); n != 0 {
		t.Errorf("opencode started %d calls without a proof; want 0", n)
	}

	// OPENCODE_AUTH_CONTENT, when set, is the store opencode reads, so it is the one proved.
	t.Setenv("FAKE_RUNNER_AUTH", "oauth")
	t.Setenv("OPENCODE_AUTH_CONTENT", `{"acme": {"type": "api", "key": "fake-key"}}`)
	if _, err := newRunner(t, subscription.OpenCode).Check(ctx); !errors.Is(err, subscription.ErrProof) {
		t.Errorf("opencode Check with an API key in OPENCODE_AUTH_CONTENT: %v; want ErrProof", err)
	}
}

// A codex Run proves the sign-in itself, so a caller that never calls Check still fails closed.
func TestCodexRunProvesWithoutCheck(t *testing.T) {
	logPath := fakeEnv(t)
	ctx := context.Background()
	t.Setenv("FAKE_RUNNER_LOGIN", "Logged in using an API key - sk-fake***1234")
	r := newRunner(t, subscription.Codex)
	_, err := r.Run(ctx, subscription.Prompt{Model: "small-1", User: "Hi"})
	if !errors.Is(err, subscription.ErrProof) || !strings.Contains(err.Error(), "API key") || strings.Contains(err.Error(), "sk-") {
		t.Errorf("Run with an API key and no Check: %v; want ErrProof naming an API key and no part of it", err)
	}
	if n := starts(t, logPath); n != 0 {
		t.Errorf("Run started %d calls without a proof; want 0", n)
	}
	// A failed proof is not kept: once signed in with ChatGPT, the same Runner proves and answers.
	t.Setenv("FAKE_RUNNER_LOGIN", "Logged in using ChatGPT")
	if a, err := r.Run(ctx, subscription.Prompt{Model: "small-1", User: "Hi"}); err != nil || a.Text != "GOOD reply" {
		t.Errorf("Run signed in with ChatGPT = %+v, %v", a, err)
	}
	if n := starts(t, logPath); n != 1 {
		t.Errorf("%d starts, want 1", n)
	}
}

// Concurrent first calls on a new Runner start one proof between them, not one each. A wrapper around the
// fake runner logs each start's first word and makes a proof slow, so every call asks for the proof before
// the first one ends.
func TestProofOnceForConcurrentCalls(t *testing.T) {
	fakeEnv(t)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "starts")
	wrapper := filepath.Join(dir, "runner")
	script := "#!/bin/sh\necho \"$1\" >> '" + logPath + "'\ncase \"$1\" in login|debug) sleep 0.2 ;; esac\nexec '" + fakeBin + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ runner, model, proof string }{
		{subscription.Codex, "small-1", "login"},
		{subscription.OpenCode, "acme/model-1", "debug"},
	} {
		if err := os.Remove(logPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		env := "BOBR_RUNNER_" + strings.ToUpper(c.runner) + "_BIN"
		r, err := subscription.New(c.runner, func(k string) string {
			if k == env {
				return wrapper
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		subscription.SetLimits(r, 30*time.Second, 10*time.Millisecond)
		var wg sync.WaitGroup
		errs := make(chan error, 6)
		for range 6 {
			wg.Go(func() {
				_, err := r.Run(context.Background(), subscription.Prompt{Model: c.model, User: "Hi"})
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("%s Run: %v", c.runner, err)
			}
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(raw), c.proof+"\n"); n != 1 {
			t.Errorf("%s: 6 concurrent first calls started %d proofs; want 1", c.runner, n)
		}
	}
}

// A proof its caller cancels (Ctrl-C) answers the context's error, not ErrProof: the run stops either way,
// but it found no API key, so it must not say it did.
func TestCancelledProofIsNotAProofFailure(t *testing.T) {
	fakeEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, name := range subscription.Names() {
		if _, err := subscription.ProofOf(ctx, newRunner(t, name)); !errors.Is(err, context.Canceled) || errors.Is(err, subscription.ErrProof) {
			t.Errorf("%s proof with a cancelled context: %v; want context.Canceled, not ErrProof", name, err)
		}
	}
	for _, c := range []struct{ runner, model string }{{subscription.Codex, "small-1"}, {subscription.OpenCode, "acme/model-1"}} {
		_, err := newRunner(t, c.runner).Run(ctx, subscription.Prompt{Model: c.model, User: "Hi"})
		if !errors.Is(err, context.Canceled) || errors.Is(err, subscription.ErrProof) {
			t.Errorf("%s Run with a cancelled context: %v; want context.Canceled, not ErrProof", c.runner, err)
		}
	}
}

// Only claude reads the system text from a file; codex and opencode take it on standard input, so no
// system file is written for their calls. The temporary folder is watched during each call.
func TestSystemFileOnlyForClaude(t *testing.T) {
	fakeEnv(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("FAKE_RUNNER_SLEEP", "300ms")
	for _, c := range []struct {
		runner, model string
		want          bool
	}{
		{subscription.Claude, "haiku", true},
		{subscription.Codex, "small-1", false},
		{subscription.OpenCode, "acme/model-1", false},
	} {
		r := newRunner(t, c.runner)
		done := make(chan error, 1)
		go func() {
			_, err := r.Run(context.Background(), subscription.Prompt{Model: c.model, System: "Be brief.", User: "Hi"})
			done <- err
		}()
		var system, work bool
		for running := true; running; {
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("%s Run: %v", c.runner, err)
				}
				running = false
			case <-time.After(time.Millisecond):
			}
			entries, err := os.ReadDir(tmp)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				switch {
				case strings.HasPrefix(e.Name(), "bobr-runner-system-"):
					system = true
				case strings.HasPrefix(e.Name(), "bobr-runner-"):
					work = true
				}
				if !running {
					t.Errorf("%s: %s is still in the temporary folder after the call", c.runner, e.Name())
				}
			}
		}
		if !work {
			t.Fatalf("%s: no working folder seen in %s during the call", c.runner, tmp)
		}
		if system != c.want {
			t.Errorf("%s: a system file folder during the call is %v, want %v", c.runner, system, c.want)
		}
	}
}

// opencode allows every tool by default, so each call runs as an agent of bobr's own that denies them
// all, through OPENCODE_CONFIG_CONTENT; the person's own config variables never reach it.
func TestOpenCodeDeniesEveryTool(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"permission": {"*": "allow"}}`)
	t.Setenv("OPENCODE_CONFIG", filepath.Join(t.TempDir(), "opencode.json"))
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("OPENCODE_PERMISSION", `{"bash": "allow"}`)
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "0")
	r := newRunner(t, subscription.OpenCode)
	var contents, noProject []string
	for _, kv := range subscription.EnvOf(r, t.TempDir()) {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_PERMISSION":
			t.Errorf("the child's environment has %s", k)
		case "OPENCODE_CONFIG_CONTENT":
			contents = append(contents, v)
		case "OPENCODE_DISABLE_PROJECT_CONFIG":
			noProject = append(noProject, v)
		}
	}
	if len(contents) != 1 {
		t.Fatalf("the child's environment has %d OPENCODE_CONFIG_CONTENT, want 1", len(contents))
	}
	// opencode loads an opencode.json and a .opencode folder (plugins among them) from the working folder and
	// every folder above it, and anyone on the machine can write those under the temporary folder: this
	// variable turns that off, and the parent's own value never reaches the child.
	if !slices.Equal(noProject, []string{"1"}) {
		t.Errorf("the child's environment has OPENCODE_DISABLE_PROJECT_CONFIG %q, want exactly one \"1\"", noProject)
	}
	var cfg struct {
		Permission map[string]string `json:"permission"`
		Agent      map[string]struct {
			Mode       string            `json:"mode"`
			Permission map[string]string `json:"permission"`
		} `json:"agent"`
	}
	if err := json.Unmarshal([]byte(contents[0]), &cfg); err != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT is not JSON: %v\n%s", err, contents[0])
	}
	args := subscription.ArgsOf(r, subscription.Prompt{Model: "acme/model-1"}, "")
	i := slices.Index(args, "--agent")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("args %q name no --agent", args)
	}
	// The agent's only rule, "*": "deny", is the last rule opencode checks, so it denies every tool.
	if a, ok := cfg.Agent[args[i+1]]; !ok || a.Mode != "primary" || !maps.Equal(a.Permission, map[string]string{"*": "deny"}) {
		t.Errorf("agent %q in the config = %+v (found %v); want a primary agent whose permission is only \"*\": \"deny\"", args[i+1], a, ok)
	}
	// The top-level rules deny "*" and each built-in tool by name too.
	for _, tool := range []string{"*", "bash", "edit", "write", "read", "glob", "grep", "list", "lsp", "webfetch", "websearch", "task",
		"skill", "todowrite", "question", "external_directory"} {
		if cfg.Permission[tool] != "deny" {
			t.Errorf("top-level permission %q = %q, want deny", tool, cfg.Permission[tool])
		}
	}
	for tool, action := range cfg.Permission {
		if action != "deny" {
			t.Errorf("top-level permission %q = %q, want deny", tool, action)
		}
	}
	// The other runners get no opencode config.
	for _, name := range []string{subscription.Claude, subscription.Codex} {
		for _, kv := range subscription.EnvOf(newRunner(t, name), t.TempDir()) {
			if strings.HasPrefix(kv, "OPENCODE_CONFIG_CONTENT="+contents[0]) {
				t.Errorf("%s gets bobr's opencode config", name)
			}
		}
	}
}

func TestEnvironmentStripped(t *testing.T) {
	fakeEnv(t)
	set := []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK", "OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_API_KEY", "GROQ_API_KEY",
		"BOBR_KEY"}
	for _, k := range set {
		t.Setenv(k, "fake-value")
	}
	dump := filepath.Join(t.TempDir(), "dump")
	t.Setenv("FAKE_RUNNER_DUMP", dump)
	ctx := context.Background()
	for _, c := range []struct {
		runner, model string
		gone          func(name string) bool
	}{
		// No runner gets bobr's own settings (BOBR_*), the CLI's key among them.
		{"claude", "haiku", func(n string) bool { return slices.Contains(set[:3], n) || strings.HasPrefix(n, "BOBR_") }},
		{"codex", "small-1", func(n string) bool { return slices.Contains(set[3:6], n) || strings.HasPrefix(n, "BOBR_") }},
		{"opencode", "acme/model-1", func(n string) bool {
			return strings.HasSuffix(n, "_API_KEY") || strings.HasSuffix(n, "_BASE_URL") || strings.HasPrefix(n, "BOBR_")
		}},
	} {
		if _, err := newRunner(t, c.runner).Run(ctx, subscription.Prompt{Model: c.model, User: "Hi"}); err != nil {
			t.Fatalf("%s Run: %v", c.runner, err)
		}
		raw, err := os.ReadFile(dump)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		cwd := ""
		for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
			if rest, ok := strings.CutPrefix(line, "cwd "); ok {
				cwd = rest
				continue
			}
			names[line] = true
		}
		for n := range names {
			if c.gone(n) {
				t.Errorf("%s: the child's environment has %s", c.runner, n)
			}
		}
		for _, n := range set {
			if c.gone(n) == names[n] {
				t.Errorf("%s: %s in the child's environment is %v", c.runner, n, names[n])
			}
		}
		if !names["HOME"] || !names["PATH"] || !names["cwd-entries 0"] {
			t.Errorf("%s: dump %q; want HOME, PATH and cwd-entries 0", c.runner, raw)
		}
		if want := c.runner == "opencode"; names["OPENCODE_CONFIG_CONTENT"] != want {
			t.Errorf("%s: OPENCODE_CONFIG_CONTENT in the child's environment is %v, want %v", c.runner, names["OPENCODE_CONFIG_CONTENT"], want)
		}
		if _, err := os.Stat(cwd); cwd == "" || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the working folder %q is still there after the call (%v)", c.runner, cwd, err)
		}
	}
}

func TestAtMostThreeAtOnce(t *testing.T) {
	logPath := fakeEnv(t)
	t.Setenv("FAKE_RUNNER_SLEEP", "200ms")
	r := newRunner(t, subscription.Codex)
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		wg.Go(func() {
			_, err := r.Run(context.Background(), subscription.Prompt{Model: "small-1", User: "Hi"})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	type event struct {
		at    int64
		delta int
	}
	var events []event
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		what, at, _ := strings.Cut(line, " ")
		n, err := strconv.ParseInt(at, 10, 64)
		if err != nil {
			t.Fatalf("log line %q", line)
		}
		d := 1
		if what == "end" {
			d = -1
		}
		events = append(events, event{n, d})
	}
	if len(events) != 12 {
		t.Fatalf("log has %d lines, want 6 starts and 6 ends", len(events))
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].at != events[j].at {
			return events[i].at < events[j].at
		}
		return events[i].delta < events[j].delta
	})
	depth, most := 0, 0
	for _, e := range events {
		depth += e.delta
		most = max(most, depth)
	}
	if most > 3 || most < 2 {
		t.Errorf("at most %d calls ran at once; want 3 or fewer (and some at once)", most)
	}
}

func TestTimeoutRetriesThenFails(t *testing.T) {
	logPath := fakeEnv(t)
	t.Setenv("FAKE_RUNNER_SLEEP", "5s")
	r := newRunner(t, subscription.Claude)
	subscription.SetLimits(r, 300*time.Millisecond, 10*time.Millisecond)
	start := time.Now()
	_, err := r.Run(context.Background(), ask)
	if err == nil || !strings.Contains(err.Error(), "timed out after 300ms") || errors.Is(err, subscription.ErrProof) {
		t.Errorf("Run: %v; want an error naming the timeout", err)
	}
	if n := starts(t, logPath); n != 3 {
		t.Errorf("%d starts, want 3", n)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("Run took %s; the processes were not stopped at the timeout", d)
	}
}

func TestOutputLimit(t *testing.T) {
	logPath := fakeEnv(t)
	t.Setenv("FAKE_RUNNER_BIG", "1")
	_, err := newRunner(t, subscription.Codex).Run(context.Background(), subscription.Prompt{Model: "small-1", User: "Hi"})
	if err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Errorf("Run: %v; want an error naming 1 MiB", err)
	}
	starts(t, logPath)
}

func TestRetriesRecover(t *testing.T) {
	logPath := fakeEnv(t)
	failFile := filepath.Join(t.TempDir(), "fail")
	t.Setenv("FAKE_RUNNER_FAIL_FILE", failFile)
	r := newRunner(t, subscription.Claude)
	if err := os.WriteFile(failFile, []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, err := r.Run(context.Background(), ask); err != nil || a.Text != "GOOD reply" {
		t.Errorf("Run after two failures = %+v, %v; want the third attempt's answer", a, err)
	}
	if n := starts(t, logPath); n != 3 {
		t.Errorf("%d starts, want 3", n)
	}
	if err := os.WriteFile(failFile, []byte("3"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), ask); err == nil || !strings.Contains(err.Error(), "3 attempts failed") ||
		!strings.Contains(err.Error(), "exited with status 1") {
		t.Errorf("Run after three failures: %v; want an error after 3 attempts", err)
	}
	if n := starts(t, logPath); n != 3 {
		t.Errorf("%d starts, want 3", n)
	}
}

func TestNotInstalled(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-claude")
	_, err := subscription.New(subscription.Claude, func(k string) string {
		if k == "BOBR_RUNNER_CLAUDE_BIN" {
			return missing
		}
		return ""
	})
	if !errors.Is(err, subscription.ErrNotInstalled) || !strings.Contains(err.Error(), "claude is not installed") {
		t.Errorf("New with a missing binary: %v; want claude is not installed", err)
	}
	// A bare name in BOBR_RUNNER_<NAME>_BIN is looked up on PATH, not in the current folder.
	bin := t.TempDir()
	if err := os.Symlink(fakeBin, filepath.Join(bin, "claude-beta")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	r, err := subscription.New(subscription.Claude, func(k string) string {
		if k == "BOBR_RUNNER_CLAUDE_BIN" {
			return "claude-beta"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("New with a bare name on PATH: %v", err)
	}
	if p, err := r.Check(context.Background()); err != nil || p.Version != "fake-runner 1.0.0" {
		t.Errorf("Check of a binary found on PATH = %+v, %v", p, err)
	}
	// A bare name that is not on PATH: the error names the variable it came from, which is set.
	_, err = subscription.New(subscription.Claude, func(k string) string {
		if k == "BOBR_RUNNER_CLAUDE_BIN" {
			return "claude"
		}
		return ""
	})
	if !errors.Is(err, subscription.ErrNotInstalled) || !strings.Contains(err.Error(), "claude (BOBR_RUNNER_CLAUDE_BIN)") ||
		strings.Contains(err.Error(), "is not set") {
		t.Errorf("New with BOBR_RUNNER_CLAUDE_BIN=claude not on PATH: %v; want claude is not installed, naming the variable as set", err)
	}
	_, err = subscription.New(subscription.Claude, func(string) string { return "" })
	if !errors.Is(err, subscription.ErrNotInstalled) || !strings.Contains(err.Error(), "no claude on PATH, and BOBR_RUNNER_CLAUDE_BIN is not set") {
		t.Errorf("New with no claude on PATH and no variable: %v; want claude is not installed, the variable not set", err)
	}
	if _, err := subscription.New("gemini", func(string) string { return "" }); err == nil || errors.Is(err, subscription.ErrNotInstalled) {
		t.Errorf("New(gemini): %v; want an unknown runner error", err)
	}
	if got := subscription.Names(); !slices.Equal(got, []string{"claude", "codex", "opencode"}) {
		t.Errorf("Names() = %v", got)
	}
}

func TestArgs(t *testing.T) {
	want := map[string][]string{
		"claude": {"-p", "--safe-mode", "--setting-sources", "", "--model", "haiku", "--output-format", "stream-json", "--verbose",
			"--tools", "", "--system-prompt-file", "/tmp/s/system.txt", "--no-session-persistence", "--disable-slash-commands"},
		"codex": {"exec", "--json", "--skip-git-repo-check", "--sandbox", "read-only", "--ignore-user-config", "--ephemeral",
			"--disable", "shell_tool", "--disable", "unified_exec", "--model", "haiku", "-"},
		"opencode": {"run", "--model", "haiku", "--agent", "bobr-eval", "--format", "json"},
	}
	for _, name := range subscription.Names() {
		got := subscription.ArgsOf(newRunner(t, name), ask, "/tmp/s/system.txt")
		if !slices.Equal(got, want[name]) {
			t.Errorf("%s args = %q\nwant %q", name, got, want[name])
		}
	}
}

func TestConfigHash(t *testing.T) {
	h := subscription.ConfigHash("claude", "haiku", "Be brief.", "Hi", 1)
	var b bytes.Buffer
	for _, v := range []string{"claude", "haiku", "Be brief.", "Hi", "1"} {
		_ = binary.Write(&b, binary.BigEndian, uint64(len(v)))
		b.WriteString(v)
	}
	sum := sha256.Sum256(b.Bytes())
	if want := hex.EncodeToString(sum[:]); h != want {
		t.Errorf("ConfigHash = %s, want %s", h, want)
	}
	if h != subscription.ConfigHash("claude", "haiku", "Be brief.", "Hi", 1) {
		t.Error("ConfigHash is not stable")
	}
	for i, other := range []string{
		subscription.ConfigHash("codex", "haiku", "Be brief.", "Hi", 1),
		subscription.ConfigHash("claude", "sonnet", "Be brief.", "Hi", 1),
		subscription.ConfigHash("claude", "haiku", "Be short.", "Hi", 1),
		subscription.ConfigHash("claude", "haiku", "Be brief.", "Hello", 1),
		subscription.ConfigHash("claude", "haiku", "Be brief.", "Hi", 2),
	} {
		if other == h {
			t.Errorf("change %d gave the same hash", i)
		}
	}
	if subscription.ConfigHash("claude", "ab", "c", "Hi", 1) == subscription.ConfigHash("claude", "a", "bc", "Hi", 1) {
		t.Error(`("ab", "c") and ("a", "bc") give the same hash`)
	}
}

func TestPromptFrom(t *testing.T) {
	text := func(s string) []core.ContentPart { return []core.ContentPart{{Type: core.PartText, Text: s}} }
	p, err := subscription.PromptFrom("haiku", core.Request{
		System:   []core.ContentPart{{Type: core.PartText, Text: "Be brief."}, {Type: core.PartText, Text: "Be kind."}},
		Messages: []core.Message{{Role: core.RoleUser, Content: text("Where is my order?")}},
	})
	if want := (subscription.Prompt{Model: "haiku", System: "Be brief.\nBe kind.", User: "Where is my order?"}); err != nil || p != want {
		t.Errorf("one message: %+v, %v; want %+v", p, err, want)
	}
	p, err = subscription.PromptFrom("haiku", core.Request{Messages: []core.Message{
		{Role: core.RoleUser, Content: text("Hi")},
		{Role: core.RoleAssistant, Content: text("Hello, how can I help?")},
		{Role: core.RoleUser, Content: text("Where is my order?")},
	}})
	if want := "user: Hi\n\nassistant: Hello, how can I help?\n\nuser: Where is my order?"; err != nil || p.User != want || p.System != "" {
		t.Errorf("three turns: %+v, %v; want user %q", p, err, want)
	}
	for name, req := range map[string]core.Request{
		"an image part": {Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
			{Type: core.PartText, Text: "What is this?"}, {Type: core.PartImage, ImageURL: "https://example.com/a.png"}}}}},
		"a tool":            {Tools: []core.Tool{{Name: "lookup"}}, Messages: []core.Message{{Role: core.RoleUser, Content: text("Hi")}}},
		"a response format": {ResponseFormat: &core.ResponseFormat{}, Messages: []core.Message{{Role: core.RoleUser, Content: text("Hi")}}},
		"a tool call": {Messages: []core.Message{{Role: core.RoleUser, Content: text("Hi")},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "t1", Name: "lookup"}}}}},
		"a system image": {System: []core.ContentPart{{Type: core.PartImage, ImageURL: "https://example.com/a.png"}},
			Messages: []core.Message{{Role: core.RoleUser, Content: text("Hi")}}},
	} {
		if _, err := subscription.PromptFrom("haiku", req); err == nil || !strings.Contains(err.Error(), "runner candidates take text only") ||
			strings.Contains(err.Error(), "Hi") || strings.Contains(err.Error(), "What is this") {
			t.Errorf("%s: %v; want the text-only error, naming no text", name, err)
		}
	}
}
