// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/testdb"
)

// No test here calls t.Parallel: they replace newPostgresRunner and openBrowser.

// upBuffer is a buffer two goroutines can share.
type upBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (u *upBuffer) Write(p []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.b.Write(p)
}

func (u *upBuffer) String() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.b.String()
}

// upRun is one `bobr up` running through Main in a goroutine.
type upRun struct {
	stdout, stderr *upBuffer
	cancel         context.CancelFunc
	done           chan struct{}
	code           int
}

// startUp runs `bobr up args...` with vars as its whole environment, and stops it when the test ends.
func startUp(t *testing.T, vars map[string]string, args ...string) *upRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &upRun{stdout: &upBuffer{}, stderr: &upBuffer{}, cancel: cancel, done: make(chan struct{})}
	env := Env{Args: append([]string{"up"}, args...), Getenv: func(k string) string { return vars[k] },
		Stdin: strings.NewReader(""), Stdout: r.stdout, Stderr: r.stderr, Version: "test"}
	go func() {
		r.code = Main(ctx, env)
		close(r.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(2 * time.Minute):
			t.Errorf("bobr up did not stop within 2 minutes\nstderr: %s", r.stderr)
		}
	})
	return r
}

// waitFor waits until stdout holds want, and fails the test when bobr up exits first or within limit.
func (r *upRun) waitFor(t *testing.T, want string, limit time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		if out := r.stdout.String(); strings.Contains(out, want) {
			return out
		}
		select {
		case <-r.done:
			t.Fatalf("bobr up exited %d before printing %q\nstdout: %s\nstderr: %s", r.code, want, r.stdout, r.stderr)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("bobr up printed no %q within %s\nstdout: %s\nstderr: %s", want, limit, r.stdout, r.stderr)
		}
	}
}

// exit waits for bobr up to exit, at most limit, and returns its exit code.
func (r *upRun) exit(t *testing.T, limit time.Duration) int {
	t.Helper()
	select {
	case <-r.done:
		return r.code
	case <-time.After(limit):
		t.Fatalf("bobr up did not exit within %s\nstdout: %s\nstderr: %s", limit, r.stdout, r.stderr)
		return -1
	}
}

// stop cancels bobr up, as Ctrl-C does, and expects exit 0.
func (r *upRun) stop(t *testing.T) {
	t.Helper()
	r.cancel()
	if code := r.exit(t, 2*time.Minute); code != ExitOK {
		t.Fatalf("bobr up after the cancel: exit %d, want 0\nstderr: %s", code, r.stderr)
	}
}

// fakePostgres is a postgresRunner on the shared test Postgres: one empty database per container name,
// made on its first Start.
type fakePostgres struct {
	t                     *testing.T
	onStart               func(ctx context.Context) error // when set, Start runs it first and fails with its error
	mu                    sync.Mutex
	dbs                   map[string]string
	checks, starts, stops int
}

func (f *fakePostgres) Check(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	return nil
}

func (f *fakePostgres) Exists(_ context.Context, container, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.dbs[container]
	return ok, nil
}

func (f *fakePostgres) Start(ctx context.Context, container, _, _ string) (string, error) {
	if f.onStart != nil {
		if err := f.onStart(ctx); err != nil {
			return "", err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if u, ok := f.dbs[container]; ok {
		return u, nil
	}
	u := testdb.NewEmpty(f.t)
	f.dbs[container] = u
	return u, nil
}

func (f *fakePostgres) Stop(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	return nil
}

func (f *fakePostgres) counts() (starts, stops int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.stops
}

func (f *fakePostgres) checked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks
}

// useFakePostgres puts a fakePostgres in place of Docker until the test ends.
func useFakePostgres(t *testing.T) *fakePostgres {
	f := &fakePostgres{t: t, dbs: map[string]string{}}
	old := newPostgresRunner
	newPostgresRunner = func(Env) postgresRunner { return f }
	t.Cleanup(func() { newPostgresRunner = old })
	return f
}

// browserCalls replaces openBrowser with a recorder until the test ends, so no test opens a browser.
type browserCalls struct {
	mu   sync.Mutex
	urls []string
}

func (b *browserCalls) got() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.urls...)
}

func recordBrowser(t *testing.T) *browserCalls {
	b := &browserCalls{}
	old := openBrowser
	openBrowser = func(u string) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.urls = append(b.urls, u)
		return nil
	}
	t.Cleanup(func() { openBrowser = old })
	return b
}

// upFixture is one local start's folder, HOME and port.
type upFixture struct {
	home, dir string
	port      int
	vars      map[string]string // HOME only, so the test's own BOBR_* variables do not reach bobr up
}

func newUpFixture(t *testing.T) *upFixture {
	home := t.TempDir()
	return &upFixture{home: home, dir: filepath.Join(t.TempDir(), "bobr"), port: upFreePort(t), vars: map[string]string{"HOME": home}}
}

// args are --dir and --port, then extra.
func (f *upFixture) args(extra ...string) []string {
	return append([]string{"--dir", f.dir, "--port", strconv.Itoa(f.port)}, extra...)
}

func (f *upFixture) base() string { return "http://127.0.0.1:" + strconv.Itoa(f.port) }

// up starts bobr up with --no-open and waits until it runs.
func (f *upFixture) up(t *testing.T, extra ...string) (*upRun, string) {
	t.Helper()
	r := startUp(t, f.vars, f.args(append([]string{"--no-open"}, extra...)...)...)
	return r, r.waitFor(t, "bobr is running", time.Minute)
}

