// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doctest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// RunOptions says how to run a page.
type RunOptions struct {
	Dir      string            // the repo root: every block runs here
	Env      map[string]string // the environment the first block starts with
	Pin      map[string]string // set again before every block, in place of what an earlier block exported
	RunSetup bool              // run "sh test setup" blocks too (COMPOSE=1)
	Timeout  time.Duration     // per block; 0 means 2 minutes
}

// Failure is one failed block.
type Failure struct {
	Path    string
	Line    int
	Message string // "exit 1, want 0; stderr: ..." or "output line 3: want "...", got "...""
}

func (f Failure) Error() string { return fmt.Sprintf("%s:%d: %s", f.Path, f.Line, f.Message) }

// DefaultTimeout is how long one block may run when RunOptions.Timeout is 0.
const DefaultTimeout = 2 * time.Minute

// stderrLines is how many of a failed block's last stderr lines its failure shows.
const stderrLines = 20

// pythonCommand runs a python test block, which it reads on stdin.
const pythonCommand = "scripts/uv.sh run --project sdk/python python -"

// saveEnv is the EXIT trap of every sh block: it writes what the block exported (under set -a, every
// variable it assigned) to env.next, leaving out what bash sets itself, and keeps the block's exit code.
// A block that exits, or that set -e stops, still saves. Run moves env.next over the page's environment
// file after the block, so a block whose own trap on EXIT or exec replaced this one fails, instead of
// leaving the next block without what it exported.
const saveEnv = `__bobr_doctest_save() {
	__bobr_doctest_rc=$?
	set +a +e +u
	for __bobr_doctest_v in "${!BASH@}" SHLVL PWD OLDPWD _ __bobr_doctest_rc __bobr_doctest_v; do
		export -n "$__bobr_doctest_v" 2>/dev/null
	done
	export -p >%s
	exit "$__bobr_doctest_rc"
}
trap __bobr_doctest_save EXIT
`

// Run runs the page's blocks in order and stops at the first failure.
func Run(ctx context.Context, p *Page, o RunOptions) (blocks int, failed *Failure) {
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	tmp, err := os.MkdirTemp("", "bobr-doctest-")
	if err != nil {
		return 0, &Failure{Path: p.Path, Line: 1, Message: fmt.Sprintf("make a temporary folder: %v", err)}
	}
	defer os.RemoveAll(tmp)
	envFile := filepath.Join(tmp, "env.sh")
	if err := os.WriteFile(envFile, []byte(envScript(o.Env)), 0o600); err != nil {
		return 0, &Failure{Path: p.Path, Line: 1, Message: fmt.Sprintf("write the environment: %v", err)}
	}
	// A block may leave a process running in the background, such as a server the next block uses. Each
	// block runs in a process group of its own, and the groups still alive after their block are killed
	// when the page ends, whatever happened.
	var groups []int
	defer func() {
		for _, g := range groups {
			_ = syscall.Kill(-g, syscall.SIGKILL)
		}
	}()
	for i, b := range p.Blocks {
		if !b.Run || (b.Setup && !o.RunSetup) {
			continue
		}
		blocks++
		if err := appendFile(envFile, envScript(o.Pin)); err != nil {
			return blocks, &Failure{Path: p.Path, Line: b.Line, Message: fmt.Sprintf("write the environment: %v", err)}
		}
		msg, group := runBlock(ctx, b, o.Dir, tmp, envFile, i, timeout)
		if group != 0 {
			groups = append(groups, group)
		}
		if msg != "" {
			return blocks, &Failure{Path: p.Path, Line: b.Line, Message: msg}
		}
	}
	return blocks, nil
}

