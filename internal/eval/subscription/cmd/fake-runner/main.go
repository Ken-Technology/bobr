// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command fake-runner stands in for the claude, codex and opencode command-line tools in tests.
// It acts as one of them by its arguments, answers invented text and calls no network:
//
//	fake-runner --version          prints "fake-runner 1.0.0"
//	fake-runner login status       codex: prints FAKE_RUNNER_LOGIN, "Logged in using ChatGPT" by default
//	fake-runner debug paths        opencode: writes the auth store and names its folder as the data path
//	fake-runner -p ...             claude: a stream-json answer
//	fake-runner exec ...           codex: exec --json events
//	fake-runner run ...            opencode: run --format json events
//
// The answer is "BAD reply" when the prompt holds [q12] or [q18], else "GOOD reply". Usage: input tokens
// are the prompt's length in bytes divided by 4, output tokens the answer's length divided by 4.
//
// Environment: FAKE_RUNNER_API_KEY_SOURCE (claude's apiKeySource, default "none"), FAKE_RUNNER_LOGIN,
// FAKE_RUNNER_AUTH ("oauth" by default, "api" for an API key in opencode's store), FAKE_RUNNER_DATA (the
// folder the opencode store is written to), and the test hooks FAKE_RUNNER_SLEEP, FAKE_RUNNER_BIG,
// FAKE_RUNNER_FAIL_FILE, FAKE_RUNNER_LOG and FAKE_RUNNER_DUMP.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Fprintln(stdout, "fake-runner 1.0.0")
		return 0
	case len(args) >= 2 && args[0] == "login" && args[1] == "status":
		line := os.Getenv("FAKE_RUNNER_LOGIN")
		if line == "" {
			line = "Logged in using ChatGPT"
		}
		fmt.Fprintln(stderr, line) // codex prints its login status on stderr
		if strings.HasPrefix(line, "Not logged in") {
			return 1
		}
		return 0
	case len(args) >= 2 && args[0] == "debug" && args[1] == "paths":
		return debugPaths(stdout, stderr)
	case slices.Contains(args, "-p"):
		return answer(claudeMode, args, stdin, stdout, stderr)
	case len(args) > 0 && args[0] == "exec":
		return answer(codexMode, args, stdin, stdout, stderr)
	case len(args) > 0 && args[0] == "run":
		return answer(opencodeMode, args, stdin, stdout, stderr)
	}
	fmt.Fprintf(stderr, "fake-runner: unknown arguments %q\n", args)
	return 2
}

// debugPaths writes opencode's auth store into FAKE_RUNNER_DATA (a folder under the temporary folder
// when unset) and prints the folder as opencode debug paths prints its data path. The store holds one
// invented provider, acme, signed in as FAKE_RUNNER_AUTH says.
func debugPaths(stdout, stderr io.Writer) int {
	dir := os.Getenv("FAKE_RUNNER_DATA")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("fake-runner-data-%d", os.Getuid()))
	}
	entry := map[string]any{"type": "oauth", "refresh": "fake-refresh", "access": "fake-access", "expires": 0}
	if os.Getenv("FAKE_RUNNER_AUTH") == "api" {
		entry = map[string]any{"type": "api", "key": "fake-key"}
	}
	raw, _ := json.Marshal(map[string]any{"acme": entry})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(stderr, "fake-runner:", err)
		return 1
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".auth-%d.json", os.Getpid()))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		fmt.Fprintln(stderr, "fake-runner:", err)
		return 1
	}
	if err := os.Rename(tmp, filepath.Join(dir, "auth.json")); err != nil {
		fmt.Fprintln(stderr, "fake-runner:", err)
		return 1
	}
	home, _ := os.UserHomeDir()
	fmt.Fprintf(stdout, "home       %s\ndata       %s\nconfig     %s\n", home, dir, filepath.Join(dir, "config"))
	return 0
}

type mode int

const (
	claudeMode mode = iota
	codexMode
	opencodeMode
)

