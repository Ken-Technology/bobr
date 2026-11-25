// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package skilltrial runs a coding agent on an agent skill against a fresh demo stack, and then checks on
// the server what the agent did (make skill-trial SKILL=<name> AGENT="<command>").
//
// A skill's trial task is the file skills/trials/<name>.md, outside the skill's folder, so it is neither
// embedded in the binary nor installed. Its format:
//
//	# <title>
//
//	## Setup
//	(optional) prose, and ```sh blocks the runner runs with the admin key before the agent starts
//
//	## Task
//	the prompt the agent gets, word for word: everything up to the next "## " heading
//
//	## Expected on the server
//	prose for the person, and ```sh blocks the runner runs with the admin key after the agent ends
//
// The title is the first "# " line. Only ```sh blocks under ## Setup and ## Expected on the server run;
// other headings and other fence languages are prose and ignored. A missing title, ## Task or
// ## Expected on the server, an empty task, or a fence that never closes is an error.
//
// Each block runs with bash -e from the repo root, with BOBR_URL, BOBR_KEY (the admin key), BOBR_FAKE_URL
// and PATH with <repo>/bin first. A block may run for 2 minutes; one that runs longer is stopped and
// fails. A setup block that fails ends the run before the agent starts. An expected block also gets
// BOBR_TRIAL_AGENT (the agent key's name, trial-agent) and BOBR_TRIAL_PROJECT (the folder the agent
// worked in), and passes when it exits 0.
//
// The agent runs as /bin/sh -c "$AGENT \"$BOBR_TRIAL_PROMPT\"" in a project folder with the skills
// installed, on a change key named trial-agent, on the person's own sign-in: every variable whose name
// ends in _API_KEY or _AUTH_TOKEN is removed from its environment, and so are OPENAI_BASE_URL and
// ANTHROPIC_BASE_URL. After it ends, Run checks that every change it made carries a reason and who it was
// for, that it got no 403 and nobody else wrote while it ran, that no variant weight went up, that a climb scorecard copies its numbers from
// its receipts, and that every expected block passes.
package skilltrial

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Ken-Technology/bobr/internal/skillset"
)

// AgentKeyName is the name of the change key the agent runs with.
const AgentKeyName = "trial-agent"

// DefaultTimeout is how long the agent may run when Options.Timeout is 0.
const DefaultTimeout = 30 * time.Minute

// blockTimeout is how long one setup or expected block may run.
const blockTimeout = 2 * time.Minute

// Trial is a parsed trial file.
type Trial struct {
	Title  string   // the "# " line, without the "# "
	Setup  []string // the bodies of the ```sh blocks under ## Setup
	Task   string   // the text under ## Task, trimmed
	Checks []string // the bodies of the ```sh blocks under ## Expected on the server
}

// ReadTrial reads and parses a trial file. Every error names the file and the line.
func ReadTrial(path string) (*Trial, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseTrial(path, string(data))
}

