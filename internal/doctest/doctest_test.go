// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doctest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/testdb"
)

// composeTimeout is a block's timeout under COMPOSE=1: the quickstart's setup block builds the images.
const composeTimeout = 20 * time.Minute

// TestDocPages runs the docs pages whose front matter says test: demo (docs/README.md), each on a
// fresh bobr with the demo data, or with BOBR_DOCTEST_COMPOSE=1 against the compose stack that the
// page's own setup blocks bring up. make docs-test runs it (scripts/docs-test.sh); BOBR_DOCTEST_PAGE
// picks one page. It needs bin/bobr and bin/fakevendor, and the test Postgres (make test-db).
func TestDocPages(t *testing.T) {
	if os.Getenv("BOBR_DOCTEST") != "1" {
		t.Skip("runs only under make docs-test (BOBR_DOCTEST=1)")
	}
	root := repoRoot(t)
	compose := os.Getenv("BOBR_DOCTEST_COMPOSE") == "1"
	if compose {
		refuseDemoDir(t, root)
	}
	pages := pickPages(t, root, os.Getenv("BOBR_DOCTEST_PAGE"))

	var nBlocks, nFailed int
	for _, p := range pages {
		var blocks int
		ok := t.Run(p.Path, func(t *testing.T) {
			if compose {
				runOnCompose(t, root, p, &blocks)
			} else {
				runOnFreshStack(t, root, p, &blocks)
			}
		})
		nBlocks += blocks
		if !ok {
			nFailed++
		}
	}
	fmt.Printf("%d page(s), %d blocks, %d failed\n", len(pages), nBlocks, nFailed)
}

// repoRoot is the folder above this package that holds go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's folder")
		}
		dir = parent
	}
}

