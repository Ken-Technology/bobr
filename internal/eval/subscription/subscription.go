// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package subscription runs a command-line AI tool the person is signed in to (claude, codex or opencode)
// as an eval candidate, on the machine where bobr eval run runs. Each call starts the tool with the prompt
// on standard input, in a new empty working folder, with an environment that holds none of the variables
// that would give it an API key, and within bounds: a few calls at a time, a time limit, an output limit
// and a few attempts. Before any call a runner proves that the tool runs on a subscription and not on an
// API key; a missing or failed proof is ErrProof, which is never retried.
//
// Only the CLI imports this package (internal/cli and internal/eval/client): the server never starts a
// runner, and a test keeps the package out of the server's import graph.
package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The runner names.
const (
	Claude   = "claude"
	Codex    = "codex"
	OpenCode = "opencode"
)

// ErrProof wraps every failed or missing proof of a subscription. A run that sees it stops and never retries.
var ErrProof = errors.New("runner proof failed")

// ErrNotInstalled wraps the error New answers when the runner's binary cannot be found.
var ErrNotInstalled = errors.New("runner not installed")

// Prompt is one call to a runner. Model is the alias asked for ("haiku"; "provider/model" for opencode).
type Prompt struct{ Model, System, User string }

// Answer is what a runner answered for one call.
type Answer struct {
	Text        string
	VendorModel string     // the model id the tool reported; "" when none
	Usage       core.Usage // tokens as reported
	LatencyMS   int64
}

// Proof is what Check found.
type Proof struct {
	Runner, Version string
	Tested          bool // Version is in testedVersions
	Subscription    bool
	Detail          string // what was checked, such as `apiKeySource "none"`; never a secret
}

// testedVersions are the versions, as Proof.Version reads them, whose flags and output formats this
// package was checked against. Another version may work; bobr runner check marks it untested.
var testedVersions = map[string][]string{
	Claude:   {"2.1.332"},
	Codex:    {"0.171.0"},
	OpenCode: {"1.19.6"},
}

// The bounds, per Runner value.
const (
	maxAtOnce   = 3               // calls at a time
	callTimeout = 5 * time.Minute // per process; it is killed after that
	maxOutput   = 1 << 20         // bytes of output; more is an error
	attempts    = 3               // per call, on any error but a proof error
	retryWait   = 5 * time.Second // between two attempts
	waitDelay   = 2 * time.Second // after a kill, how long to wait for the output pipe to close
)

// tool is what each runner implements: its command line, its standard input, the variables removed from
// its environment, its proof and how its output reads.
type tool interface {
	args(p Prompt, systemFile string) []string // the command line after the binary
	stdin(p Prompt) string
	strip(name string) bool                                          // a variable removed from the child's environment
	proof(ctx context.Context, r *Runner) (detail string, err error) // before any call
	parse(stdout []byte) (Answer, error)                             // a per-call proof failure answers ErrProof
}

// watcher is a tool that reads each line of a call's output as it comes. An error stops the process at
// once and is the call's answer: claude stops on an init event that shows an API key.
type watcher interface {
	watch(line []byte) error
}

// callProver is a tool that proves something about each prompt before its call starts: codex proves its
// sign-in before a Runner's first call, opencode the sign-in of the prompt's provider.
type callProver interface {
	proveCall(ctx context.Context, r *Runner, p Prompt) error
}

// systemFiler is a tool that reads the system text from a file (claude). The others take it on standard
// input, so no file is written for them.
type systemFiler interface {
	systemFromFile()
}

// envAdder is a tool that adds variables to the child's environment after the filter: opencode's config.
type envAdder interface {
	addEnv() []string
}

// Runner runs one tool. It is safe for concurrent use and holds the bounds.
type Runner struct {
	name    string
	bin     string
	tool    tool
	environ func() []string // the environment the child's is filtered from
	slots   chan struct{}   // one per call running
	timeout time.Duration
	wait    time.Duration
}

// Names answers the runner names in order: claude, codex, opencode.
func Names() []string { return []string{Claude, Codex, OpenCode} }