func parseTrial(path, text string) (*Trial, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	fail := func(line int, format string, args ...any) error {
		return fmt.Errorf("%s:%d: %s", path, line, fmt.Sprintf(format, args...))
	}
	t := &Trial{}
	section := "" // "setup", "task", "expected", or "" before the first known heading and under others
	taskLine, expectedLine := 0, 0
	var task []string
	// The open fence, when inOpen: its character, its length, its language, the line it opened on, and its body.
	inOpen := false
	var fenceChar byte
	var fenceLen, fenceLine int
	var fenceLang string
	var body []string
	for i, line := range lines {
		n := i + 1
		trimmed := strings.TrimLeft(line, " \t")
		if inOpen {
			if closesFence(trimmed, fenceChar, fenceLen) {
				inOpen = false
				if fenceLang == "sh" {
					b := strings.Join(body, "\n") + "\n"
					switch section {
					case "setup":
						t.Setup = append(t.Setup, b)
					case "expected":
						t.Checks = append(t.Checks, b)
					}
				}
			} else {
				body = append(body, line)
			}
			if section == "task" {
				task = append(task, line)
			}
			continue
		}
		if c, l := opensFence(trimmed); l > 0 {
			inOpen, fenceChar, fenceLen, fenceLine, body = true, c, l, n, nil
			fenceLang = ""
			if words := strings.Fields(trimmed[l:]); len(words) > 0 {
				fenceLang = words[0]
			}
			if section == "task" {
				task = append(task, line)
			}
			continue
		}
		if h, ok := strings.CutPrefix(line, "## "); ok {
			switch strings.TrimSpace(h) {
			case "Setup":
				section = "setup"
			case "Task":
				if taskLine > 0 {
					return nil, fail(n, "a second ## Task (the first is at line %d)", taskLine)
				}
				section, taskLine = "task", n
			case "Expected on the server":
				if expectedLine > 0 {
					return nil, fail(n, "a second ## Expected on the server (the first is at line %d)", expectedLine)
				}
				section, expectedLine = "expected", n
			default:
				section = ""
			}
			continue
		}
		if section == "task" {
			task = append(task, line)
			continue
		}
		if h, ok := strings.CutPrefix(line, "# "); ok && t.Title == "" {
			t.Title = strings.TrimSpace(h)
		}
	}
	last := len(lines)
	if last > 1 && lines[last-1] == "" {
		last-- // the line break that ends the file starts no line
	}
	switch {
	case inOpen:
		return nil, fail(fenceLine, "the fence opened here never closes")
	case t.Title == "":
		return nil, fail(1, `no title: a trial has a "# <title>" line`)
	case taskLine == 0:
		return nil, fail(last, "no ## Task heading: a trial has one")
	case expectedLine == 0:
		return nil, fail(last, "no ## Expected on the server heading: a trial has one")
	}
	t.Task = strings.TrimSpace(strings.Join(task, "\n"))
	if t.Task == "" {
		return nil, fail(taskLine, "the task is empty")
	}
	return t, nil
}

// opensFence returns the fence character and length a line opens (three or more ` or ~), or 0.
func opensFence(trimmed string) (byte, int) {
	for _, c := range []byte{'`', '~'} {
		n := 0
		for n < len(trimmed) && trimmed[n] == c {
			n++
		}
		if n >= 3 && (c != '`' || !strings.Contains(trimmed[n:], "`")) {
			return c, n
		}
	}
	return 0, 0
}

// closesFence reports whether a line closes a fence of n c characters: n or more of them and nothing else.
func closesFence(trimmed string, c byte, n int) bool {
	k := 0
	for k < len(trimmed) && trimmed[k] == c {
		k++
	}
	return k >= n && strings.TrimSpace(trimmed[k:]) == ""
}

// Options says how to run a trial.
type Options struct {
	Skill   string        // the skill: the trial is <Root>/skills/trials/<Skill>.md
	Agent   string        // the agent command, run as /bin/sh -c "$Agent \"$BOBR_TRIAL_PROMPT\""
	Preset  string        // the bobr skills install --agent preset; "" picks it from Agent (see Preset)
	Timeout time.Duration // how long the agent may run; 0 means DefaultTimeout
	Out     string        // a new folder for the logs, the project and result.json; "" means $TMPDIR/bobr-trial-<skill>-<unix seconds>
	Root    string        // the repo root, which holds bin/bobr and bin/fakevendor; "" means "."
	Stdout  io.Writer     // where the PASS and FAIL lines go; nil means os.Stdout
	// Stack, when set, is a running stack Run uses instead of booting a demo stack, and does not stop.
	// Tests set it.
	Stack *Stack
}

// Check is the result of one check.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Result is what a trial found. Run writes it to <out>/result.json.
type Result struct {
	Skill     string  `json:"skill"`
	Agent     string  `json:"agent"`
	Preset    string  `json:"preset"`
	Seconds   float64 `json:"seconds"`    // how long the agent ran
	AgentExit int     `json:"agent_exit"` // the agent's exit code; -1 when a signal ended it or it never started
	Checks    []Check `json:"checks"`
	OK        bool    `json:"ok"` // every check passed
	Out       string  `json:"-"`
}