// pickPages is the page BOBR_DOCTEST_PAGE names, which must be a test: demo page, or else every
// docs/**/*.md page whose front matter says test: demo. A page without front matter is skipped (the
// lint reports it); one whose front matter or blocks do not parse fails the test.
func pickPages(t *testing.T, root, only string) []*Page {
	t.Helper()
	if only != "" {
		rel := filepath.ToSlash(filepath.Clean(only))
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("PAGE=%s: %v", only, err)
		}
		p, err := Parse(rel, data)
		if err != nil {
			t.Fatalf("PAGE=%s: %v", only, err)
		}
		if p.Test != "demo" {
			t.Fatalf("PAGE=%s says test: %s; only test: demo pages run", only, p.Test)
		}
		return []*Page{p}
	}
	var pages []*Page
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "docs/README.md" || strings.HasPrefix(rel, "docs/reference/") {
			return nil // the writers' note, and the generated pages
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		p, err := Parse(rel, data)
		switch {
		case hasNoFrontMatter(err):
		case err != nil:
			t.Error(err)
		case p.Test == "demo":
			pages = append(pages, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// runOnFreshStack runs p on a bobr and a fake vendor of its own, on a fresh database, with the demo
// set up by examples/demo/setup.sh. Its setup blocks are skipped: the harness did what they do.
func runOnFreshStack(t *testing.T, root string, p *Page, blocks *int) {
	tmp := t.TempDir()
	dbURL := testdb.NewEmpty(t)
	path := filepath.Join(root, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")

	fakeArgs := append([]string{"-listen", "127.0.0.1:0", "-key", "sk-demo", "-rules", "examples/demo/fake-rules.json"}, p.FakeVendor...)
	fake := start(t, root, "fake vendor", filepath.Join(root, "bin", "fakevendor"), fakeArgs, baseEnv())
	fakeURL := fake.waitURL(t)

	port := freePort(t)
	bobrURL := "http://127.0.0.1:" + port
	token := randomText(t, 24)
	bobr := start(t, root, "bobr", filepath.Join(root, "bin", "bobr"), []string{"serve"}, withEnv(baseEnv(), map[string]string{
		"BOBR_DATABASE_URL":    dbURL,
		"BOBR_MASTER_KEY":      base64.StdEncoding.EncodeToString(randomBytes(t, 32)),
		"BOBR_LISTEN":          "127.0.0.1:" + port,
		"BOBR_BOOTSTRAP_TOKEN": token,
		"HOME":                 tmp,
		"BOBR_LEDGER_SPILL":    filepath.Join(tmp, "ledger-spill.ndjson"),
	}))
	bobr.waitHealthy(t, bobrURL)

	ctx, cancel := context.WithTimeout(t.Context(), DefaultTimeout)
	defer cancel()
	setup := exec.CommandContext(ctx, "sh", "examples/demo/setup.sh")
	setup.Dir = root
	setup.Env = withEnv(baseEnv(), map[string]string{
		"BOBR_URL": bobrURL, "BOBR_FAKE_URL": fakeURL, "BOBR_DEMO_DIR": tmp,
		"BOBR_BOOTSTRAP_TOKEN": token, "HOME": tmp, "PATH": path,
	})
	if out, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("examples/demo/setup.sh: %v\n%s", err, out)
	}
	key, err := os.ReadFile(filepath.Join(tmp, "admin.key"))
	if err != nil {
		t.Fatalf("examples/demo/setup.sh wrote no admin key: %v", err)
	}

	env := pageEnv(t, root, map[string]string{
		"BOBR_URL": bobrURL, "BOBR_KEY": strings.TrimSpace(string(key)), "BOBR_FAKE_URL": fakeURL,
		"BOBR_DEMO_DIR": tmp, "HOME": tmp, "PATH": path,
	})
	n, f := Run(t.Context(), p, RunOptions{Dir: root, Env: env})
	*blocks = n
	if f != nil {
		t.Error(f)
	}
}

// runOnCompose runs p with its setup blocks, which bring the compose stack up (scripts/demo.sh up), and
// takes the stack down after it whatever happened.
//
// The stack publishes bobr and the fake vendor on two free ports of this machine, through BOBR_PORT and
// BOBR_FAKE_PORT, not on the 8080 and 9901 a reader's stack takes: on a shared host those may be taken,
// by a service of the host or by another job's stack. The setup blocks export the reader's URLs, so
// BOBR_URL and BOBR_FAKE_URL are pinned to the free ports before every block. The fake vendor listens on
// its port inside the stack too (deploy/compose.demo.yaml), so bobr reaches it at the same URL; that port
// must not be bobr's 8080 there.
func runOnCompose(t *testing.T, root string, p *Page, blocks *int) {
	refuseDemoDir(t, root)
	env := envMap(baseEnv())
	env["PATH"] = filepath.Join(root, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	bobrPort, fakePort := freePort(t), freePort(t)
	for fakePort == bobrPort || fakePort == "8080" {
		fakePort = freePort(t)
	}
	pin := map[string]string{
		"BOBR_PORT": bobrPort, "BOBR_URL": "http://127.0.0.1:" + bobrPort,
		"BOBR_FAKE_PORT": fakePort, "BOBR_FAKE_URL": "http://127.0.0.1:" + fakePort,
	}
	t.Logf("the stack publishes bobr on 127.0.0.1:%s and the fake vendor on 127.0.0.1:%s", bobrPort, fakePort)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		down := exec.CommandContext(ctx, "scripts/demo.sh", "down")
		down.Dir = root
		out, err := down.CombinedOutput()
		if err != nil {
			t.Errorf("scripts/demo.sh down: %v\n%s", err, out)
		}
	})
	n, f := Run(t.Context(), p, RunOptions{Dir: root, Env: env, Pin: pin, RunSetup: true, Timeout: composeTimeout})
	*blocks = n
	if f != nil {
		t.Error(f)
		// A container that never started (a port taken, say) has no logs: its state says so.
		for _, args := range [][]string{{"ps", "-a"}, {"logs", "--no-color", "--tail", "200"}} {
			cmd := exec.Command("docker", append([]string{"compose", "-p", composeProject(), "--env-file", ".bobr-demo/.env",
				"-f", "compose.yaml", "-f", "deploy/compose.demo.yaml"}, args...)...)
			cmd.Dir = root
			out, _ := cmd.CombinedOutput()
			t.Logf("docker compose %s:\n%s", strings.Join(args, " "), out)
		}
	}
}

func composeProject() string {
	if p := os.Getenv("COMPOSE_PROJECT_NAME"); p != "" {
		return p
	}
	return "bobr-demo"
}

// refuseDemoDir stops the test when a demo stack is set up in this checkout: running the page would
// reuse it, and taking it down after would remove someone's stack.
func refuseDemoDir(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, ".bobr-demo")); err == nil {
		t.Fatal("a demo stack is already set up here; run scripts/demo.sh down first")
	}
}

