// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Driver is one SDK client behind the driver protocol.
type Driver interface {
	// Send writes one message and returns the driver's answer.
	Send(msg map[string]any) (map[string]any, error)
	Close() error
}

// answerTimeout is how long Send waits for the driver's answer to one message.
const answerTimeout = 30 * time.Second

// process is a driver program speaking the protocol over its stdin and stdout.
type process struct {
	t      testing.TB
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *io.PipeReader
	lines  chan string   // stdout, one line each; closed when stdout ends
	quit   chan struct{} // closed by Close: the stdout reader stops
	exited chan struct{} // closed when Wait has returned
	err    error         // Wait's error, set before exited is closed
	stderr *stderrLog

	closeOnce sync.Once
	closeErr  error
}

// StartProcess runs command with sh -c in dir and speaks the protocol over its stdin and stdout.
// Its stderr goes to t.Log. Close closes stdin, waits up to 5 seconds, then kills its process group.
// The driver runs in a process group of its own, so a terminal's Ctrl-C does not reach it: a driver
// that hangs when someone interrupts make sdk-cases outlives the run, while one that exits when its
// stdin closes, as the protocol asks, stops with it.
func StartProcess(t testing.TB, command, dir string) Driver {
	t.Helper()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second // a child that keeps stdout open never holds Wait for longer
	// Its own process group, so Close can kill the SDK that sh runs as a child, not only sh.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("driver: %v", err)
	}
	outR, outW := io.Pipe()
	p := &process{
		t: t, cmd: cmd, stdin: stdin, stdout: outR,
		lines: make(chan string, 16), quit: make(chan struct{}), exited: make(chan struct{}),
		stderr: &stderrLog{t: t},
	}
	cmd.Stdout, cmd.Stderr = outW, p.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("driver: start %q: %v", command, err)
	}
	go p.read()
	go func() {
		p.err = cmd.Wait()
		_ = outW.Close()
		p.stderr.flush()
		close(p.exited)
	}()
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func (p *process) read() {
	defer close(p.lines)
	sc := bufio.NewScanner(p.stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		select {
		case p.lines <- sc.Text():
		case <-p.quit:
			return
		}
	}
}

// Send writes msg as one line and reads one line back, within 30 seconds.
func (p *process) Send(msg map[string]any) (map[string]any, error) {
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("driver: encode the message: %v", err)
	}
	if _, err := p.stdin.Write(append(b, '\n')); err != nil {
		if ended := p.ended(); ended != "" {
			return nil, fmt.Errorf("driver: %s before it read the message%s", ended, p.stderr.tail())
		}
		return nil, fmt.Errorf("driver: write the message: %v%s", err, p.stderr.tail())
	}
	timer := time.NewTimer(answerTimeout)
	defer timer.Stop()
	select {
	case line, ok := <-p.lines:
		if !ok {
			ended := p.ended()
			if ended == "" {
				ended = "it closed its stdout"
			}
			return nil, fmt.Errorf("driver: %s before it answered%s", ended, p.stderr.tail())
		}
		var v any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return nil, fmt.Errorf("driver: it answered a line that is not JSON (%v): %q%s", err, cut(line, 300), p.stderr.tail())
		}
		ans, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("driver: it answered a line that is not a JSON object: %q%s", cut(line, 300), p.stderr.tail())
		}
		return ans, nil
	case <-timer.C:
		return nil, fmt.Errorf("driver: no answer within %s%s", answerTimeout, p.stderr.tail())
	}
}

// ended says how the driver ended ("it exited 0", "it exited: exit status 1"), or "" while it runs.
func (p *process) ended() string {
	select {
	case <-p.exited:
	case <-time.After(100 * time.Millisecond):
		return ""
	}
	if p.err != nil {
		return "it exited: " + p.err.Error()
	}
	return "it exited 0"
}

// Close closes stdin, waits up to 5 seconds for the driver to exit, then kills it and every process it
// started. It is idempotent. It returns an error when the driver did not exit 0 by itself.
func (p *process) Close() error {
	p.closeOnce.Do(func() {
		_ = p.stdin.Close()
		select {
		case <-p.exited:
			p.closeErr = p.err
		case <-time.After(5 * time.Second):
			// The process group of the sh this driver started (Setpgid): sh and the SDK it runs. Wait has not
			// reaped sh, so its PID still names that group.
			_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			p.closeErr = errors.New("it did not exit within 5 seconds of stdin closing; killed")
		}
		close(p.quit)
		_ = p.stdout.Close()
		select {
		case <-p.exited:
		case <-time.After(5 * time.Second):
		}
		p.stderr.stop()
		if p.closeErr != nil {
			p.closeErr = fmt.Errorf("driver: %v%s", p.closeErr, p.stderr.tail())
		}
	})
	return p.closeErr
}

// stderrLog sends the driver's stderr to t.Log line by line and keeps its last lines for error messages.
type stderrLog struct {
	t       testing.TB
	mu      sync.Mutex
	partial []byte
	last    []string
	stopped bool
}

const stderrTailLines = 20

func (s *stderrLog) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.partial = append(s.partial, b...)
	for {
		i := bytes.IndexByte(s.partial, '\n')
		if i < 0 {
			break
		}
		s.line(string(s.partial[:i]))
		s.partial = s.partial[i+1:]
	}
	return len(b), nil
}

// line logs one line and keeps it. The caller holds mu.
func (s *stderrLog) line(l string) {
	l = strings.TrimRight(l, "\r")
	if !s.stopped {
		s.t.Logf("driver: %s", l)
	}
	s.last = append(s.last, l)
	if len(s.last) > stderrTailLines {
		s.last = s.last[len(s.last)-stderrTailLines:]
	}
}

// flush logs a last line that has no newline.
func (s *stderrLog) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.partial) > 0 {
		s.line(string(s.partial))
		s.partial = nil
	}
}

// stop ends the logging: the test may be over once Close returns.
func (s *stderrLog) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
}

// tail is "; stderr ends with:\n<lines>", or "" when the driver wrote nothing on stderr.
func (s *stderrLog) tail() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.last) == 0 {
		return ""
	}
	return "; stderr ends with:\n" + strings.Join(s.last, "\n")
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