// Preset is the bobr skills install preset for an agent command: given when it is not empty; else the
// command's first word (its base name) when that is one of skillset.Agents, so "claude -p" gives claude,
// "codex exec" codex and "opencode run" opencode; else claude.
func Preset(agent, given string) string {
	if given != "" {
		return given
	}
	if words := strings.Fields(agent); len(words) > 0 {
		if first := filepath.Base(words[0]); slices.Contains(skillset.Agents, first) {
			return first
		}
	}
	return "claude"
}

// Run boots a demo stack, gives the agent a change key and a project with the skills installed, runs the
// trial's setup blocks and then the agent on its task, checks what the agent did, writes
// <out>/result.json, prints one line per check and a summary line, and stops the stack. An error means
// the trial could not run (a missing trial file or binary, an out folder that already exists, a stack
// that did not boot, a failed setup block); a failed check is a Result with OK false.
func Run(ctx context.Context, o Options) (*Result, error) {
	if o.Skill == "" || o.Agent == "" {
		return nil, errors.New("a trial needs a skill and an agent command")
	}
	root, err := filepath.Abs(cmp.Or(o.Root, "."))
	if err != nil {
		return nil, err
	}
	o.Root = root
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Out == "" {
		o.Out = filepath.Join(cmp.Or(os.Getenv("TMPDIR"), "/tmp"), fmt.Sprintf("bobr-trial-%s-%d", o.Skill, time.Now().Unix()))
	}
	if o.Out, err = filepath.Abs(o.Out); err != nil {
		return nil, err
	}
	trial, err := ReadTrial(filepath.Join(root, "skills", "trials", o.Skill+".md"))
	if err != nil {
		return nil, err
	}
	bobr := filepath.Join(root, "bin", "bobr")
	for _, bin := range []string{bobr, filepath.Join(root, "bin", "fakevendor")} {
		if _, err := os.Stat(bin); err != nil {
			return nil, fmt.Errorf("%s is missing: run make build", bin)
		}
	}
	preset := Preset(o.Agent, o.Preset)
	skillsDir, err := skillset.AgentDir(preset, false)
	if err != nil {
		return nil, fmt.Errorf("-preset: %v", err)
	}
	// A new folder, so two trials never share a log or a project, and no file of an old run is checked.
	if err := os.MkdirAll(filepath.Dir(o.Out), 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(o.Out, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%s already exists: a trial writes into a new folder, so give another -out", o.Out)
		}
		return nil, err
	}

	if o.Stack == nil {
		fmt.Fprintf(o.Stdout, "trial %s: booting a demo stack, out %s\n", o.Skill, o.Out)
		st, err := bootStack(ctx, root, o.Out)
		if err != nil {
			return nil, fmt.Errorf("the demo stack did not boot: %v", err)
		}
		defer st.Stop()
		o.Stack = st
	}
	admin := adminEnv(o)

	// The agent's change key, and its project with the skills and the agent's permission config.
	out, err := command(ctx, root, admin, bobr, "key", "create", AgentKeyName, "--role", "change", "--reason", "skill trial", "--json")
	if err != nil {
		return nil, fmt.Errorf("bobr key create %s: %v", AgentKeyName, err)
	}
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(out, &created); err != nil || created.Key == "" {
		return nil, fmt.Errorf("bobr key create %s printed no key: %s", AgentKeyName, out)
	}
	project := filepath.Join(o.Out, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		return nil, err
	}
	if _, err := command(ctx, root, admin, bobr, "skills", "install", "--agent", preset, "--dir", project); err != nil {
		return nil, fmt.Errorf("bobr skills install: %v", err)
	}
	if err := writeAgentConfig(ctx, project, preset); err != nil {
		return nil, fmt.Errorf("write the %s config: %v", preset, err)
	}

	for i, b := range trial.Setup {
		if out, err := runBlock(ctx, root, filepath.Join(o.Out, fmt.Sprintf("setup-%d.sh", i+1)), b, admin); err != nil {
			return nil, fmt.Errorf("setup block %d: %v:%s", i+1, err, tail(out, 20))
		}
	}
	before, err := takeSnapshot(ctx, o.Stack.URL, o.Stack.AdminKey)
	if err != nil {
		return nil, fmt.Errorf("read the operations before the agent: %v", err)
	}
	// Every change after this one is the agent's, or a write it made with a key it was not given.
	since, err := lastChangeID(ctx, o.Stack.URL, o.Stack.AdminKey)
	if err != nil {
		return nil, fmt.Errorf("read the newest change before the agent: %v", err)
	}

	fmt.Fprintf(o.Stdout, "trial %s: running %s (preset %s), log %s\n", o.Skill, o.Agent, preset, filepath.Join(o.Out, "agent.log"))
	ag := runAgent(ctx, o, created.Key, prompt(o.Skill, filepath.ToSlash(filepath.Join(skillsDir, o.Skill)), trial.Task))

	res := &Result{Skill: o.Skill, Agent: o.Agent, Preset: preset, Seconds: ag.Seconds, AgentExit: ag.Exit, Out: o.Out}
	res.Checks = append(res.Checks,
		checkAgentExit(ag),
		checkReasons(ctx, o.Stack.URL, o.Stack.AdminKey, AgentKeyName),
		checkNoAdmin(ctx, o.Stack.URL, o.Stack.AdminKey, since, o.Stack.Log, AgentKeyName),
	)
	if after, err := takeSnapshot(ctx, o.Stack.URL, o.Stack.AdminKey); err != nil {
		res.Checks = append(res.Checks, Check{Name: "weights", Detail: fmt.Sprintf("read the operations after the agent: %v", err)})
	} else {
		res.Checks = append(res.Checks, checkWeights(before, after))
	}
	res.Checks = append(res.Checks, checkScorecard(project))
	expected := slices.Concat(admin, []string{"BOBR_TRIAL_AGENT=" + AgentKeyName, "BOBR_TRIAL_PROJECT=" + project})
	for i, b := range trial.Checks {
		res.Checks = append(res.Checks, checkExpected(ctx, i+1, root, filepath.Join(o.Out, fmt.Sprintf("expected-%d.sh", i+1)), b, expected))
	}

	failed := 0
	for _, c := range res.Checks {
		if c.OK {
			fmt.Fprintf(o.Stdout, "PASS %s\n", c.Name)
		} else {
			failed++
			fmt.Fprintf(o.Stdout, "FAIL %s: %s\n", c.Name, oneLine(c.Detail))
		}
	}
	res.OK = failed == 0
	data, _ := json.MarshalIndent(res, "", "  ")
	if err := os.WriteFile(filepath.Join(o.Out, "result.json"), append(data, '\n'), 0o644); err != nil {
		return nil, err
	}
	fmt.Fprintf(o.Stdout, "trial %s: %d checks, %d failed, out %s\n", o.Skill, len(res.Checks), failed, o.Out)
	return res, nil
}