// pageEnv is the environment of a fresh stack page's first block: this process's without its BOBR_
// variables, with set on top and uv pointed at the real home folder (findUV). Every page gets uv's
// variables, not only one with a python block: an sh block may run scripts/uv.sh too, and with HOME the
// page's temporary folder it would download uv and Python into that folder.
func pageEnv(t *testing.T, root string, set map[string]string) map[string]string {
	env := envMap(baseEnv())
	setAll(env, set)
	setAll(env, findUV(t, root))
	return env
}

// findUV is uvEnv; a test puts a fake in its place.
var findUV = uvEnv

var (
	uvOnce sync.Once
	uvVars map[string]string
	uvErr  error
)

// uvEnv points uv at the install, cache and Pythons of the real home folder, so a page whose HOME is
// its temporary folder neither downloads uv and Python again nor fills that folder.
func uvEnv(t *testing.T, root string) map[string]string {
	uvOnce.Do(func() {
		run := func(args ...string) (string, error) {
			cmd := exec.Command(filepath.Join(root, "scripts", "uv.sh"), args...)
			cmd.Dir = root
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				return "", fmt.Errorf("scripts/uv.sh %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
			}
			return strings.TrimSpace(string(out)), nil
		}
		uv, err := exec.Command(filepath.Join(root, "scripts", "bootstrap-uv.sh")).Output()
		if err != nil {
			uvErr = fmt.Errorf("scripts/bootstrap-uv.sh: %v", err)
			return
		}
		cache, err := run("cache", "dir")
		if err != nil {
			uvErr = err
			return
		}
		pythons, err := run("python", "dir")
		if err != nil {
			uvErr = err
			return
		}
		uvVars = map[string]string{
			"BOBR_UV_HOME":          filepath.Dir(strings.TrimSpace(string(uv))),
			"UV_CACHE_DIR":          cache,
			"UV_PYTHON_INSTALL_DIR": pythons,
		}
	})
	if uvErr != nil {
		t.Fatal(uvErr)
	}
	return uvVars
}

// baseEnv is this process's environment without its BOBR_ variables, which belong to the person or
// the CI job running the test, except the install folders of the Go and uv the scripts bootstrap.
func baseEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "BOBR_") && k != "BOBR_GO_HOME" && k != "BOBR_UV_HOME" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// withEnv is env with set's variables in place of the ones of the same name.
func withEnv(env []string, set map[string]string) []string {
	m := envMap(env)
	setAll(m, set)
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// setAll copies src into dst.
func setAll(dst, src map[string]string) {
	for k, v := range src {
		dst[k] = v
	}
}

func randomBytes(t *testing.T, n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func randomText(t *testing.T, n int) string { return hex.EncodeToString(randomBytes(t, n)) }

// freePort is a loopback port nothing listens on at the moment.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

// proc is a process the harness started. Its stdout and stderr go to out, in the order they came.
type proc struct {
	name   string
	cmd    *exec.Cmd
	mu     sync.Mutex
	out    bytes.Buffer
	first  chan string // the first stdout line, once
	exited chan struct{}
}

// start starts a process that is stopped, by its own handle, when the test ends; its output is
// logged when the test failed.
func start(t *testing.T, dir, name, bin string, args, env []string) *proc {
	t.Helper()
	p := &proc{name: name, first: make(chan string, 1), exited: make(chan struct{})}
	p.cmd = exec.Command(bin, args...)
	p.cmd.Dir = dir
	p.cmd.Env = env
	p.cmd.Stdout = &firstLine{p: p}
	p.cmd.Stderr = &firstLine{p: p, done: true}
	p.cmd.WaitDelay = 5 * time.Second
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	go func() {
		_ = p.cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		p.stop()
		if t.Failed() {
			t.Logf("%s output:\n%s", p.name, p.output())
		}
	})
	return p
}

// stop asks the process to stop, and kills it when it has not stopped 30 seconds later.
func (p *proc) stop() {
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
		return
	case <-time.After(30 * time.Second):
	}
	_ = p.cmd.Process.Kill()
	<-p.exited
}

func (p *proc) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

// waitURL reads the fake vendor's first stdout line, "fake vendor at <URL>", and returns the URL.
func (p *proc) waitURL(t *testing.T) string {
	t.Helper()
	select {
	case line := <-p.first:
		if url, ok := strings.CutPrefix(line, "fake vendor at "); ok {
			return strings.TrimSpace(url)
		}
		t.Fatalf("%s printed %q first, not fake vendor at <URL>", p.name, line)
	case <-p.exited:
		t.Fatalf("%s exited before it printed its URL", p.name)
	case <-time.After(10 * time.Second):
		t.Fatalf("%s printed no URL within 10 seconds", p.name)
	}
	return ""
}

