// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skilltrial

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// defaultDatabaseURL is the test Postgres make test-db starts, when BOBR_TEST_DATABASE_URL is not set.
const defaultDatabaseURL = "postgres://postgres:bobr@127.0.0.1:54329/postgres?sslmode=disable"

// Stack is a running demo stack: bobr with the demo data, and the fake vendor it calls.
type Stack struct {
	URL      string // the bobr server, http://127.0.0.1:<port>
	FakeURL  string // the fake vendor's root URL
	AdminKey string // project demo's admin key
	Log      string // the file the server's stderr goes to, which the no-admin check reads
	stops    []func()
}

// Stop stops what the stack started, the last first: the processes by the PIDs it started, then the
// database it made. It is safe to call twice.
func (s *Stack) Stop() {
	for i := len(s.stops) - 1; i >= 0; i-- {
		s.stops[i]()
	}
	s.stops = nil
}

// bootStack does what make docs-test does for a page (internal/doctest), in the same order with the same
// environment: a new database on the test Postgres (BOBR_TEST_DATABASE_URL), the fake vendor with the demo
// rules, bin/bobr serve on it, and examples/demo/setup.sh, which makes project demo and its registry. Logs
// go to <out>/fakevendor.log and <out>/bobr.log, the admin key to <out>/demo/admin.key.
func bootStack(ctx context.Context, root, out string) (_ *Stack, err error) {
	st := &Stack{Log: filepath.Join(out, "bobr.log")}
	defer func() {
		if err != nil {
			st.Stop()
		}
	}()
	home := filepath.Join(out, "home")
	demo := filepath.Join(out, "demo")
	for _, d := range []string{home, demo} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	dbURL, drop, err := createDatabase(ctx)
	if err != nil {
		return nil, err
	}
	st.stops = append(st.stops, drop)
	base := baseEnv(os.Environ())
	path := binPath(root)

	fake, err := startProc(root, filepath.Join(root, "bin", "fakevendor"), filepath.Join(out, "fakevendor.log"), base,
		"-listen", "127.0.0.1:0", "-key", "sk-demo", "-rules", "examples/demo/fake-rules.json")
	if err != nil {
		return nil, fmt.Errorf("start the fake vendor: %v", err)
	}
	st.stops = append(st.stops, fake.stop)
	if st.FakeURL, err = fake.waitURL(); err != nil {
		return nil, err
	}

	port, err := freePort()
	if err != nil {
		return nil, err
	}
	st.URL = "http://127.0.0.1:" + port
	token := randomHex(24)
	bobr, err := startProc(root, filepath.Join(root, "bin", "bobr"), st.Log, withEnv(base, map[string]string{
		"BOBR_DATABASE_URL":    dbURL,
		"BOBR_MASTER_KEY":      base64.StdEncoding.EncodeToString(randomBytes(32)),
		"BOBR_LISTEN":          "127.0.0.1:" + port,
		"BOBR_BOOTSTRAP_TOKEN": token,
		"HOME":                 home,
		"BOBR_LEDGER_SPILL":    filepath.Join(out, "spill"),
	}), "serve")
	if err != nil {
		return nil, fmt.Errorf("start bobr: %v", err)
	}
	st.stops = append(st.stops, bobr.stop)
	if err := bobr.waitHealthy(st.URL); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, blockTimeout)
	defer cancel()
	setup := exec.CommandContext(ctx, "sh", "examples/demo/setup.sh")
	setup.Dir = root
	setup.Env = withEnv(base, map[string]string{
		"BOBR_URL": st.URL, "BOBR_FAKE_URL": st.FakeURL, "BOBR_DEMO_DIR": demo,
		"BOBR_BOOTSTRAP_TOKEN": token, "HOME": home, "PATH": path,
	})
	if out, err := setup.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("examples/demo/setup.sh: %v:%s", err, tail(string(out), 20))
	}
	key, err := os.ReadFile(filepath.Join(demo, "admin.key"))
	if err != nil {
		return nil, fmt.Errorf("examples/demo/setup.sh wrote no admin key: %v", err)
	}
	st.AdminKey = strings.TrimSpace(string(key))
	return st, nil
}

// createDatabase makes an empty database on the test Postgres, named like internal/testdb's so that its
// sweep drops one a killed run left behind, and returns its URL and a func that drops it.
func createDatabase(ctx context.Context) (string, func(), error) {
	admin := os.Getenv("BOBR_TEST_DATABASE_URL")
	if admin == "" {
		admin = defaultDatabaseURL
	}
	au, err := url.Parse(admin)
	if err != nil {
		return "", nil, fmt.Errorf("BOBR_TEST_DATABASE_URL: %v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(cctx, admin)
	if err != nil {
		return "", nil, fmt.Errorf("the test Postgres does not answer at %s (run make test-db): %v", au.Redacted(), err)
	}
	defer conn.Close(context.Background())
	name := fmt.Sprintf("bobr_t_%d_%s", time.Now().Unix(), randomHex(4))
	if _, err := conn.Exec(cctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return "", nil, fmt.Errorf("create database %s: %v", name, err)
	}
	drop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, admin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "skilltrial: drop database %s: %v\n", name, err)
			return
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			fmt.Fprintf(os.Stderr, "skilltrial: drop database %s: %v\n", name, err)
		}
	}
	au.Path = "/" + name
	return au.String(), drop, nil
}

// proc is a process the stack started, with its output in a log file.
type proc struct {
	name   string
	cmd    *exec.Cmd
	log    string
	exited chan struct{}
}

func startProc(dir, bin, logPath string, env []string, args ...string) (*proc, error) {
	f, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	p := &proc{name: filepath.Base(bin), cmd: exec.Command(bin, args...), log: logPath, exited: make(chan struct{})}
	p.cmd.Dir, p.cmd.Env = dir, env
	p.cmd.Stdout, p.cmd.Stderr = f, f
	if err := p.cmd.Start(); err != nil {
		f.Close()
		return nil, err
	}
	go func() {
		_ = p.cmd.Wait()
		f.Close()
		close(p.exited)
	}()
	return p, nil
}

// stop sends SIGTERM to the process this stack started, and SIGKILL when it has not exited 30 seconds later.
func (p *proc) stop() {
	select {
	case <-p.exited:
		return
	default:
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
		return
	case <-time.After(30 * time.Second):
	}
	_ = p.cmd.Process.Kill()
	<-p.exited
}

// waitURL waits up to 10 seconds for the fake vendor's "fake vendor at <URL>" line and returns the URL.
func (p *proc) waitURL() (string, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		if f, err := os.Open(p.log); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				if u, ok := strings.CutPrefix(sc.Text(), "fake vendor at "); ok {
					f.Close()
					return strings.TrimSpace(u), nil
				}
			}
			f.Close()
		}
		select {
		case <-p.exited:
			return "", fmt.Errorf("%s exited before it printed its URL; see %s", p.name, p.log)
		default:
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("%s printed no URL within 10 seconds; see %s", p.name, p.log)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitHealthy waits up to 30 seconds for GET <url>/healthz to answer 200.
func (p *proc) waitHealthy(u string) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := client.Get(u + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = errors.New(resp.Status)
		}
		select {
		case <-p.exited:
			return fmt.Errorf("%s exited before GET /healthz answered 200; see %s", p.name, p.log)
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: GET %s/healthz did not answer 200 within 30 seconds (last: %v); see %s", p.name, u, err, p.log)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// freePort is a loopback port nothing listens on at the moment.
func freePort() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	return b
}

func randomHex(n int) string { return hex.EncodeToString(randomBytes(n)) }