// upFreePort is a port free on 127.0.0.1 and on ::1, as bobr up needs, below 32768, where the ephemeral
// ports start on Linux (49152 on macOS and Windows). The kernel hands ephemeral ports to every outgoing
// connection and every listener on port 0, and Docker publishes containers on them, so on a machine other
// jobs share, one released there is soon taken. A port below them stays free unless a process asks for that
// very port: nothing takes it before bobr up binds it, nor while TestUpDocker restarts bobr up on it.
func upFreePort(t *testing.T) int {
	t.Helper()
	for range 100 {
		port := 20000 + rand.IntN(12000)
		if lns, err := upListen(port); err == nil {
			for _, ln := range lns {
				ln.Close()
			}
			return port
		}
	}
	t.Fatal("no port free on 127.0.0.1 and ::1 from 20000 to 31999 in 100 tries")
	return 0
}

// needLoopback6 skips the test on a machine with no IPv6 loopback.
func needLoopback6(t *testing.T) {
	t.Helper()
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	ln.Close()
}

// upCLI runs one bobr command through Main with vars as its environment.
func upCLI(t *testing.T, vars map[string]string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Main(context.Background(), Env{Args: args, Getenv: func(k string) string { return vars[k] },
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Version: "test"})
	return out.String(), errOut.String(), code
}

func upMustCLI(t *testing.T, vars map[string]string, args ...string) string {
	t.Helper()
	out, errOut, code := upCLI(t, vars, args...)
	if code != ExitOK {
		t.Fatalf("bobr %s: exit %d\nstderr: %s\nstdout: %s", strings.Join(args, " "), code, errOut, out)
	}
	return out
}

