// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/sdk/testcases/runner"
)

// TestCasesWithReferenceDriver runs every shared case against the Go reference driver in
// refdriver_test.go, so the cases are proven on every CI run before any SDK exists.
func TestCasesWithReferenceDriver(t *testing.T) {
	runner.Run(t, runner.CasesDir, func(t *testing.T) runner.Driver { return newRefDriver(t) })
}

// TestCasesWithSDKDriver runs every shared case against the driver command in BOBR_SDK_DRIVER,
// run from the repo root. `make sdk-cases DRIVER="..."` sets it.
func TestCasesWithSDKDriver(t *testing.T) {
	cmd := os.Getenv("BOBR_SDK_DRIVER")
	if cmd == "" {
		t.Skip("BOBR_SDK_DRIVER is not set; run make sdk-cases DRIVER=\"<command>\"")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	runner.Run(t, runner.CasesDir, func(t *testing.T) runner.Driver { return runner.StartProcess(t, cmd, root) })
}

// TestRunnerReportsMismatch proves a wrong expectation fails the case and names the case, the step and the path.
func TestRunnerReportsMismatch(t *testing.T) {
	dir := t.TempDir()
	bad := `{"name": "wrong_text", "description": "expects the wrong text",
      "steps": [{"sdk": {"op": "call", "operation": "support.reply", "messages": [{"role": "user", "content": "hi"}]},
                 "expect": {"ok": true, "text": "Goodbye"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "01-wrong.json"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	cases, err := runner.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	problems := runner.RunCase(t, cases[0], runner.Probe(t), func(t *testing.T) runner.Driver { return newRefDriver(t) })
	got := strings.Join(problems, "\n")
	if !strings.Contains(got, "case wrong_text, step 1 (sdk)") || !strings.Contains(got, "$.text") {
		t.Fatalf("mismatch report = %q", got)
	}
}

// TestStartProcessSpeaksLines proves the process driver speaks the line protocol, with cat as the driver:
// cat echoes each line back, and exits when its stdin closes.
func TestStartProcessSpeaksLines(t *testing.T) {
	d := runner.StartProcess(t, "cat", t.TempDir())
	msg := map[string]any{"op": "config", "ok": true}
	got, err := d.Send(msg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, msg) {
		t.Fatalf("cat answered %v, want %v", got, msg)
	}
	start := time.Now()
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("Close took %s", time.Since(start))
	}
	if err := d.Close(); err != nil {
		t.Fatalf("a second Close: %v", err)
	}
}

// TestStartProcessReportsBadDriver proves a driver that answers a line that is not JSON, or exits
// without an answer, is an error that says so.
func TestStartProcessReportsBadDriver(t *testing.T) {
	d := runner.StartProcess(t, "read line; echo not json; echo oops >&2", t.TempDir())
	if _, err := d.Send(map[string]any{"op": "config"}); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Fatalf("Send to a driver that answers text = %v", err)
	}
	if _, err := d.Send(map[string]any{"op": "flush"}); err == nil ||
		!(strings.Contains(err.Error(), "exited") || strings.Contains(err.Error(), "closed its stdout")) {
		t.Fatalf("Send to a driver that has exited = %v", err)
	}
}

// TestStartProcessCloseKillsChildren proves Close of a driver that does not exit kills the SDK sh runs
// as a child too, not only sh, and names the problem once.
func TestStartProcessCloseKillsChildren(t *testing.T) {
	dir := t.TempDir()
	d := runner.StartProcess(t, "sleep 300 & echo $! > child.pid; wait", dir)
	var pid int
	for deadline := time.Now().Add(5 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the driver wrote no child.pid")
		}
		b, _ := os.ReadFile(filepath.Join(dir, "child.pid"))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}

	err := d.Close()
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL) // the child this test started, which Close left running
			t.Fatalf("the driver's child %d still runs after Close", pid)
		}
	}
	if err == nil || !strings.HasPrefix(err.Error(), "driver: it did not exit") {
		t.Fatalf("Close of a driver that does not exit = %v", err)
	}
}