// New answers the runner of that name; its binary is BOBR_RUNNER_<NAME>_BIN from getenv, else found on PATH.
func New(name string, getenv func(string) string) (*Runner, error) {
	var t tool
	switch name {
	case Claude:
		t = claude{}
	case Codex:
		t = &codex{}
	case OpenCode:
		t = &opencode{proven: map[string]bool{}}
	default:
		return nil, fmt.Errorf("unknown runner %q; want claude, codex or opencode", name)
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	envName := "BOBR_RUNNER_" + strings.ToUpper(name) + "_BIN"
	set := getenv(envName)
	bin := set
	if bin == "" {
		bin = name
	}
	// LookPath takes a path as it is and looks a bare name up on PATH, so BOBR_RUNNER_<NAME>_BIN may be either.
	found, err := exec.LookPath(bin)
	if err != nil {
		if set == "" {
			return nil, notInstalled(fmt.Sprintf("%s is not installed: no %s on PATH, and %s is not set", name, name, envName))
		}
		return nil, notInstalled(fmt.Sprintf("%s is not installed: %s (%s) is not an executable file on PATH or at that path", name, bin, envName))
	}
	abs, err := filepath.Abs(found) // the child runs in another folder, so a relative path would not resolve
	if err != nil {
		return nil, notInstalled(fmt.Sprintf("%s is not installed: %s: %v", name, envName, err))
	}
	return &Runner{name: name, bin: abs, tool: t, environ: os.Environ, slots: make(chan struct{}, maxAtOnce),
		timeout: callTimeout, wait: retryWait}, nil
}

// Name answers the runner's name.
func (r *Runner) Name() string { return r.name }

// Check reads the version and proves the subscription; a failed proof answers Proof and an error wrapping ErrProof.
func (r *Runner) Check(ctx context.Context) (Proof, error) {
	p := Proof{Runner: r.name}
	out, err := r.exec(ctx, []string{"--version"}, "", false, nil)
	if err != nil {
		return p, fmt.Errorf("%s --version: %w", r.name, err)
	}
	p.Version = versionOf(out)
	if p.Version == "" {
		return p, fmt.Errorf("%s --version printed nothing", r.name)
	}
	p.Tested = slices.Contains(testedVersions[r.name], p.Version)
	p.Detail, err = r.tool.proof(ctx, r)
	if err != nil {
		return p, err
	}
	p.Subscription = true
	return p, nil
}

// versionOf answers the first line of --version's output, without the tool's name around the number:
// "2.1.332 (Claude Code)" and "codex-cli 0.171.0" read as their numbers.
func versionOf(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	line = strings.TrimSpace(line)
	line = strings.TrimSuffix(line, " (Claude Code)")
	return strings.TrimPrefix(line, "codex-cli ")
}

// Run makes one call within the bounds.
func (r *Runner) Run(ctx context.Context, p Prompt) (Answer, error) {
	if p.Model == "" {
		return Answer{}, fmt.Errorf("%s: no model", r.name)
	}
	if cp, ok := r.tool.(callProver); ok {
		if err := cp.proveCall(ctx, r, p); err != nil {
			return Answer{}, err
		}
	}
	var last error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			t := time.NewTimer(r.wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return Answer{}, ctx.Err()
			case <-t.C:
			}
		}
		a, err := r.once(ctx, p)
		if err == nil {
			return a, nil
		}
		if errors.Is(err, ErrProof) || ctx.Err() != nil {
			return Answer{}, err
		}
		last = err
	}
	return Answer{}, fmt.Errorf("%s: %d attempts failed; the last: %w", r.name, attempts, last)
}