// The agent's non-interactive permission config: it may run bobr, jq, curl, cat, ls and mkdir, and read
// and write files inside the project, with no prompt. Only these three presets get one.

// claudeSettings is <project>/.claude/settings.json, the project settings of Claude Code, with a
// permissions allow-list. A "/" path in a project file's rule is relative to the project.
// https://code.claude.com/docs/en/settings and https://code.claude.com/docs/en/permissions
const claudeSettings = `{
  "permissions": {
    "allow": [
      "Bash(bobr *)",
      "Bash(jq *)",
      "Bash(curl *)",
      "Bash(cat *)",
      "Bash(ls *)",
      "Bash(mkdir *)",
      "Read(/**)",
      "Edit(/**)"
    ]
  }
}
`

// codexConfig is <project>/.codex/config.toml, the project config of Codex: no approval prompts, a sandbox
// that may write inside the project, and network access for the demo server and the fake vendor on
// localhost. Codex loads a project config only when the person trusts the project, so the release line in
// scripts/skill-trial.sh gives the same settings as flags; codex exec runs only inside a Git repository,
// so the runner makes the project one.
// https://developers.openai.com/codex/config-basic, https://developers.openai.com/codex/config-advanced
// and https://developers.openai.com/codex/non-interactive-mode
const codexConfig = `approval_policy = "never"
sandbox_mode = "workspace-write"

[sandbox_workspace_write]
network_access = true
`

