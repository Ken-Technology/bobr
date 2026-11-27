// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doctest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		want, got string
		ok        bool
		line      int
		wl, gl    string
	}{
		{want: "a\nb\n", got: "a\nb\n", ok: true},
		{want: "", got: "", ok: true},
		{want: "a", got: "a\n", ok: true},
		{want: "a\n", got: "a\n\n", ok: true},
		{want: "a  \nb", got: "a\nb   \n", ok: true},
		// ... matches zero, one and many lines, at the start, in the middle and at the end.
		{want: "...\nc", got: "c", ok: true},
		{want: "...\nc", got: "a\nc", ok: true},
		{want: "...\nc", got: "a\nb\nc", ok: true},
		{want: "a\n...\nc", got: "a\nc", ok: true},
		{want: "a\n...\nc", got: "a\nb\nc", ok: true},
		{want: "a\n...\nc", got: "a\nx\ny\nz\nc", ok: true},
		{want: "a\n...", got: "a", ok: true},
		{want: "a\n...", got: "a\nb\nc", ok: true},
		{want: "...", got: "", ok: true},
		{want: "...\nb\n...\nb", got: "b\nb\nb", ok: true},
		// The quickstart's answer: one line or more, then the vendor.
		{want: "<any>\n...\nfake-a", got: "billing\nfake-a", ok: true},
		{want: "<any>\n...\nfake-a", got: "billing, since the ticket\nis about a charge\nfake-a", ok: true},
		// <any> inside a line.
		{want: "cost <any> USD", got: "cost 0.0001 USD", ok: true},
		{want: "<any>", got: "anything at all", ok: true},
		{want: "a<any>b<any>c", got: "a1b2c", ok: true},
		{want: "cost <any> USD", got: "cost 1 EUR", line: 1, wl: "cost <any> USD", gl: "cost 1 EUR"},
		{want: "a.b", got: "axb", line: 1, wl: "a.b", gl: "axb"},
		// A mismatch names the first line of want that failed and what got held there.
		{want: "a\nb\nc", got: "a\nb\nd", line: 3, wl: "c", gl: "d"},
		{want: "a\nb", got: "a", line: 2, wl: "b", gl: ""},
		{want: "a", got: "a\nb", line: 2, wl: "", gl: "b"},
		{want: "a\n...\nc", got: "a\nb", line: 3, wl: "c", gl: "b"},
		{want: "", got: "x", line: 1, wl: "", gl: "x"},
	} {
		ok, line, wl, gl := Match(c.want, c.got)
		if ok != c.ok || line != c.line || wl != c.wl || gl != c.gl {
			t.Errorf("Match(%q, %q) = %v, %d, %q, %q; want %v, %d, %q, %q", c.want, c.got, ok, line, wl, gl, c.ok, c.line, c.wl, c.gl)
		}
	}
}

// runPage parses the page lines (front matter added) and runs it in a temporary folder with only PATH set.
func runPage(t *testing.T, o RunOptions, lines ...string) (int, *Failure) {
	t.Helper()
	p, err := Parse("docs/run.md", page(append([]string{"---", "test: demo", "---"}, lines...)...))
	if err != nil {
		t.Fatal(err)
	}
	if o.Dir == "" {
		o.Dir = t.TempDir()
	}
	if o.Env == nil {
		o.Env = map[string]string{"PATH": os.Getenv("PATH")}
	}
	return Run(context.Background(), p, o)
}

func TestRunSharesEnvironment(t *testing.T) {
	n, f := runPage(t, RunOptions{Env: map[string]string{"PATH": os.Getenv("PATH"), "START": "it's here", "GONE": "x"}},
		"```sh test", "x=hello", "unset GONE", "```",
		"```sh test", "export y=world", "```",
		"```sh test", `echo "$x $y"`, `echo "$START"`, `echo "${GONE-unset}"`, "```",
		"```text output", "hello world", "it's here", "unset", "```",
	)
	if f != nil || n != 3 {
		t.Fatalf("ran %d blocks, failure %v", n, f)
	}
}

// A pinned variable holds its pinned value at the start of every block, even after a setup block exported
// another value; inside that block the block's own value holds, and what else it exported is kept.
func TestRunPinsVariables(t *testing.T) {
	n, f := runPage(t, RunOptions{
		Env:      map[string]string{"PATH": os.Getenv("PATH"), "URL": "from-env"},
		Pin:      map[string]string{"URL": "pinned", "PORT": "it's 4242"},
		RunSetup: true,
	},
		"```sh test setup", `echo "$URL $PORT"`, "export URL=http://localhost:8080 OTHER=kept", `echo "$URL"`, "```",
		"```text output", "pinned it's 4242", "http://localhost:8080", "```",
		"```sh test", `echo "$URL $PORT $OTHER"`, "```",
		"```text output", "pinned it's 4242 kept", "```",
	)
	if f != nil || n != 2 {
		t.Fatalf("ran %d blocks, failure %v", n, f)
	}
}