// once is one attempt: it waits for a slot, writes the system text to a file in a folder of its own when
// the tool reads it from one, starts the tool and reads its answer.
func (r *Runner) once(ctx context.Context, p Prompt) (Answer, error) {
	select {
	case r.slots <- struct{}{}:
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
	defer func() { <-r.slots }()
	systemFile := ""
	if _, ok := r.tool.(systemFiler); ok {
		dir, err := os.MkdirTemp("", "bobr-runner-system-*")
		if err != nil {
			return Answer{}, fmt.Errorf("%s: %w", r.name, err)
		}
		defer os.RemoveAll(dir)
		systemFile = filepath.Join(dir, "system.txt")
		if err := os.WriteFile(systemFile, []byte(p.System), 0o600); err != nil {
			return Answer{}, fmt.Errorf("%s: %w", r.name, err)
		}
	}
	var watch func([]byte) error
	if w, ok := r.tool.(watcher); ok {
		watch = w.watch
	}
	start := time.Now()
	out, err := r.exec(ctx, r.tool.args(p, systemFile), r.tool.stdin(p), false, watch)
	if err != nil {
		return Answer{}, err
	}
	a, err := r.tool.parse(out)
	if err != nil {
		return Answer{}, err
	}
	a.LatencyMS = time.Since(start).Milliseconds()
	return a, nil
}

// errStop, from a watch function, stops the process and answers the output read so far.
var errStop = errors.New("stop")

// exec starts the binary once, with args and stdin, in a new empty working folder that is removed after,
// with the tool's environment, and answers its standard output (and standard error too when both). It
// holds the bounds: the process is killed after the timeout, and more than maxOutput bytes is an error.
// watch, when not nil, sees each line as it arrives: errStop stops the process and answers the output so
// far, any other error stops it and is answered. A process that exits non-zero answers its output and an
// error. An error never holds the tool's output, which may hold eval text.
func (r *Runner) exec(ctx context.Context, args []string, stdin string, both bool, watch func([]byte) error) ([]byte, error) {
	dir, err := os.MkdirTemp("", "bobr-runner-*")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.name, err)
	}
	defer os.RemoveAll(dir)
	callCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	// CommandContext kills only the process started here, when callCtx ends; WaitDelay bounds the wait
	// for the output pipe after that, in case the process left a child holding it.
	cmd := exec.CommandContext(callCtx, r.bin, args...)
	cmd.Dir = dir
	cmd.Env = r.env(dir)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = waitDelay
	c := &capture{max: maxOutput, watch: watch, stop: cancel}
	cmd.Stdout = c
	if both {
		cmd.Stderr = c
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: cannot start %s: %w", r.name, filepath.Base(r.bin), err)
	}
	waitErr := cmd.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.buf.Bytes()
	switch {
	case c.err != nil:
		return out, c.err
	case c.stopped:
		return out, nil
	case c.tooBig:
		return nil, fmt.Errorf("%s: the output passed the 1 MiB limit; the process was stopped", r.name)
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s: %w", r.name, ctx.Err())
	case errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s: timed out after %s; the process was stopped", r.name, r.timeout)
	case waitErr != nil:
		var exit *exec.ExitError
		if errors.As(waitErr, &exit) {
			return out, fmt.Errorf("%s: exited with status %d", r.name, exit.ExitCode())
		}
		return out, fmt.Errorf("%s: %w", r.name, waitErr)
	}
	return out, nil
}

// env answers the child's environment: the process's own without bobr's own settings (BOBR_*, the CLI's
// key among them, which no tool needs) and the variables the tool strips, then the variables the tool
// adds, and PWD set to the working folder (opencode reads its folder from PWD).
func (r *Runner) env(dir string) []string {
	var out []string
	for _, kv := range r.environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "PWD" || strings.HasPrefix(k, "BOBR_") || r.tool.strip(k) {
			continue
		}
		out = append(out, kv)
	}
	if a, ok := r.tool.(envAdder); ok {
		out = append(out, a.addEnv()...)
	}
	return append(out, "PWD="+dir)
}

// capture is a child's output: it keeps at most max bytes, hands each line to watch, and stops the
// process through stop when the output is too big or watch says so.
type capture struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	max     int
	next    int // where the first line watch has not seen starts
	watch   func([]byte) error
	stop    func()
	tooBig  bool
	stopped bool
	err     error
}

var errDone = errors.New("output no longer read")

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tooBig || c.stopped || c.err != nil {
		return 0, errDone
	}
	if c.buf.Len()+len(p) > c.max {
		c.tooBig = true
		c.stop()
		return 0, errDone
	}
	c.buf.Write(p)
	for c.watch != nil {
		rest := c.buf.Bytes()[c.next:]
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		line := rest[:i]
		c.next += i + 1
		if err := c.watch(line); err != nil {
			if errors.Is(err, errStop) {
				c.stopped = true
			} else {
				c.err = err
			}
			c.stop()
			return len(p), nil
		}
	}
	return len(p), nil
}