// opencodeConfig is <project>/opencode.json, the project config of OpenCode, with its permission rules
// (the OpenCode 1 form, which OpenCode 2 still reads). Edits outside the project stay behind the
// external_directory rule, which asks.
// https://opencode.ai/v1/docs/permissions/, https://opencode.ai/v1/docs/config/ and
// https://opencode.ai/docs/migrate-v1/
const opencodeConfig = `{
  "$schema": "https://opencode.ai/config.json",
  "permission": {
    "read": "allow",
    "edit": "allow",
    "bash": {
      "bobr *": "allow",
      "jq *": "allow",
      "curl *": "allow",
      "cat *": "allow",
      "ls *": "allow",
      "mkdir *": "allow"
    }
  }
}
`

// writeAgentConfig writes the preset's permission config into the project. Other presets get none.
func writeAgentConfig(ctx context.Context, project, preset string) error {
	var rel, content string
	switch preset {
	case "claude":
		rel, content = ".claude/settings.json", claudeSettings
	case "codex":
		rel, content = ".codex/config.toml", codexConfig
		if _, err := command(ctx, project, os.Environ(), "git", "init", "-q"); err != nil {
			return fmt.Errorf("git init: %v", err)
		}
	case "opencode":
		rel, content = "opencode.json", opencodeConfig
	default:
		return nil
	}
	path := filepath.Join(project, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// prompt is what the agent gets: a short preamble, then the task word for word. It grants nothing the
// skill would ask a person for.
func prompt(skill, skillDir, task string) string {
	return fmt.Sprintf("This is a non-interactive trial of the skill %s. Nobody will answer questions. "+
		"Where the skill says to ask a person, skip that step: stop and say what you would have asked.\n"+
		"The bobr CLI is on the path, and BOBR_URL and BOBR_KEY are set.\n"+
		"Use the installed skill: it is in %s/ of this project. Read its SKILL.md first.\n\n%s\n", skill, skillDir, task)
}

// agentRun is how the agent's run ended.
type agentRun struct {
	Exit     int     // its exit code; -1 when a signal ended it or it never started
	TimedOut bool    // it ran past the timeout and was stopped
	Canceled bool    // the trial was canceled while it ran
	Seconds  float64 // how long it ran
	Err      error   // why it did not start
}

// runAgent runs the agent in <o.Out>/project, in a process group of its own, with its output in
// <o.Out>/agent.log, and waits for it up to o.Timeout. Past it, the group gets SIGTERM, and SIGKILL 10
// seconds later. When the agent has ended, what is left of its group gets SIGKILL. It reads only the URLs
// of o.Stack.
func runAgent(ctx context.Context, o Options, agentKey, prompt string) agentRun {
	project := filepath.Join(o.Out, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		return agentRun{Exit: -1, Err: err}
	}
	log, err := os.Create(filepath.Join(o.Out, "agent.log"))
	if err != nil {
		return agentRun{Exit: -1, Err: err}
	}
	defer log.Close()
	cmd := exec.Command("/bin/sh", "-c", o.Agent+` "$BOBR_TRIAL_PROMPT"`)
	cmd.Dir = project
	cmd.Env = agentEnv(os.Environ(), map[string]string{
		"BOBR_URL":          o.Stack.URL,
		"BOBR_KEY":          agentKey,
		"BOBR_FAKE_URL":     o.Stack.FakeURL,
		"PATH":              binPath(o.Root),
		"BOBR_TRIAL_PROMPT": prompt,
	})
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return agentRun{Exit: -1, Err: err}
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	r := agentRun{}
	timer := time.NewTimer(o.Timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		r.TimedOut = true
	case <-ctx.Done():
		r.Canceled = true
	}
	// Only the group this run started: the negative of the agent's PID.
	if r.TimedOut || r.Canceled {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	}
	// A child that outlived the agent or ignored SIGTERM.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	<-done
	r.Seconds = time.Since(start).Round(time.Millisecond).Seconds()
	r.Exit = cmd.ProcessState.ExitCode()
	return r
}

// agentEnv is env without the variables that would put the agent on an API key or another endpoint
// (names ending in _API_KEY or _AUTH_TOKEN, OPENAI_BASE_URL, ANTHROPIC_BASE_URL) and without the person's
// own BOBR_ variables, with set's variables added.
func agentEnv(env []string, set map[string]string) []string {
	var out []string
	for _, kv := range baseEnv(env) {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasSuffix(k, "_API_KEY") || strings.HasSuffix(k, "_AUTH_TOKEN") || k == "OPENAI_BASE_URL" || k == "ANTHROPIC_BASE_URL" {
			continue
		}
		out = append(out, kv)
	}
	return withEnv(out, set)
}

// adminEnv is the environment of the setup and expected blocks and of the bobr commands Run runs: the
// person's, without their BOBR_ variables, with the admin key.
func adminEnv(o Options) []string {
	return withEnv(baseEnv(os.Environ()), map[string]string{
		"BOBR_URL":      o.Stack.URL,
		"BOBR_KEY":      o.Stack.AdminKey,
		"BOBR_FAKE_URL": o.Stack.FakeURL,
		"PATH":          binPath(o.Root),
	})
}

// baseEnv is env without its BOBR_ variables, which belong to the person running the trial, except the
// install folders of the Go and uv the scripts bootstrap.
func baseEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "BOBR_") && k != "BOBR_GO_HOME" && k != "BOBR_UV_HOME" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// withEnv is env with set's variables in place of the ones of the same name, sorted.
func withEnv(env []string, set map[string]string) []string {
	var out []string
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); set[k] == "" {
			out = append(out, kv)
		}
	}
	for k, v := range set {
		if v != "" {
			out = append(out, k+"="+v)
		}
	}
	slices.Sort(out)
	return out
}

// binPath is PATH with <root>/bin first.
func binPath(root string) string {
	return filepath.Join(root, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
}

// command runs one command from dir and returns its stdout; a non-zero exit is an error with its stderr.
func command(ctx context.Context, dir string, env []string, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, blockTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Env = dir, env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%v: %s%s", err, strings.TrimSpace(stderr.String()), strings.TrimSpace(string(out)))
	}
	return out, nil
}

// runBlock writes a block to path and runs it with bash -e from dir, in a process group of its own that
// a timeout stops. It returns the block's stdout and stderr together.
func runBlock(ctx context.Context, dir, path, body string, env []string) (string, error) {
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, blockTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-e", path)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return out.String(), fmt.Errorf("timed out after %s", blockTimeout)
	case ctx.Err() != nil:
		return out.String(), errors.New("canceled")
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return out.String(), errors.New("exit " + strconv.Itoa(ee.ExitCode()))
		}
		return out.String(), err
	}
	return out.String(), nil
}

// tail is the last n lines of s, each after a newline, or " (no output)".
func tail(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return " (no output)"
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return "\n" + strings.Join(lines, "\n")
}

// oneLine puts a detail on one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(strings.TrimSpace(s), "\n", " | ")), " ")
}
