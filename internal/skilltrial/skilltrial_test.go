// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skilltrial

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeTrial(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.md")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadTrial(t *testing.T) {
	tr, err := ReadTrial(writeTrial(t, "# Trial: do a thing\n\nSome prose.\n\n## Setup\n\nMake an operation first.\n\n"+
		"```sh\nbobr op show support.triage --json\n```\n\n```text\nnot run\n```\n\n"+
		"## Task\n\nDo the thing for OPS-1.\n\n```sh\nbobr whoami --json\n```\n\nThen report.\n\n"+
		"## Expected on the server\n\nProse.\n\n```sh\ntrue\n```\n\n### More\n\n```python\nprint(1)\n```\n\n```sh\necho one\necho two\n```\n\n"+
		"## Notes\n\n```sh\nignored\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	if tr.Title != "Trial: do a thing" {
		t.Errorf("title %q", tr.Title)
	}
	if !slices.Equal(tr.Setup, []string{"bobr op show support.triage --json\n"}) {
		t.Errorf("setup %q", tr.Setup)
	}
	if want := "Do the thing for OPS-1.\n\n```sh\nbobr whoami --json\n```\n\nThen report."; tr.Task != want {
		t.Errorf("task %q, want %q", tr.Task, want)
	}
	if !slices.Equal(tr.Checks, []string{"true\n", "echo one\necho two\n"}) {
		t.Errorf("checks %q", tr.Checks)
	}

	tr, err = ReadTrial(writeTrial(t, "# T\n\n## Task\n\nGo.\n\n## Expected on the server\n\n```sh\ntrue\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Setup) != 0 || tr.Task != "Go." || len(tr.Checks) != 1 {
		t.Errorf("got %+v", tr)
	}
}

func TestReadTrialErrors(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"no title", "Prose.\n\n## Task\n\nGo.\n\n## Expected on the server\n", ":1: no title"},
		{"no task", "# T\n\n## Expected on the server\n\n```sh\ntrue\n```\n", ":7: no ## Task"},
		{"no expected", "# T\n\n## Task\n\nGo.\n", ":5: no ## Expected on the server"},
		{"empty task", "# T\n\n## Task\n\n\n## Expected on the server\n", ":3: the task is empty"},
		{"unclosed fence", "# T\n\n## Task\n\nGo.\n\n## Expected on the server\n\n```sh\ntrue\n", ":9: the fence opened here never closes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTrial(t, tc.text)
			_, err := ReadTrial(path)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), path+tc.want) {
				t.Errorf("error %q, want it to hold %q", err, path+tc.want)
			}
		})
	}
}

func TestReadTrialRealFile(t *testing.T) {
	tr, err := ReadTrial("../../skills/trials/bobr.md")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Task == "" || len(tr.Checks) < 2 {
		t.Errorf("task %q, %d checks; want a task and at least 2 checks", tr.Task, len(tr.Checks))
	}
}

func TestPresetFromAgent(t *testing.T) {
	for _, tc := range []struct{ agent, given, want string }{
		{"claude -p", "", "claude"},
		{"codex exec", "", "codex"},
		{"opencode run", "", "opencode"},
		{"/usr/local/bin/codex exec --skip-git-repo-check", "", "codex"},
		{"sh fake-agent.sh", "", "claude"},
		{"", "", "claude"},
		{"claude -p", "gemini", "gemini"},
		{"codex exec", "opencode", "opencode"},
		{"sh fake-agent.sh", "cursor", "cursor"},
	} {
		if got := Preset(tc.agent, tc.given); got != tc.want {
			t.Errorf("Preset(%q, %q) = %q, want %q", tc.agent, tc.given, got, tc.want)
		}
	}
}