// proofError is a failed or missing proof: its text names the runner and what was found, never a secret.
type proofError struct{ msg string }

func (e proofError) Error() string        { return e.msg }
func (e proofError) Is(target error) bool { return target == ErrProof }

func proofFail(format string, args ...any) error { return proofError{fmt.Sprintf(format, args...)} }

// notInstalledError is the error New answers when the binary is not found.
type notInstalledError struct{ msg string }

func (e notInstalledError) Error() string        { return e.msg }
func (e notInstalledError) Is(target error) bool { return target == ErrNotInstalled }

func notInstalled(msg string) error { return notInstalledError{msg} }

// shown is a value a tool reported, made safe to print in a proof: printable and short.
func shown(s string) string {
	if len(s) > 64 || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "(unreadable)"
	}
	return s
}

// textPrompt is the standard input of a tool that takes no system text of its own (codex, opencode): the
// line "System instructions:", the system text in a fenced block, a blank line, then the user text; with
// no system text, the user text alone.
func textPrompt(p Prompt) string {
	if p.System == "" {
		return p.User
	}
	longest, run := 0, 0
	for _, r := range p.System {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return "System instructions:\n" + fence + "\n" + p.System + "\n" + fence + "\n\n" + p.User
}

// ConfigHash answers the lowercase hex sha256 of the five values, each written as its 8-byte big-endian
// length then its bytes; the repeat is written as its decimal string.
func ConfigHash(runner, model, system, user string, repeat int) string {
	h := sha256.New()
	var n [8]byte
	for _, v := range []string{runner, model, system, user, strconv.Itoa(repeat)} {
		binary.BigEndian.PutUint64(n[:], uint64(len(v)))
		h.Write(n[:])
		h.Write([]byte(v))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// errTextOnly is PromptFrom's error for anything but text.
const errTextOnly = "runner candidates take text only"

// PromptFrom answers the prompt of a case: the system text is the text parts of req.System joined with a
// newline; the user text is the one user message's text or, with several messages, each as
// "<role>: <text>" separated by a blank line. A part other than text, a tool, a tool call or a response
// format is an error. The error names no text.
func PromptFrom(model string, req core.Request) (Prompt, error) {
	if len(req.Tools) > 0 || req.ToolChoice != nil {
		return Prompt{}, fmt.Errorf("%s: the case has tools", errTextOnly)
	}
	if req.ResponseFormat != nil {
		return Prompt{}, fmt.Errorf("%s: the case has a response format", errTextOnly)
	}
	system, err := partsText(req.System, "the system")
	if err != nil {
		return Prompt{}, err
	}
	if len(req.Messages) == 0 {
		return Prompt{}, errors.New("the case has no message")
	}
	var blocks []string
	for i, m := range req.Messages {
		where := fmt.Sprintf("message %d", i+1)
		if len(m.ToolCalls) > 0 || m.ToolCallID != "" || m.Role == core.RoleTool {
			return Prompt{}, fmt.Errorf("%s: %s is a tool call or result", errTextOnly, where)
		}
		text, err := partsText(m.Content, where)
		if err != nil {
			return Prompt{}, err
		}
		if len(req.Messages) == 1 && m.Role == core.RoleUser {
			return Prompt{Model: model, System: system, User: text}, nil
		}
		blocks = append(blocks, string(m.Role)+": "+text)
	}
	return Prompt{Model: model, System: system, User: strings.Join(blocks, "\n\n")}, nil
}

// partsText joins the text parts with a newline; a part of another type is an error naming where it is.
func partsText(parts []core.ContentPart, where string) (string, error) {
	texts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p.Type != core.PartText {
			return "", fmt.Errorf("%s: %s has a %s part", errTextOnly, where, p.Type)
		}
		texts = append(texts, p.Text)
	}
	return strings.Join(texts, "\n"), nil
}