// appendFile adds s at the end of the file at path; an empty s leaves the file as it is.
func appendFile(path, s string) error {
	if s == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(s); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// runBlock runs one block and returns why it failed, or "", and the block's process group when a process
// of it still runs after the block, or 0.
func runBlock(ctx context.Context, b Block, dir, tmp, envFile string, i int, timeout time.Duration) (msg string, group int) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	next := filepath.Join(tmp, "env.next")
	var cmd *exec.Cmd
	switch b.Lang {
	case "sh":
		body := filepath.Join(tmp, fmt.Sprintf("block-%d-line-%d.sh", i, b.Line))
		script := filepath.Join(tmp, fmt.Sprintf("block-%d.bash", i))
		wrapper := fmt.Sprintf(saveEnv, quote(next)) + ". " + quote(envFile) + "\nset -a\n. " + quote(body) + "\n"
		if err := os.WriteFile(body, []byte(b.Body), 0o600); err != nil {
			return fmt.Sprintf("write the block: %v", err), 0
		}
		if err := os.WriteFile(script, []byte(wrapper), 0o600); err != nil {
			return fmt.Sprintf("write the block: %v", err), 0
		}
		cmd = exec.CommandContext(ctx, "bash", script)
	case "python":
		cmd = exec.CommandContext(ctx, "bash", "-c", `. "$1" && exec `+pythonCommand, "bash", envFile)
		cmd.Stdin = strings.NewReader(b.Body)
	default:
		return fmt.Sprintf("a %s block cannot run", b.Lang), 0
	}
	cmd.Dir = dir
	// The environment comes only from the file, so a variable a block unsets stays unset.
	cmd.Env = []string{}
	// A group of its own, so a timeout stops every process the block started, not only bash.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A child left running in the background that holds stdout never holds Run for longer than this.
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.Process != nil && syscall.Kill(-cmd.Process.Pid, 0) == nil {
		group = cmd.Process.Pid // bash led the group, and a process it started still runs
	}

	if ctx.Err() != nil {
		why := fmt.Sprintf("timed out after %s", timeout)
		if errors.Is(ctx.Err(), context.Canceled) {
			why = "canceled"
		}
		return fmt.Sprintf("%s; stderr:%s", why, tail(stderr.String(), stderrLines)), group
	}
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if code < 0 {
		return fmt.Sprintf("did not exit: %v; stderr:%s", err, tail(stderr.String(), stderrLines)), group
	}
	if code != b.Exit {
		return fmt.Sprintf("exit %d, want %d; stderr:%s", code, b.Exit, tail(stderr.String(), stderrLines)), group
	}
	if b.Lang == "sh" {
		if err := os.Rename(next, envFile); errors.Is(err, fs.ErrNotExist) {
			return "the block saved no environment for the next one: its own trap on EXIT, or an exec, " +
				"replaced the trap that saves it", group
		} else if err != nil {
			return fmt.Sprintf("save the environment: %v", err), group
		}
	}
	if b.Expected != nil {
		if ok, line, want, got := Match(*b.Expected, stdout.String()); !ok {
			return fmt.Sprintf("output line %d: want %q, got %q; stdout:%s", line, want, got, tail(stdout.String(), 40)), group
		}
	}
	return "", group
}

// Match reports whether got matches want by the rules of docs/README.md, and when not,
// the 1-based line of want that failed and the line of got found there ("" past the end).
func Match(want, got string) (ok bool, line int, wantLine, gotLine string) {
	w, g := outputLines(want), outputLines(got)
	failI, failJ := -1, -1
	tried := map[[2]int]bool{} // states already tried, all of them failed
	var match func(i, j int) bool
	match = func(i, j int) bool {
		if tried[[2]int{i, j}] {
			return false
		}
		tried[[2]int{i, j}] = true
		switch {
		case i == len(w) && j == len(g):
			return true
		case i < len(w) && w[i] == "...":
			for k := j; k <= len(g); k++ {
				if match(i+1, k) {
					return true
				}
			}
			return false
		case i < len(w) && j < len(g) && lineMatches(w[i], g[j]):
			return match(i+1, j+1)
		}
		if i > failI { // the failure deepest into want says the most
			failI, failJ = i, j
		}
		return false
	}
	if match(0, 0) {
		return true, 0, "", ""
	}
	if failI < len(w) {
		wantLine = w[failI]
	}
	if failJ < len(g) {
		gotLine = g[failJ]
	}
	return false, failI + 1, wantLine, gotLine
}

// outputLines splits output into lines without their trailing spaces, and drops the blank lines at the end.
func outputLines(s string) []string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// lineMatches reports whether got matches one line of want, where <any> matches any run of characters.
func lineMatches(want, got string) bool {
	if !strings.Contains(want, "<any>") {
		return want == got
	}
	parts := strings.Split(want, "<any>")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*") + "$").MatchString(got)
}

// envScript writes env as bash declarations, sorted. Names bash cannot hold are left out, and so are
// the variables bash sets itself.
func envScript(env map[string]string) string {
	names := make([]string, 0, len(env))
	for k := range env {
		if shellName.MatchString(k) && !bashOwn(k) {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, k := range names {
		fmt.Fprintf(&b, "declare -x %s=%s\n", k, quote(env[k]))
	}
	return b.String()
}

var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// bashOwn reports whether bash sets or guards the variable itself, so a page's environment leaves it out.
func bashOwn(k string) bool {
	switch k {
	case "SHLVL", "PWD", "OLDPWD", "_", "SHELLOPTS", "UID", "EUID", "PPID":
		return true
	}
	return strings.HasPrefix(k, "BASH")
}

// quote quotes s for bash in single quotes.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// tail is the last n lines of s, each on its own line after a newline, or " (empty)".
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if len(lines) == 1 && lines[0] == "" {
		return " (empty)"
	}
	return "\n" + strings.Join(lines, "\n")
}