func TestWriteAgentConfig(t *testing.T) {
	for preset, file := range map[string]string{"claude": ".claude/settings.json", "codex": ".codex/config.toml", "opencode": "opencode.json"} {
		project := t.TempDir()
		if err := writeAgentConfig(context.Background(), project, preset); err != nil {
			t.Fatalf("%s: %v", preset, err)
		}
		data := readFile(t, filepath.Join(project, filepath.FromSlash(file)))
		if strings.HasSuffix(file, ".json") && !json.Valid([]byte(data)) {
			t.Errorf("%s: %s is not JSON", preset, file)
		}
		if !strings.Contains(data, "bobr *") && !strings.Contains(data, "network_access = true") {
			t.Errorf("%s: %s allows neither bobr nor the network:\n%s", preset, file, data)
		}
	}
	project := t.TempDir()
	if err := writeAgentConfig(context.Background(), project, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); err != nil {
		t.Errorf("codex: the project is not a Git repository: %v", err)
	}
	project = t.TempDir()
	if err := writeAgentConfig(context.Background(), project, "cursor"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(project); len(entries) != 0 {
		t.Errorf("cursor got a config: %v", entries)
	}
}

func TestRunAgentEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	t.Setenv("OPENAI_API_KEY", "sk-test")
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:9/v1")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "token")
	t.Setenv("BOBR_KEY", "the person's own key")
	root := t.TempDir()
	o := Options{
		Agent:   `sh -c 'env > env.txt; printf "%s" "$BOBR_TRIAL_PROMPT" > prompt.txt'`,
		Timeout: time.Minute,
		Out:     t.TempDir(),
		Root:    root,
		Stack:   &Stack{URL: "http://127.0.0.1:1", FakeURL: "http://127.0.0.1:2"},
	}
	r := runAgent(context.Background(), o, "bobr_agent_key", prompt("bobr", ".claude/skills/bobr", "Switch it for OPS-17."))
	if c := checkAgentExit(r); !c.OK {
		t.Fatalf("agent-exit: %s; log: %s", c.Detail, readFile(t, filepath.Join(o.Out, "agent.log")))
	}
	env := readFile(t, filepath.Join(o.Out, "project", "env.txt"))
	vars := map[string]string{}
	for _, line := range strings.Split(env, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			vars[k] = v
		}
	}
	for k, want := range map[string]string{
		"BOBR_KEY": "bobr_agent_key", "BOBR_URL": "http://127.0.0.1:1", "BOBR_FAKE_URL": "http://127.0.0.1:2",
	} {
		if vars[k] != want {
			t.Errorf("%s=%q, want %q", k, vars[k], want)
		}
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENAI_BASE_URL", "ANTHROPIC_AUTH_TOKEN"} {
		if _, ok := vars[k]; ok {
			t.Errorf("the agent got %s", k)
		}
	}
	if want := filepath.Join(root, "bin") + string(os.PathListSeparator); !strings.HasPrefix(vars["PATH"], want) {
		t.Errorf("PATH=%q, want it to start with %q", vars["PATH"], want)
	}
	p := readFile(t, filepath.Join(o.Out, "project", "prompt.txt"))
	for _, want := range []string{"non-interactive trial of the skill bobr", "Where the skill says to ask a person, skip that step",
		"BOBR_URL and BOBR_KEY are set", ".claude/skills/bobr/", "Switch it for OPS-17."} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt has no %q:\n%s", want, p)
		}
	}
}

func TestRunAgentTimeout(t *testing.T) {
	o := Options{
		Agent:   "sh -c 'sleep 60'",
		Timeout: time.Second,
		Out:     t.TempDir(),
		Root:    t.TempDir(),
		Stack:   &Stack{URL: "http://127.0.0.1:1"},
	}
	start := time.Now()
	r := runAgent(context.Background(), o, "k", "go")
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("the agent ended after %s, want within 15 seconds", d)
	}
	c := checkAgentExit(r)
	if c.OK || !strings.Contains(c.Detail, "timeout") {
		t.Errorf("agent-exit %+v, want a failure that says timeout", c)
	}
}