// waitHealthy waits up to 30 seconds for bobr to log that it is serving and for GET <url>/healthz to
// answer 200.
func (p *proc) waitHealthy(t *testing.T, url string) {
	t.Helper()
	if err := p.healthy(url, 30*time.Second); err != nil {
		t.Fatal(err)
	}
}

// serving is in the line bobr logs once it holds its port (internal/server).
const serving = "bobr is serving"

// healthy is waitHealthy's wait. freePort closed the port before bobr bound it, so another server may
// have taken it, and then bobr fails to bind it and exits. Until bobr has logged that it serves, a 200
// may be that server's, so it does not count.
func (p *proc) healthy(url string, wait time.Duration) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(wait)
	for {
		ok, last := false, fmt.Sprintf("it has not logged %q", serving)
		if strings.Contains(p.output(), serving) {
			resp, err := client.Get(url + "/healthz")
			if err != nil {
				last = err.Error()
			} else {
				resp.Body.Close()
				ok, last = resp.StatusCode == http.StatusOK, resp.Status
			}
		}
		select {
		case <-p.exited:
			return fmt.Errorf("%s exited before GET /healthz answered 200", p.name)
		default:
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: GET %s/healthz did not answer 200 within %s (last: %s)", p.name, url, wait, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// firstLine writes to its process's output, and the stdout one sends the first complete line to first.
type firstLine struct {
	p    *proc
	line []byte
	done bool
}

func (w *firstLine) Write(b []byte) (int, error) {
	w.p.mu.Lock()
	w.p.out.Write(b)
	w.p.mu.Unlock()
	if !w.done {
		w.line = append(w.line, b...)
		if s, _, ok := bytes.Cut(w.line, []byte("\n")); ok {
			w.p.first <- string(s)
			w.done, w.line = true, nil
		}
	}
	return len(b), nil
}

// Every fresh stack page's environment points uv at the real home folder, a page without a python block
// too: its sh blocks may run scripts/uv.sh, and HOME is the page's temporary folder.
func TestPageEnvPointsUVAtTheRealHome(t *testing.T) {
	uv := map[string]string{
		"BOBR_UV_HOME":          "/home/someone/.local/share/bobr/uv/1.0",
		"UV_CACHE_DIR":          "/home/someone/.cache/uv",
		"UV_PYTHON_INSTALL_DIR": "/home/someone/.local/share/uv/python",
	}
	findUV = func(*testing.T, string) map[string]string { return uv }
	t.Cleanup(func() { findUV = uvEnv })
	env := pageEnv(t, "", map[string]string{"HOME": "/tmp/page", "BOBR_URL": "http://127.0.0.1:1"})
	for k, v := range uv {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	if env["HOME"] != "/tmp/page" || env["BOBR_URL"] != "http://127.0.0.1:1" {
		t.Errorf("HOME = %q, BOBR_URL = %q", env["HOME"], env["BOBR_URL"])
	}
}

// A 200 on bobr's port counts only once bobr has logged that it serves there, and not after bobr exited:
// until then it may come from another server that took the port.
func TestHealthyWaitsForBobrToServe(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer other.Close()
	newProc := func(logged string, exited bool) *proc {
		p := &proc{name: "bobr", exited: make(chan struct{})}
		p.out.WriteString(logged)
		if exited {
			close(p.exited)
		}
		return p
	}

	starting := newProc(`{"level":"INFO","msg":"migrations applied"}`+"\n", false)
	if err := starting.healthy(other.URL, 500*time.Millisecond); err == nil || !strings.Contains(err.Error(), "has not logged") {
		t.Errorf("bobr still starting: %v", err)
	}
	failed := newProc(`{"level":"ERROR","msg":"listen tcp: address already in use"}`+"\n", true)
	if err := failed.healthy(other.URL, 5*time.Second); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Errorf("bobr exited: %v", err)
	}
	serving := newProc(`{"level":"INFO","msg":"bobr is serving","listen":"127.0.0.1:1"}`+"\n", false)
	if err := serving.healthy(other.URL, 5*time.Second); err != nil {
		t.Errorf("bobr serving: %v", err)
	}
}