func TestRunExitCodes(t *testing.T) {
	if n, f := runPage(t, RunOptions{}, "```sh test exit=3", "exit 3", "```"); f != nil || n != 1 {
		t.Errorf("exit 3 with exit=3: ran %d, failure %v", n, f)
	}
	_, f := runPage(t, RunOptions{}, "```sh test", "echo oops >&2", "exit 3", "```")
	if f == nil || !strings.Contains(f.Message, "exit 3") || !strings.Contains(f.Message, "oops") || f.Line != 4 {
		t.Errorf("exit 3 without exit=3: failure %v", f)
	}
	_, f = runPage(t, RunOptions{}, "```sh test", "set -e; false; echo no", "```")
	if f == nil || !strings.Contains(f.Message, "exit 1") {
		t.Errorf("set -e; false: failure %v", f)
	}
	// set -e stops the block, and what it assigned before is still saved for the next one.
	n, f := runPage(t, RunOptions{},
		"```sh test exit=1", "kept=yes", "set -e", "false", "echo no", "```", "```text output", "```",
		"```sh test", `echo "$kept"`, "```", "```text output", "yes", "```",
	)
	if f != nil || n != 2 {
		t.Errorf("environment after set -e: ran %d, failure %v", n, f)
	}
}

func TestRunOutputMismatch(t *testing.T) {
	n, f := runPage(t, RunOptions{}, "```sh test", "echo a; echo b", "```", "```text output", "a", "c", "```")
	if f == nil || n != 1 {
		t.Fatalf("ran %d, failure %v", n, f)
	}
	want := `docs/run.md:4: output line 2: want "c", got "b"`
	if !strings.HasPrefix(f.Error(), want) {
		t.Errorf("failure %q, want it to start with %q", f.Error(), want)
	}
}

func TestRunSkipsSetup(t *testing.T) {
	for _, setup := range []bool{false, true} {
		dir := t.TempDir()
		n, f := runPage(t, RunOptions{Dir: dir, RunSetup: setup},
			"```sh test setup", "touch made-by-setup", "```", "```sh test", "true", "```")
		_, err := os.Stat(filepath.Join(dir, "made-by-setup"))
		if f != nil || (err == nil) != setup {
			t.Errorf("RunSetup %v: failure %v, file made: %v", setup, f, err == nil)
		}
		if want := map[bool]int{false: 1, true: 2}[setup]; n != want {
			t.Errorf("RunSetup %v: ran %d blocks, want %d", setup, n, want)
		}
	}
}

func TestRunTimeout(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	_, f := runPage(t, RunOptions{Dir: dir, Timeout: time.Second},
		"```sh test", `echo $$ > pid`, "sleep 30 &", "sleep 30", "```")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
	if f == nil || !strings.Contains(f.Message, "timed out after 1s") {
		t.Fatalf("failure %v", f)
	}
	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pgid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	// bash ran as the leader of its own group, so its PID names the group. The killed sleeps are
	// reparented and reaped by init, which may take a moment.
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := syscall.Kill(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("process group %d is still there: %v", pgid, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunStopsAtFirstFailure(t *testing.T) {
	dir := t.TempDir()
	n, f := runPage(t, RunOptions{Dir: dir},
		"```sh test", "exit 1", "```", "```sh test", "touch after", "```")
	if f == nil || n != 1 {
		t.Errorf("ran %d, failure %v", n, f)
	}
	if _, err := os.Stat(filepath.Join(dir, "after")); err == nil {
		t.Error("the block after the failure ran")
	}
}

// A process a block leaves running in the background still runs in the next block, and is gone once the
// page has ended.
func TestRunStopsBackgroundProcessesWhenThePageEnds(t *testing.T) {
	dir := t.TempDir()
	n, f := runPage(t, RunOptions{Dir: dir},
		"```sh test", "sleep 300 >/dev/null 2>&1 &", `echo "$!" > pid`, "```",
		"```sh test", `kill -0 "$(cat pid)"`, "```")
	if f != nil || n != 2 {
		t.Fatalf("ran %d blocks, failure %v", n, f)
	}
	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	// The killed sleep is reparented and reaped by init, which may take a moment.
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the background sleep %d still runs after the page ended: %v", pid, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A block whose own trap on EXIT, or an exec, replaced the trap that saves its environment fails and says
// why, instead of leaving the next block without what it assigned.
func TestRunFailsABlockThatDropsTheEnvironment(t *testing.T) {
	for _, line := range []string{"trap 'echo bye' EXIT", "exec true"} {
		n, f := runPage(t, RunOptions{},
			"```sh test", "x=kept", line, "```",
			"```sh test", `echo "${x-lost}"`, "```", "```text output", "kept", "```")
		if f == nil || n != 1 || f.Line != 4 || !strings.Contains(f.Message, "trap on EXIT, or an exec") {
			t.Errorf("%s: ran %d blocks, failure %v", line, n, f)
		}
	}
}