func TestRunAgentKillsLeftovers(t *testing.T) {
	o := Options{
		Agent:   `sh -c 'sleep 60 & echo $! > child.pid'`,
		Timeout: time.Minute,
		Out:     t.TempDir(),
		Root:    t.TempDir(),
		Stack:   &Stack{URL: "http://127.0.0.1:1"},
	}
	if c := checkAgentExit(runAgent(context.Background(), o, "k", "go")); !c.OK {
		t.Fatalf("agent-exit: %+v", c)
	}
	pid := strings.TrimSpace(readFile(t, filepath.Join(o.Out, "project", "child.pid")))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		stat, err := os.ReadFile("/proc/" + pid + "/stat")
		// Gone, or a zombie its new parent has not reaped yet.
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent's child %s still runs after the agent ended", pid)
		}
	}
}

func TestRunOutExists(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"skills/trials/demo.md", "bin/bobr", "bin/fakevendor"} {
		path := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# T\n\n## Task\n\nGo.\n\n## Expected on the server\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := t.TempDir()
	_, err := Run(context.Background(), Options{
		Skill: "demo", Agent: "true", Root: root, Out: out, Stdout: io.Discard,
		Stack: &Stack{URL: "http://127.0.0.1:1"},
	})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("an out folder that exists: %v, want an error saying so", err)
	}
}

func TestTrialEndToEnd(t *testing.T) {
	for _, bin := range []string{"../../bin/bobr", "../../bin/fakevendor"} {
		if _, err := os.Stat(bin); err != nil {
			t.Skipf("%s is missing (make build)", bin)
		}
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the bobr trial's checks need jq")
	}
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	run := func(agent string) (*Result, string) {
		t.Helper()
		var out bytes.Buffer
		res, err := Run(context.Background(), Options{
			Skill: "bobr", Agent: "sh " + filepath.Join(dir, agent), Root: "../..", Out: filepath.Join(t.TempDir(), "out"), Timeout: 2 * time.Minute, Stdout: &out,
		})
		if err != nil {
			t.Fatalf("%s: %v\n%s", agent, err, out.String())
		}
		if _, err := os.Stat(filepath.Join(res.Out, "result.json")); err != nil {
			t.Errorf("%s: no result.json: %v", agent, err)
		}
		return res, out.String()
	}

	res, out := run("fake-agent.sh")
	if !res.OK {
		t.Errorf("fake-agent.sh failed a check:\n%s", out)
	}
	if !strings.Contains(out, "trial bobr: ") || !strings.Contains(out, " checks, 0 failed, out ") {
		t.Errorf("no summary line:\n%s", out)
	}

	res, out = run("fake-agent-bad.sh")
	if res.OK {
		t.Errorf("fake-agent-bad.sh passed every check:\n%s", out)
	}
	failed := map[string]bool{}
	for _, c := range res.Checks {
		failed[c.Name] = !c.OK
	}
	// bobr refuses the switch with no --on-behalf-of, so it leaves no change for the reasons check to flag, and
	// the agent made fewer changes than the trial expects.
	for _, name := range []string{"expected-1", "no-admin"} {
		if !failed[name] {
			t.Errorf("fake-agent-bad.sh passed %s:\n%s", name, out)
		}
	}
	for _, name := range []string{"agent-exit", "reasons", "weights", "scorecard"} {
		if failed[name] {
			t.Errorf("fake-agent-bad.sh failed %s:\n%s", name, out)
		}
	}
}

// The bobr-evals trial passes a scripted agent that follows skills/bobr-evals/SKILL.md and writes its report
// as the skill's step 8 says, so the skill and its trial's checks agree.
func TestTrialEndToEndEvals(t *testing.T) {
	for _, bin := range []string{"../../bin/bobr", "../../bin/fakevendor"} {
		if _, err := os.Stat(bin); err != nil {
			t.Skipf("%s is missing (make build)", bin)
		}
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the bobr-evals trial's checks need jq")
	}
	agent, err := filepath.Abs("testdata/fake-agent-evals.sh")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), Options{
		Skill: "bobr-evals", Agent: "sh " + agent, Root: "../..", Out: filepath.Join(t.TempDir(), "out"), Timeout: 3 * time.Minute, Stdout: &out,
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !res.OK {
		log, _ := os.ReadFile(filepath.Join(res.Out, "agent.log"))
		t.Errorf("fake-agent-evals.sh failed a check:\n%s\nagent.log:\n%s", out.String(), log)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
