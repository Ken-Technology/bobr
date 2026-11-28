// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
	runner.RunPrompts(t, runner.PromptsDir, func(t *testing.T) runner.Driver { return newRefDriver(t) })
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
	runner.RunPrompts(t, runner.PromptsDir, func(t *testing.T) runner.Driver { return runner.StartProcess(t, cmd, root) })
}

// TestLoadPrompts proves the prompt folder loads, every case needs the feature prompts, and the render vectors
// case has one step per vector of render.json.
func TestLoadPrompts(t *testing.T) {
	cases, err := runner.LoadPrompts(runner.PromptsDir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(runner.PromptsDir, "render.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Cases []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(b, &vectors); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range cases {
		if c.Feature != runner.PromptsFeature {
			t.Errorf("case %s: feature %q, want %q", c.Name, c.Feature, runner.PromptsFeature)
		}
		if !strings.HasPrefix(c.Name, "prompt_") {
			t.Errorf("case %s: a prompt case name starts with prompt_", c.Name)
		}
		if c.Name == runner.RenderVectorsCase {
			found = true
			if len(c.Steps) != len(vectors.Cases) || len(vectors.Cases) == 0 {
				t.Errorf("the vectors case has %d steps, want %d", len(c.Steps), len(vectors.Cases))
			}
		}
	}
	if !found || len(cases) < 2 {
		t.Fatalf("LoadPrompts gave %d cases, the vectors case found: %v", len(cases), found)
	}
}

// noFeatures is a driver whose config answer lists no features, as an SDK driver built before the prompt rules.
type noFeatures struct{ runner.Driver }

func (d noFeatures) Send(m map[string]any) (map[string]any, error) {
	ans, err := d.Driver.Send(m)
	if m["op"] == "config" {
		delete(ans, "features")
	}
	return ans, err
}

// TestPromptCasesSkipWithoutFeature proves a driver that does not list the feature prompts skips a prompt case
// instead of failing it, and still passes an old case.
func TestPromptCasesSkipWithoutFeature(t *testing.T) {
	newDriver := func(t *testing.T) runner.Driver { return noFeatures{newRefDriver(t)} }
	prompts, err := runner.LoadPrompts(runner.PromptsDir)
	if err != nil {
		t.Fatal(err)
	}
	var sub *testing.T
	t.Run("prompt_case", func(t *testing.T) {
		sub = t
		problems := runner.RunCase(t, prompts[0], newDriver)
		t.Errorf("case %s ran instead of skipping: %v", prompts[0].Name, problems)
	})
	if !sub.Skipped() {
		t.Fatalf("case %s was not skipped", prompts[0].Name)
	}

	old, err := runner.Load(runner.CasesDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("old_case", func(t *testing.T) {
		for _, p := range runner.RunCase(t, old[0], newDriver) {
			t.Error(p)
		}
	})
}

// TestBatchCasesSkipWithoutFeature proves a driver that does not list the feature batch skips a case that needs
// it instead of failing it, as the C# driver does until it has the batch ops.
func TestBatchCasesSkipWithoutFeature(t *testing.T) {
	cases, err := runner.Load(runner.CasesDir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(cases, func(c runner.Case) bool { return slices.Contains(c.Needs, "batch") })
	if i < 0 {
		t.Fatal("no shipped case needs batch")
	}
	var sub *testing.T
	t.Run("batch_case", func(t *testing.T) {
		sub = t
		problems := runner.RunCase(t, cases[i], func(t *testing.T) runner.Driver { return noFeatures{newRefDriver(t)} })
		t.Errorf("case %s ran instead of skipping: %v", cases[i].Name, problems)
	})
	if !sub.Skipped() {
		t.Fatalf("case %s was not skipped", cases[i].Name)
	}
}

// TestTracingCaseSkipsWithoutFeature proves a driver that does not list the feature tracing skips agent_trace
// instead of failing it on the unknown op trace, as the Python driver does until it has the tracing helpers.
func TestTracingCaseSkipsWithoutFeature(t *testing.T) {
	cases, err := runner.Load(runner.CasesDir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(cases, func(c runner.Case) bool { return c.Name == "agent_trace" })
	if i < 0 || !slices.Contains(cases[i].Needs, "tracing") {
		t.Fatal("no shipped case agent_trace that needs tracing")
	}
	var sub *testing.T
	t.Run("tracing_case", func(t *testing.T) {
		sub = t
		problems := runner.RunCase(t, cases[i], func(t *testing.T) runner.Driver { return noFeatures{newRefDriver(t)} })
		t.Errorf("case %s ran instead of skipping: %v", cases[i].Name, problems)
	})
	if !sub.Skipped() {
		t.Fatalf("case %s was not skipped", cases[i].Name)
	}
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
	problems := runner.RunCase(t, cases[0], func(t *testing.T) runner.Driver { return newRefDriver(t) })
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

// strayCalls is a driver that, once its resolve answer names fake-a's base URL, sends three chat requests with fake-a's
// key to the root of that URL's port: the requests another program's client makes after the system gave fake-a a port
// that program let go of, as a test job sharing the machine does.
type strayCalls struct {
	runner.Driver
	t    *testing.T
	sent bool
}

func (d *strayCalls) Send(m map[string]any) (map[string]any, error) {
	ans, err := d.Driver.Send(m)
	if d.sent || m["op"] != "resolve" || err != nil {
		return ans, err
	}
	d.sent = true
	resolved, _ := ans["resolved"].(map[string]any)
	vendors, _ := resolved["vendors"].(map[string]any)
	fakeA, _ := vendors["fake-a"].(map[string]any)
	base, _ := fakeA["base_url"].(string)
	u, perr := url.Parse(base)
	if perr != nil || u.Host == "" {
		d.t.Fatalf("the resolve answer names no base URL for fake-a: %v", ans)
	}
	for range 3 {
		req, _ := http.NewRequest("POST", "http://"+u.Host+"/v1/chat/completions",
			strings.NewReader(`{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer sk-fake-a")
		req.Header.Set("Content-Type", "application/json")
		resp, rerr := http.DefaultClient.Do(req)
		if rerr != nil {
			d.t.Fatalf("stray request: %v", rerr)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	return ans, err
}

// TestStrayRequestsDoNotCount proves expect_vendor counts only the case's own requests to fake-a: requests that reach
// fake-a's port from another program (here three, between the resolve and the call of no_fallback_on_bobr_error)
// neither count nor take a scripted reply. Before fake-a had a path of its own, they made "fake-a received 4 requests,
// want 1".
func TestStrayRequestsDoNotCount(t *testing.T) {
	cases, err := runner.Load(runner.CasesDir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(cases, func(c runner.Case) bool { return c.Name == "no_fallback_on_bobr_error" })
	if i < 0 {
		t.Fatal("no case no_fallback_on_bobr_error")
	}
	for _, p := range runner.RunCase(t, cases[i], func(t *testing.T) runner.Driver { return &strayCalls{Driver: newRefDriver(t), t: t} }) {
		t.Error(p)
	}
}