// answer runs one call: the hooks, then the tool's output.
func answer(m mode, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	logLine("start")
	defer logLine("end")
	if err := dump(); err != nil {
		fmt.Fprintln(stderr, "fake-runner:", err)
		return 1
	}
	if failNow() {
		fmt.Fprintln(stderr, "fake-runner: failing as FAKE_RUNNER_FAIL_FILE asks")
		return 1
	}
	model, problem := checkArgs(m, args)
	if problem != "" {
		fmt.Fprintln(stderr, "fake-runner:", problem)
		return 2
	}
	in, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "fake-runner:", err)
		return 1
	}
	prompt := string(in)
	if m == claudeMode {
		system, err := os.ReadFile(flagValue(args, "--system-prompt-file"))
		if err != nil {
			fmt.Fprintln(stderr, "fake-runner:", err)
			return 1
		}
		prompt = string(system) + prompt
		src := os.Getenv("FAKE_RUNNER_API_KEY_SOURCE")
		if src == "" {
			src = "none"
		}
		cwd, _ := os.Getwd()
		emit(stdout, map[string]any{"type": "system", "subtype": "init", "cwd": cwd, "session_id": "fake-session",
			"tools": []string{}, "mcp_servers": []any{}, "model": "fake-" + model, "permissionMode": "default",
			"apiKeySource": src, "claude_code_version": "1.0.0"})
	}
	if d := os.Getenv("FAKE_RUNNER_SLEEP"); d != "" {
		wait, err := time.ParseDuration(d)
		if err != nil {
			fmt.Fprintln(stderr, "fake-runner: FAKE_RUNNER_SLEEP:", err)
			return 2
		}
		time.Sleep(wait)
	}
	if os.Getenv("FAKE_RUNNER_BIG") == "1" {
		chunk := strings.Repeat("x", 1023) + "\n"
		for range 2 * 1024 {
			if _, err := io.WriteString(stdout, chunk); err != nil {
				return 1
			}
		}
		return 0
	}
	text := "GOOD reply"
	if strings.Contains(prompt, "[q12]") || strings.Contains(prompt, "[q18]") {
		text = "BAD reply"
	}
	input, output := len(prompt)/4, len(text)/4
	switch m {
	case claudeMode:
		usage := map[string]any{"input_tokens": input, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0, "output_tokens": output}
		emit(stdout, map[string]any{"type": "assistant", "session_id": "fake-session", "message": map[string]any{
			"id": "msg_fake", "type": "message", "role": "assistant", "model": "fake-" + model,
			"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn", "usage": usage}})
		emit(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "duration_ms": 1, "num_turns": 1,
			"result": text, "session_id": "fake-session", "total_cost_usd": 0, "usage": usage})
	case codexMode:
		emit(stdout, map[string]any{"type": "thread.started", "thread_id": "fake-thread"})
		emit(stdout, map[string]any{"type": "turn.started"})
		emit(stdout, map[string]any{"type": "item.completed", "item": map[string]any{"id": "item_0", "type": "agent_message", "text": text}})
		emit(stdout, map[string]any{"type": "turn.completed", "usage": map[string]any{"input_tokens": input, "cached_input_tokens": 0, "output_tokens": output}})
	case opencodeMode:
		now := time.Now().UnixMilli()
		emit(stdout, map[string]any{"type": "step_start", "timestamp": now, "sessionID": "fake-session",
			"part": map[string]any{"id": "prt_1", "sessionID": "fake-session", "messageID": "msg_fake", "type": "step-start"}})
		emit(stdout, map[string]any{"type": "text", "timestamp": now, "sessionID": "fake-session",
			"part": map[string]any{"id": "prt_2", "sessionID": "fake-session", "messageID": "msg_fake", "type": "text", "text": text,
				"time": map[string]any{"start": now, "end": now}}})
		emit(stdout, map[string]any{"type": "step_finish", "timestamp": now, "sessionID": "fake-session",
			"part": map[string]any{"id": "prt_3", "sessionID": "fake-session", "messageID": "msg_fake", "type": "step-finish", "reason": "stop", "cost": 0,
				"tokens": map[string]any{"input": input, "output": output, "reasoning": 0, "cache": map[string]any{"read": 0, "write": 0}}}})
	}
	return 0
}

// checkArgs checks the flags a tool's call must carry and answers the model asked for.
func checkArgs(m mode, args []string) (model, problem string) {
	model = flagValue(args, "--model")
	if model == "" {
		return "", "no --model"
	}
	switch m {
	case claudeMode:
		for _, f := range []string{"--setting-sources", "--tools"} {
			if !slices.Contains(args, f) || flagValue(args, f) != "" {
				return "", f + ` "" is missing`
			}
		}
		if flagValue(args, "--output-format") != "stream-json" || flagValue(args, "--system-prompt-file") == "" {
			return "", "want --output-format stream-json and --system-prompt-file"
		}
	case codexMode:
		if !slices.Contains(args, "--json") || args[len(args)-1] != "-" || flagValue(args, "--sandbox") != "read-only" {
			return "", "want --json, --sandbox read-only and - last"
		}
	case opencodeMode:
		if flagValue(args, "--format") != "json" || !strings.Contains(model, "/") {
			return "", "want --format json and a provider/model"
		}
	}
	return model, ""
}

// flagValue answers the word after the flag name, "" when there is none.
func flagValue(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func emit(w io.Writer, v any) {
	raw, _ := json.Marshal(v)
	fmt.Fprintf(w, "%s\n", raw)
}

// logLine appends "<what> <unix nanos>" to FAKE_RUNNER_LOG.
func logLine(what string) {
	path := os.Getenv("FAKE_RUNNER_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %d\n", what, time.Now().UnixNano())
}

// dump writes the names of the environment variables, then cwd-entries <n>, to FAKE_RUNNER_DUMP.
func dump() error {
	path := os.Getenv("FAKE_RUNNER_DUMP")
	if path == "" {
		return nil
	}
	var names []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		names = append(names, k)
	}
	sort.Strings(names)
	entries, err := os.ReadDir(".")
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	out := strings.Join(names, "\n") + fmt.Sprintf("\ncwd %s\ncwd-entries %d\n", cwd, len(entries))
	return os.WriteFile(path, []byte(out), 0o600)
}

// failNow reads the number in FAKE_RUNNER_FAIL_FILE: above 0, it writes the number less one and answers true.
func failNow() bool {
	path := os.Getenv("FAKE_RUNNER_FAIL_FILE")
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if n <= 0 {
		return false
	}
	_ = os.WriteFile(path, []byte(strconv.Itoa(n-1)), 0o600)
	return true
}