// upRequest sends one request with the key and returns the status and the body.
func upRequest(t *testing.T, method, url, key, body string) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// callHello makes a native call to demo.hello and expects 200.
func callHello(t *testing.T, base, key string) {
	t.Helper()
	status, body := upRequest(t, http.MethodPost, base+"/v1/calls", key,
		`{"operation":"demo.hello","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Hello"}]}]}}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1/calls demo.hello: %d %s", status, body)
	}
}

type upCallRow struct {
	Operation string  `json:"operation"`
	Source    string  `json:"source"`
	CostUSD   float64 `json:"cost_usd"`
}

// waitCalls runs bobr calls list --json until it shows at least n rows, for up to 5 seconds: the ledger
// writes off the call path.
func waitCalls(t *testing.T, vars map[string]string, n int) []upCallRow {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var page struct {
			Calls []upCallRow `json:"calls"`
		}
		out := upMustCLI(t, vars, "calls", "list", "--json")
		if err := json.Unmarshal([]byte(out), &page); err != nil {
			t.Fatalf("calls list --json: %v\n%s", err, out)
		}
		if len(page.Calls) >= n || time.Now().After(deadline) {
			if len(page.Calls) != n {
				t.Fatalf("calls list shows %d rows, want %d: %s", len(page.Calls), n, out)
			}
			return page.Calls
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// upGoBin is the go binary of the toolchain running the tests: GOROOT's when it is known (a -trimpath
// build has none), else go on PATH.
func upGoBin() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "bin", "go")
	}
	return "go"
}

// upRepoRoot is the folder of go env GOMOD.
func upRepoRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command(upGoBin(), "env", "GOMOD").Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		t.Fatalf("go env GOMOD: %v %s", err, out)
	}
	return filepath.Dir(strings.TrimSpace(string(out)))
}

// fakevendorOnPath builds the fakevendor binary, from the package make build builds bin/fakevendor from,
// into a folder it puts first on the PATH. The test binary's own folder holds none, so bobr up finds this one.
func fakevendorOnPath(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(upGoBin(), "build", "-o", filepath.Join(dir, "fakevendor"), "./internal/fakevendor/cmd/fakevendor")
	cmd.Dir = upRepoRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build fakevendor: %v\n%s", err, out)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

var (
	upStoreLine = regexp.MustCompile(`(?m)^Store: Postgres in Docker container (bobr-up-[0-9a-f]{12}), data in volume (bobr-up-[0-9a-f]{12}-data)$`)
	upKeyLine   = regexp.MustCompile(`(?m)^Admin key \((.*)[,;] shown once\): (bobr_\S+)$`)
)

// upKey is the admin key the key line of out shows, and what its parentheses say.
func upKey(t *testing.T, out string) (key, note string) {
	t.Helper()
	m := upKeyLine.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no admin key line in:\n%s", out)
	}
	return m[2], m[1]
}

// Acceptance step 24, first part: the three lines, the key files, the config file, a ready project, a call
// through the fake vendor and its row; Ctrl-C stops the container and the fakevendor child.
func TestUpFirstStart(t *testing.T) {
	fakevendorOnPath(t)
	pg := useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r, out := f.up(t, "--fake")

	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 || lines[0] != "bobr is running at http://localhost:"+strconv.Itoa(f.port) {
		t.Fatalf("stdout:\n%s", out)
	}
	m := upStoreLine.FindStringSubmatch(lines[1])
	wantContainer, wantVolume := upNames(f.dir)
	if m == nil || m[1] != wantContainer || m[2] != wantVolume || m[2] != m[1]+"-data" {
		t.Fatalf("store line %q, want container %s and volume %s", lines[1], wantContainer, wantVolume)
	}
	key, note := upKey(t, lines[2])
	if note != "saved to ~/.config/bobr/config.json" {
		t.Fatalf("key line %q", lines[2])
	}

	cfgPath := filepath.Join(f.home, ".config", "bobr", "config.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved fileConfig
	if err := json.Unmarshal(raw, &saved); err != nil || saved.URL != "http://localhost:"+strconv.Itoa(f.port) || saved.Key != key {
		t.Fatalf("config file: %s (%v)", raw, err)
	}
	for _, p := range []string{cfgPath, filepath.Join(f.dir, "master.key"), filepath.Join(f.dir, "postgres.password")} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v, want mode 0600", p, st, err)
		}
	}
	mk, _ := os.ReadFile(filepath.Join(f.dir, "master.key"))
	if b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(mk))); err != nil || len(b) != 32 {
		t.Fatalf("master.key %q is not base64 of 32 bytes", mk)
	}
	pw, _ := os.ReadFile(filepath.Join(f.dir, "postgres.password"))
	if b, err := hex.DecodeString(strings.TrimSpace(string(pw))); err != nil || len(b) != 16 {
		t.Fatalf("postgres.password %q is not 32 hex digits", pw)
	}

	status, body := upRequest(t, http.MethodGet, f.base()+"/admin/v1/status", key, "")
	var st struct {
		Ready   bool   `json:"ready"`
		Project string `json:"project"`
	}
	if err := json.Unmarshal(body, &st); status != http.StatusOK || err != nil || !st.Ready || st.Project != "default" {
		t.Fatalf("GET /admin/v1/status: %d %s", status, body)
	}
	callHello(t, f.base(), key)
	if rows := waitCalls(t, f.vars, 1); rows[0].Operation != "demo.hello" {
		t.Fatalf("calls list: %+v", rows)
	}

	var vendor struct {
		Spec struct {
			BaseURL string `json:"base_url"`
		} `json:"spec"`
	}
	if err := json.Unmarshal([]byte(upMustCLI(t, f.vars, "get", "vendor", "fake", "--json")), &vendor); err != nil {
		t.Fatal(err)
	}
	fv, err := neturl.Parse(vendor.Spec.BaseURL)
	if err != nil || fv.Hostname() != "127.0.0.1" || fv.Path != "/v1" {
		t.Fatalf("vendor fake base_url %q", vendor.Spec.BaseURL)
	}

	r.stop(t)
	if starts, stops := pg.counts(); starts != 1 || stops != 1 {
		t.Fatalf("Start %d times and Stop %d times, want 1 and 1", starts, stops)
	}
	if !strings.Contains(r.stderr.String(), "bobr up: stopped; container "+wantContainer+" is stopped and volume "+wantVolume+" keeps the data") {
		t.Fatalf("no stop line on stderr:\n%s", r.stderr)
	}
	if c, err := net.DialTimeout("tcp", fv.Host, time.Second); err == nil {
		c.Close()
		t.Fatalf("the fakevendor child at %s still answers after bobr up stopped", fv.Host)
	}
}

// Acceptance step 24, last part: a second bobr up on the same folder exits 1 at once.
func TestUpSecondProcessExits(t *testing.T) {
	pg := useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	first, _ := f.up(t)

	second := startUp(t, f.vars, "--dir", f.dir, "--port", strconv.Itoa(upFreePort(t)), "--no-open")
	if code := second.exit(t, 5*time.Second); code != ExitError {
		t.Fatalf("second bobr up: exit %d, want 1\nstderr: %s", code, second.stderr)
	}
	if want := "already running (pid " + strconv.Itoa(os.Getpid()) + ")"; !strings.Contains(second.stderr.String(), want) {
		t.Fatalf("second bobr up's stderr has no %q:\n%s", want, second.stderr)
	}
	// It stopped before it touched Docker.
	if starts, _ := pg.counts(); starts != 1 || pg.checked() != 1 {
		t.Fatalf("Start ran %d times and Check %d times, want 1 and 1", starts, pg.checked())
	}
	first.stop(t)
}

// Acceptance step 25, first part: a second start keeps the project and the rows, prints no key, and moves
// vendor fake to the new fakevendor child with the saved key.
func TestUpRestartKeepsData(t *testing.T) {
	fakevendorOnPath(t)
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r, out := f.up(t, "--fake")
	key, _ := upKey(t, out)
	callHello(t, f.base(), key)
	waitCalls(t, f.vars, 1)
	r.stop(t)

	r, _ = f.up(t, "--fake")
	status, body := upRequest(t, http.MethodGet, f.base()+"/admin/v1/status", key, "")
	if status != http.StatusOK || !strings.Contains(string(body), `"project":"default"`) {
		t.Fatalf("GET /admin/v1/status after the restart: %d %s", status, body)
	}
	waitCalls(t, f.vars, 1)
	callHello(t, f.base(), key)
	waitCalls(t, f.vars, 2)
	r.stop(t)
	if strings.Contains(r.stdout.String(), "Admin key") {
		t.Fatalf("the restart printed a key:\n%s", r.stdout)
	}
}

// A folder whose keys are gone is refused while Docker holds its container or volume, and nothing is written.
func TestUpRefusesLostKeys(t *testing.T) {
	pg := useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r, _ := f.up(t)
	r.stop(t)

	keyPath := filepath.Join(f.dir, "master.key")
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	r = startUp(t, f.vars, f.args("--no-open")...)
	if code := r.exit(t, 10*time.Second); code != ExitConfig {
		t.Fatalf("exit %d, want 3\nstderr: %s", code, r.stderr)
	}
	container, volume := upNames(f.dir)
	for _, want := range []string{"docker rm -f " + container, "docker volume rm " + volume} {
		if !strings.Contains(r.stderr.String(), want) {
			t.Fatalf("stderr has no %q:\n%s", want, r.stderr)
		}
	}
	if starts, _ := pg.counts(); starts != 1 {
		t.Fatalf("Start ran %d times, want 1", starts)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("master.key was written again: %v", err)
	}
}

// A config file that exists is left as it is, and the key line says so.
func TestUpKeepsExistingConfig(t *testing.T) {
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	cfgPath := filepath.Join(f.home, ".config", "bobr", "config.json")
	before := []byte(`{"url": "http://other.example:8080", "key": "bobr_other"}` + "\n")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, before, 0o600); err != nil {
		t.Fatal(err)
	}
	r, out := f.up(t)
	if _, note := upKey(t, out); note != "not saved, because ~/.config/bobr/config.json exists" {
		t.Fatalf("key line note %q", note)
	}
	r.stop(t)
	if after, _ := os.ReadFile(cfgPath); !bytes.Equal(after, before) {
		t.Fatalf("config file changed: %s", after)
	}
}

// The app opens unless --no-open.
func TestUpOpensBrowser(t *testing.T) {
	useFakePostgres(t)
	browser := recordBrowser(t)
	f := newUpFixture(t)
	r := startUp(t, f.vars, f.args()...)
	r.waitFor(t, "bobr is running", time.Minute)
	r.stop(t)
	want := "http://localhost:" + strconv.Itoa(f.port)
	if got := browser.got(); len(got) != 1 || got[0] != want {
		t.Fatalf("openBrowser calls %q, want one with %s", got, want)
	}
	r, _ = f.up(t)
	r.stop(t)
	if got := browser.got(); len(got) != 1 {
		t.Fatalf("openBrowser ran with --no-open: %q", got)
	}
}

// --json prints one JSON value and nothing else on stdout.
func TestUpJSON(t *testing.T) {
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r := startUp(t, f.vars, f.args("--no-open", "--json")...)
	r.waitFor(t, `"url"`, time.Minute)
	r.stop(t)

	dec := json.NewDecoder(strings.NewReader(r.stdout.String()))
	var got map[string]any
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one JSON value:\n%s", r.stdout)
	}
	container, volume := upNames(f.dir)
	if got["url"] != "http://localhost:"+strconv.Itoa(f.port) || got["container"] != container || got["volume"] != volume ||
		!strings.HasPrefix(got["admin_key"].(string), "bobr_") || got["config_path"] != filepath.Join(f.home, ".config", "bobr", "config.json") {
		t.Fatalf("JSON %v", got)
	}
}

func TestUpUsage(t *testing.T) {
	vars := map[string]string{"HOME": t.TempDir()}
	for _, args := range [][]string{{"--port", "0"}, {"--port", "70000"}, {"--project", "Bad Name"}, {"--no-open", "extra"}, {"extra"}} {
		if _, errOut, code := upCLI(t, vars, append([]string{"up"}, args...)...); code != ExitUsage {
			t.Errorf("bobr up %q: exit %d, want 2\nstderr: %s", args, code, errOut)
		}
	}
	out, _, code := upCLI(t, vars, "up", "--help")
	if code != ExitOK || !strings.Contains(out, "Usage: bobr up [--dir DIR] [--port 8080] [--project default] [--fake] [--no-open] [--json]") {
		t.Fatalf("bobr up --help: exit %d\n%s", code, out)
	}
}

// A port another process holds fails with its address before bobr up asks Docker anything, and nothing is
// written.
func TestUpPortInUse(t *testing.T) {
	pg := useFakePostgres(t)
	recordBrowser(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f := newUpFixture(t)
	f.port = ln.Addr().(*net.TCPAddr).Port
	r := startUp(t, f.vars, f.args("--no-open")...)
	if code := r.exit(t, time.Minute); code != ExitError {
		t.Fatalf("exit %d, want 1\nstderr: %s", code, r.stderr)
	}
	if addr := "127.0.0.1:" + strconv.Itoa(f.port); !strings.Contains(r.stderr.String(), addr) {
		t.Fatalf("stderr does not name %s:\n%s", addr, r.stderr)
	}
	if starts, stops := pg.counts(); pg.checked() != 0 || starts != 0 || stops != 0 {
		t.Fatalf("Check ran %d times, Start %d times and Stop %d times, want 0, 0 and 0", pg.checked(), starts, stops)
	}
	noKeyFiles(t, f.dir)
}

// A process that holds the port on ::1 alone, as a dev server bound to localhost does, fails bobr up as one
// on 127.0.0.1 does. bobr up prints, opens and saves http://localhost:PORT, and localhost resolves to ::1
// first on many machines: started beside that process, bobr would send the browser and every CLI call with
// the saved admin key to it.
func TestUpPortInUseOnIPv6Loopback(t *testing.T) {
	needLoopback6(t)
	pg := useFakePostgres(t)
	browser := recordBrowser(t)
	f := newUpFixture(t)
	ln, err := net.Listen("tcp", "[::1]:"+strconv.Itoa(f.port))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string // the requests the other process received
	other := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		_, _ = io.WriteString(w, "other process")
	})}
	go func() { _ = other.Serve(ln) }()
	defer other.Close()

	r := startUp(t, f.vars, f.args()...)
	if code := r.exit(t, time.Minute); code != ExitError {
		t.Fatalf("exit %d, want 1\nstdout: %s\nstderr: %s", code, r.stdout, r.stderr)
	}
	if addr := "[::1]:" + strconv.Itoa(f.port); !strings.Contains(r.stderr.String(), addr) {
		t.Fatalf("stderr does not name %s:\n%s", addr, r.stderr)
	}
	if starts, stops := pg.counts(); pg.checked() != 0 || starts != 0 || stops != 0 {
		t.Fatalf("Check ran %d times, Start %d times and Stop %d times, want 0, 0 and 0", pg.checked(), starts, stops)
	}
	noKeyFiles(t, f.dir)
	if _, err := os.Stat(filepath.Join(f.home, ".config", "bobr", "config.json")); !os.IsNotExist(err) {
		t.Fatalf("bobr up saved a config: %v", err)
	}
	if urls := browser.got(); len(urls) != 0 {
		t.Fatalf("openBrowser ran: %q", urls)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 0 {
		t.Fatalf("the other process on ::1 received %q", got)
	}
	// bobr up let go of 127.0.0.1 too.
	again, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(f.port))
	if err != nil {
		t.Fatalf("127.0.0.1:%d is still held after bobr up exited: %v", f.port, err)
	}
	again.Close()
}

// bobr up serves on 127.0.0.1 and on ::1, so its localhost URL reaches it whichever address localhost
// resolves to first.
func TestUpServesBothLoopbacks(t *testing.T) {
	needLoopback6(t)
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r, out := f.up(t)
	key, _ := upKey(t, strings.Split(strings.TrimSuffix(out, "\n"), "\n")[2])
	port := strconv.Itoa(f.port)
	for _, base := range []string{"http://127.0.0.1:" + port, "http://[::1]:" + port, "http://localhost:" + port} {
		if status, body := upRequest(t, "GET", base+"/admin/v1/me", key, ""); status != http.StatusOK ||
			!strings.Contains(string(body), `"project":"default"`) {
			t.Fatalf("GET %s/admin/v1/me: %d %s", base, status, body)
		}
	}
	r.stop(t)
	for _, addr := range []string{"127.0.0.1:" + port, "[::1]:" + port} {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("%s is still held after bobr up stopped: %v", addr, err)
		}
		ln.Close()
	}
}

// bobr up holds its port, on 127.0.0.1 and on ::1, from before Postgres starts, which can take minutes on a
// first pull, until the server serves on it: no other process can take it meanwhile.
func TestUpHoldsPortWhilePostgresStarts(t *testing.T) {
	pg := useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	addrs := []string{"127.0.0.1:" + strconv.Itoa(f.port)}
	if ln, err := net.Listen("tcp", "[::1]:0"); err == nil {
		ln.Close()
		addrs = append(addrs, "[::1]:"+strconv.Itoa(f.port))
	}
	pg.onStart = func(context.Context) error {
		for _, addr := range addrs {
			if ln, err := net.Listen("tcp", addr); err == nil {
				ln.Close()
				return fmt.Errorf("%s was free while Postgres started", addr)
			}
		}
		return nil
	}
	r, _ := f.up(t)
	r.stop(t)
}

// noKeyFiles fails the test when dir holds master.key or postgres.password.
func noKeyFiles(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"master.key", "postgres.password"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists in %s (%v)", name, dir, err)
		}
	}
}

func TestUpNoFakevendor(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	pg := useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r := startUp(t, f.vars, f.args("--no-open", "--fake")...)
	if code := r.exit(t, 10*time.Second); code != ExitConfig {
		t.Fatalf("exit %d, want 3\nstderr: %s", code, r.stderr)
	}
	if want := "--fake needs the fakevendor binary next to bobr or on PATH; it ships in every release archive"; !strings.Contains(r.stderr.String(), want) {
		t.Fatalf("stderr has no %q:\n%s", want, r.stderr)
	}
	// It stopped before it asked Docker anything.
	if starts, _ := pg.counts(); starts != 0 || pg.checked() != 0 {
		t.Fatalf("Start ran %d times and Check %d times, want 0 and 0", starts, pg.checked())
	}
	noKeyFiles(t, f.dir)
}

// Acceptance step 25, last part: with no docker on the PATH, bobr up exits 3 and names Docker and bobr serve.
func TestUpNoDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	recordBrowser(t)
	f := newUpFixture(t)
	r := startUp(t, f.vars, f.args("--no-open")...)
	if code := r.exit(t, 10*time.Second); code != ExitConfig {
		t.Fatalf("exit %d, want 3\nstderr: %s", code, r.stderr)
	}
	for _, want := range []string{"Docker does not answer: docker is not on the PATH", "bobr serve", "BOBR_DATABASE_URL"} {
		if !strings.Contains(r.stderr.String(), want) {
			t.Fatalf("stderr has no %q:\n%s", want, r.stderr)
		}
	}
	noKeyFiles(t, f.dir)
}

// stubFakevendorOnPath puts a fakevendor first on the PATH that is the sh script body: a stand-in that
// fails, or prints an address no call is made to.
func stubFakevendorOnPath(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fakevendor")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

// An exit after the project is made still shows its admin key, on stderr: here the config file exists, so
// the key is saved nowhere, and the apply of --fake fails.
func TestUpKeyShownOnFailure(t *testing.T) {
	// The apply refuses a link-local base_url.
	stubFakevendorOnPath(t, "echo 'fake vendor at http://169.254.169.254'; exec sleep 60")
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	cfgPath := filepath.Join(f.home, ".config", "bobr", "config.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"url": "http://other.example:8080", "key": "bobr_other"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := startUp(t, f.vars, f.args("--no-open", "--fake")...)
	if code := r.exit(t, time.Minute); code != ExitAPI {
		t.Fatalf("exit %d, want 5\nstdout: %s\nstderr: %s", code, r.stdout, r.stderr)
	}
	if r.stdout.String() != "" {
		t.Fatalf("stdout %q, want nothing", r.stdout)
	}
	key, note := upKey(t, r.stderr.String())
	if note != "not saved, because ~/.config/bobr/config.json exists" {
		t.Fatalf("key line note %q", note)
	}

	// The key is the database's admin key.
	r, _ = f.up(t)
	if status, body := upRequest(t, http.MethodGet, f.base()+"/admin/v1/status", key, ""); status != http.StatusOK {
		t.Fatalf("GET /admin/v1/status with the key shown: %d %s", status, body)
	}
	r.stop(t)
}

// A fakevendor that does not start stops bobr up before the project is made, so the next start still
// makes it and shows its key.
func TestUpFakevendorFailsBeforeProject(t *testing.T) {
	stubFakevendorOnPath(t, "exit 1")
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r := startUp(t, f.vars, f.args("--no-open", "--fake")...)
	if code := r.exit(t, time.Minute); code != ExitError || !strings.Contains(r.stderr.String(), "fakevendor did not start") {
		t.Fatalf("exit %d, want 1 and fakevendor did not start\nstderr: %s", code, r.stderr)
	}
	if strings.Contains(r.stderr.String(), "Admin key") {
		t.Fatalf("a key was made:\n%s", r.stderr)
	}
	r, out := f.up(t)
	upKey(t, out)
	r.stop(t)
}

// A restart with --fake and no admin key that works for the URL warns that vendor fake keeps its old address,
// and runs.
func TestUpRestartWithNoAdminKey(t *testing.T) {
	stubFakevendorOnPath(t, "echo 'fake vendor at http://127.0.0.1:1'; exec sleep 60")
	useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	r, _ := f.up(t)
	r.stop(t)
	if err := os.Remove(filepath.Join(f.home, ".config", "bobr", "config.json")); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("bobr up: no admin key for http://localhost:%d in ~/.config/bobr/config.json or BOBR_KEY, "+
		"so vendor fake still has its old address; set BOBR_KEY and run bobr up again\n", f.port)
	for _, key := range []string{"", "bobr_not_a_key"} { // no key, then a key bobr refuses
		f.vars = map[string]string{"HOME": f.home, "BOBR_KEY": key}
		r, out := f.up(t, "--fake")
		r.stop(t)
		if !strings.Contains(r.stderr.String(), want) || strings.Contains(out, "Admin key") {
			t.Fatalf("BOBR_KEY %q: stdout:\n%s\nstderr:\n%s\nwant no key line and the warning %q", key, out, r.stderr, want)
		}
	}
}

// Ctrl-C while Postgres starts, during the first pull or the wait, exits 0.
func TestUpStoppedWhilePostgresStarts(t *testing.T) {
	pg := useFakePostgres(t)
	recordBrowser(t)
	entered := make(chan struct{})
	pg.onStart = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return errors.New("docker pull: signal: killed") // as a docker command the context kills fails
	}
	f := newUpFixture(t)
	r := startUp(t, f.vars, f.args("--no-open")...)
	select {
	case <-entered:
	case <-r.done:
		t.Fatalf("bobr up exited %d before Start\nstderr: %s", r.code, r.stderr)
	case <-time.After(10 * time.Second):
		t.Fatalf("Start did not run within 10 seconds\nstderr: %s", r.stderr)
	}
	r.stop(t)
	if r.stdout.String() != "" || strings.Contains(r.stderr.String(), "error") {
		t.Fatalf("stdout: %s\nstderr: %s\nwant neither to show an error", r.stdout, r.stderr)
	}
}

// A docker start or docker run that fails, as one a Ctrl-C kills does, is followed by docker stop: either can
// leave the container running.
func TestDockerStartStopsAfterFailure(t *testing.T) {
	for _, step := range []string{"start", "run"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "docker.log")
			inspect := "echo 'Error: No such container: bobr-up-test' >&2; exit 1" // so it runs one
			if step == "start" {
				inspect = "echo id" // so it starts the one there
			}
			script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\ncase \"$1\" in\ncontainer) %s ;;\nimage) echo id ;;\n"+
				"start|run) echo 'signal: killed' >&2; exit 1 ;;\nstop) echo \"$2\" ;;\n*) exit 1 ;;\nesac\n", logPath, inspect)
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			_, err := dockerPostgres{stderr: io.Discard}.Start(context.Background(), "bobr-up-test", "bobr-up-test-data", "pw")
			if err == nil || !strings.HasPrefix(err.Error(), "docker "+step+" bobr-up-test: ") {
				t.Fatalf("Start: %v, want the docker %s error", err, step)
			}
			calls, _ := os.ReadFile(logPath)
			lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
			if lines[len(lines)-1] != "stop bobr-up-test" {
				t.Fatalf("docker ran:\n%s\nwant docker stop bobr-up-test last", calls)
			}
		})
	}
}

// A docker run or docker start that fails because the host port Docker picked is in use is followed by
// docker start, upStartTries starts in all at most: Docker picks the next port each time.
func TestDockerStartRetriesAPortInUse(t *testing.T) {
	for _, tc := range []struct {
		step  string // run: the container is new; start: it is there
		fails int    // how many starts fail, docker run included
		ok    bool
	}{
		{"start", 2, true},
		{"run", 2, true},
		{"run", upStartTries, false},
	} {
		t.Run(fmt.Sprintf("%s fails %d", tc.step, tc.fails), func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "docker.log")
			inspect := "echo 'Error: No such container: bobr-up-test' >&2; exit 1"
			if tc.step == "start" {
				inspect = "echo id"
			}
			script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%[1]s'\ncase \"$1\" in\ncontainer) %[2]s ;;\nimage) echo id ;;\n"+
				"start|run) [ \"$(grep -c -e '^start ' -e '^run ' '%[1]s')\" -gt %[3]d ] && exit 0\n"+
				"  echo 'Error response from daemon: error while calling RootlessKit PortManager.AddPort(): "+
				"listen tcp4 127.0.0.1:45012: bind: address already in use' >&2; exit 1 ;;\n"+
				"port) echo 127.0.0.1:5555 ;;\nexec) exit 0 ;;\nstop) echo \"$2\" ;;\n*) exit 1 ;;\nesac\n", logPath, inspect, tc.fails)
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			u, err := dockerPostgres{stderr: io.Discard}.Start(context.Background(), "bobr-up-test", "bobr-up-test-data", "pw")
			calls, _ := os.ReadFile(logPath)
			lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
			var steps []string
			for _, l := range lines {
				if s, _, _ := strings.Cut(l, " "); s == "run" || s == "start" {
					steps = append(steps, s)
				}
			}
			want := []string{tc.step}
			for len(want) < min(tc.fails+1, upStartTries) {
				want = append(want, "start")
			}
			if strings.Join(steps, " ") != strings.Join(want, " ") {
				t.Fatalf("docker ran %v, want %v\n%s", steps, want, calls)
			}
			if !tc.ok {
				if err == nil || !strings.HasPrefix(err.Error(), "docker "+tc.step+" bobr-up-test: ") || !strings.Contains(err.Error(), "address already in use") {
					t.Fatalf("Start: %q, %v; want the docker %s error", u, err, tc.step)
				}
				if lines[len(lines)-1] != "stop bobr-up-test" {
					t.Fatalf("docker ran:\n%s\nwant docker stop bobr-up-test last", calls)
				}
				return
			}
			if err != nil || u != "postgres://bobr:pw@127.0.0.1:5555/bobr?sslmode=disable" {
				t.Fatalf("Start: %q, %v", u, err)
			}
		})
	}
}

// fakeDockerPull puts a fake docker on the PATH until the test ends: the image is not on the machine, the
// first fails pulls print msg, a line at a time, on stderr and exit 1, and the next pull succeeds. It
// returns the file where each docker call adds its arguments.
func fakeDockerPull(t *testing.T, fails int, msg string) string {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "docker.log")
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%[1]s'\ncase \"$1\" in\n"+
		"container) echo 'Error: No such container: bobr-up-test' >&2; exit 1 ;;\n"+
		"image) echo 'Error: No such image' >&2; exit 1 ;;\n"+
		"pull) [ \"$(grep -c '^pull ' '%[1]s')\" -gt %[2]d ] && exit 0; printf '%%s\\n' %[3]s >&2; exit 1 ;;\n"+
		"run) echo id ;;\nport) echo 127.0.0.1:5555 ;;\nexec) exit 0 ;;\nstop) echo \"$2\" ;;\n*) exit 1 ;;\nesac\n",
		logPath, fails, shellWords(strings.Split(msg, "\n")))
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

// shellWords quotes each word for sh, with single quotes.
func shellWords(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

// pullCalls is how many times the fake docker of fakeDockerPull ran docker pull postgresImage.
func pullCalls(t *testing.T, logPath string) int {
	t.Helper()
	calls, _ := os.ReadFile(logPath)
	pulls := 0
	for _, l := range strings.Split(string(calls), "\n") {
		if l == "pull "+postgresImage {
			pulls++
		}
	}
	return pulls
}

// A docker pull that fails, as one Docker Hub answers 504 does, runs again, upPullTries times at most. The
// retry line and the error name the last line docker printed.
func TestDockerPullRetries(t *testing.T) {
	old := upPullPause
	upPullPause = 10 * time.Millisecond
	t.Cleanup(func() { upPullPause = old })
	const msg = "Error response from daemon: Get \"https://registry-1.docker.io/v2/\": net/http: TLS handshake timeout\n" +
		"failed to fetch oauth token: 504 Gateway Timeout"
	for _, tc := range []struct {
		name  string
		fails int // how many pulls fail before one succeeds
		pulls int
		err   bool
	}{
		{"once", 1, 2, false},
		{"always", upPullTries, upPullTries, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := fakeDockerPull(t, tc.fails, msg)
			var stderr bytes.Buffer
			u, err := dockerPostgres{stderr: &stderr}.Start(context.Background(), "bobr-up-test", "bobr-up-test-data", "pw")
			if pulls := pullCalls(t, logPath); pulls != tc.pulls {
				t.Fatalf("docker pull ran %d times, want %d", pulls, tc.pulls)
			}
			retry := "bobr up: docker pull failed (failed to fetch oauth token: 504 Gateway Timeout); trying again in 10ms\n"
			if got := strings.Count(stderr.String(), retry); got != tc.pulls-1 {
				t.Fatalf("stderr has %d retry lines %q, want %d:\n%s", got, retry, tc.pulls-1, &stderr)
			}
			if tc.err {
				if want := "docker pull " + postgresImage + ": failed to fetch oauth token: 504 Gateway Timeout"; err == nil || err.Error() != want {
					t.Fatalf("Start: %q, %v; want the error %q", u, err, want)
				}
				return
			}
			if err != nil || u != "postgres://bobr:pw@127.0.0.1:5555/bobr?sslmode=disable" {
				t.Fatalf("Start: %q, %v", u, err)
			}
		})
	}
}

// A docker pull that fails in a way another try cannot fix returns at once, after one pull, with the last
// line docker printed: the image or the tag is not there, the registry refuses the login or the access, or
// it rate-limits this machine.
func TestDockerPullStopsOnAPermanentFailure(t *testing.T) {
	for _, tc := range []struct{ name, last string }{
		{"manifest unknown", "Error response from daemon: manifest for " + postgresImage + " not found: manifest unknown: manifest unknown"},
		{"denied", "Error response from daemon: pull access denied for postgres, repository does not exist or may require 'docker login': denied: requested access to the resource is denied"},
		{"unauthorized", "Error response from daemon: Head \"https://registry-1.docker.io/v2/library/postgres/manifests/17\": unauthorized: incorrect username or password"},
		{"rate limit", "Error response from daemon: toomanyrequests: You have reached your unauthenticated pull rate limit."},
		{"not found", "Error response from daemon: repository postgres not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last := tc.last
			logPath := fakeDockerPull(t, upPullTries, "a first line docker printed\n"+last)
			var stderr bytes.Buffer
			start := time.Now()
			_, err := dockerPostgres{stderr: &stderr}.Start(context.Background(), "bobr-up-test", "bobr-up-test-data", "pw")
			took := time.Since(start)
			if pulls := pullCalls(t, logPath); pulls != 1 {
				t.Fatalf("docker pull ran %d times in %s, want 1", pulls, took)
			}
			if took >= upPullPause {
				t.Fatalf("Start took %s, as long as a pause between two pulls", took)
			}
			if want := "docker pull " + postgresImage + ": " + last; err == nil || err.Error() != want {
				t.Fatalf("Start: %v; want the error %q", err, want)
			}
			if strings.Contains(stderr.String(), "trying again") {
				t.Fatalf("stderr has a retry line:\n%s", &stderr)
			}
		})
	}
}

// postgresImage is the image the postgres service of compose.yaml pins.
func TestUpImageMatchesCompose(t *testing.T) {
	f, err := os.Open("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	image, inPostgres := "", false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "  postgres:":
			inPostgres = true
		case inPostgres && strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.TrimSpace(line) != "":
			inPostgres = false // the next service
		case inPostgres && strings.HasPrefix(strings.TrimSpace(line), "image:"):
			image = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "image:"))
		}
	}
	if image == "" {
		t.Fatal("compose.yaml has no image: line under the postgres service")
	}
	if image != postgresImage {
		t.Fatalf("postgresImage is %s, but compose.yaml's postgres service runs %s", postgresImage, image)
	}
}

// The bobr binary never links the fake vendor: --fake runs the fakevendor binary.
func TestBinaryHasNoFakeVendor(t *testing.T) {
	cmd := exec.Command(upGoBin(), "list", "-deps", "./cmd/bobr")
	cmd.Dir = upRepoRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps ./cmd/bobr: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(line, "/internal/fakevendor") || strings.Contains(line, "/internal/fakevendor/") {
			t.Errorf("./cmd/bobr depends on %s", line)
		}
	}
}

// Acceptance steps 24 and 25 with real Docker: one container and one volume, removed by their names when
// the test ends.
func TestUpDocker(t *testing.T) {
	if os.Getenv("BOBR_TEST_DOCKER") != "1" {
		t.Skip("BOBR_TEST_DOCKER=1 runs it: it starts a Postgres container")
	}
	fakevendorOnPath(t)
	recordBrowser(t)
	f := newUpFixture(t)
	container, volume := upNames(f.dir)
	t.Cleanup(func() {
		for _, args := range [][]string{{"rm", "-f", container}, {"volume", "rm", volume}} {
			if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
				t.Logf("docker %s: %v %s", strings.Join(args, " "), err, out)
			}
		}
	})
	type upJSON struct {
		URL       string `json:"url"`
		Container string `json:"container"`
		Volume    string `json:"volume"`
		AdminKey  string `json:"admin_key"`
	}
	start := func() (*upRun, upJSON) {
		r := startUp(t, f.vars, f.args("--no-open", "--fake", "--json")...)
		// The first start may pull the image.
		out := r.waitFor(t, `"url"`, 10*time.Minute)
		var got upJSON
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("stdout is not JSON: %v\n%s", err, out)
		}
		if got.Container != container || got.Volume != volume {
			t.Fatalf("container %s and volume %s, want %s and %s", got.Container, got.Volume, container, volume)
		}
		return r, got
	}

	r, got := start()
	if got.AdminKey == "" {
		t.Fatalf("the first start printed no admin key")
	}
	callHello(t, f.base(), got.AdminKey)
	waitCalls(t, f.vars, 1)
	r.stop(t)
	out, err := exec.Command("docker", "container", "inspect", "-f", "{{.State.Running}}", container).Output()
	if err != nil || strings.TrimSpace(string(out)) != "false" {
		t.Fatalf("docker container inspect %s: %q %v, want false", container, out, err)
	}

	r, got = start()
	if got.AdminKey != "" {
		t.Fatalf("the second start printed an admin key")
	}
	waitCalls(t, f.vars, 1)
	r.stop(t)
}

// Acceptance step 26: the registry and the calls of a local start move to another bobr, with the same call
// count and the same cost to the nano-dollar. The other bobr is a second local start on its own folder,
// which gets its own empty database.
func TestMoveToServer(t *testing.T) {
	fakevendorOnPath(t)
	useFakePostgres(t)
	recordBrowser(t)
	local := newUpFixture(t)
	r, out := local.up(t, "--fake")
	key, _ := upKey(t, out)
	for range 3 {
		callHello(t, local.base(), key)
	}
	rows := waitCalls(t, local.vars, 3)
	files := t.TempDir()
	registry, calls := filepath.Join(files, "registry.yaml"), filepath.Join(files, "calls.ndjson")
	if err := os.WriteFile(registry, []byte(upMustCLI(t, local.vars, "export")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(calls, []byte(upMustCLI(t, local.vars, "calls", "export", "--since", "30d")), 0o600); err != nil {
		t.Fatal(err)
	}
	r.stop(t)

	other := newUpFixture(t)
	r, _ = other.up(t)
	upMustCLI(t, other.vars, "apply", registry)
	upMustCLI(t, other.vars, "ledger", "import", calls)
	moved := waitCalls(t, other.vars, 3)
	r.stop(t)

	nanos := func(rows []upCallRow) (n int64) {
		for _, r := range rows {
			n += int64(math.Round(r.CostUSD * 1e9))
		}
		return n
	}
	for _, row := range moved {
		if row.Source != "import" {
			t.Fatalf("a moved row has source %q, want import: %+v", row.Source, moved)
		}
	}
	if a, b := nanos(rows), nanos(moved); a != b || a == 0 {
		t.Fatalf("cost total %d nano-dollars on the local start and %d on the other bobr; want the same, above 0", a, b)
	}
}
