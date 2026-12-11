// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package servertest boots bobr in-process on a fresh test database, for tests.
package servertest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// Server is bobr running in-process behind an httptest server.
type Server struct {
	URL      string            // "http://127.0.0.1:<port>", no trailing slash
	Project  string            // "demo"; "" from StartEmpty
	AdminKey string            // the admin key of project demo; "" from StartEmpty
	Home     string            // HOME for CLI runs (a temp folder); `bobr init` writes .config/bobr/config.json under it
	Env      map[string]string // what a CLI run sees: BOBR_URL, HOME, and BOBR_KEY after Start. Set BOBR_KEY to act as another key
	Store    *store.PG
	Parts    api.Parts    // the parts the handler runs with, after the tweaks
	Handler  http.Handler // bobr's handler, which URL serves, for a test that serves it on a listener of its own
	API      *api.API     // the API the handler serves, for tests that call it

	masterKey []byte       // the master key StartEmpty built with, for Second (second.go)
	rounds    *stateRounds // the budget state job's rounds, for WaitBudgetState (budget_state.go)
}

// StartEmpty boots bobr in-process on testdb.Store(t) with a random master key, the registry poll running,
// behind an httptest server, and stops it all when the test ends. No project exists yet. After the tweaks it
// wraps the job budget.state, for WaitBudgetState. Logs go nowhere unless BOBR_TEST_LOG is set, then to stderr.
// No test reaches the internet: the catalog is offline (BOBR_CATALOG_OFFLINE) and the server runs no catalog.fetch
// job, so a test that lives past a minute fetches nothing; one that needs a round calls the catalog's FetchDue.
func StartEmpty(t testing.TB, tweaks ...func(*api.Parts)) *Server {
	t.Helper()
	return startEmpty(t, false, tweaks)
}

// startEmpty is StartEmpty; keepLog keeps the log as StartKeepingLog says.
func startEmpty(t testing.TB, keepLog bool, tweaks []func(*api.Parts)) *Server {
	t.Helper()
	log := withCaptured(testLog(t, keepLog)) // first: its cleanup then runs after the server has stopped
	st := testdb.Store(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	rounds := &stateRounds{}
	srv, err := server.Build(testConfig(key), st, log, "test", serverTweaks(tweaks, rounds)...)
	if err != nil {
		t.Fatalf("servertest: build: %v", err)
	}
	stop := srv.Background(context.Background())
	hs := httptest.NewServer(srv.Handler)
	t.Cleanup(func() {
		hs.Close()
		stop()
	})
	home := t.TempDir()
	return &Server{
		URL:     hs.URL,
		Home:    home,
		Env:     map[string]string{"BOBR_URL": hs.URL, "HOME": home},
		Store:   st,
		Parts:   srv.Parts,
		Handler: srv.Handler,
		API:     srv.API,

		masterKey: key,
		rounds:    rounds,
	}
}

// testConfig is the config of a test server: its catalog never fetches a public source.
func testConfig(masterKey []byte) config.Config {
	return config.Config{MasterKey: masterKey, Listen: "127.0.0.1:0", LogLevel: "info", CatalogOffline: true}
}

// serverTweaks is the tweaks a test server builds with: no catalog.fetch job first, then the test's tweaks, then
// rounds.watch last.
func serverTweaks(tweaks []func(*api.Parts), rounds *stateRounds) []func(*api.Parts) {
	noFetch := func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(slices.Clone(p.Jobs), func(j api.Job) bool { return j.Name == "catalog.fetch" })
	}
	return append(append([]func(*api.Parts){noFetch}, tweaks...), rounds.watch)
}

// Start is StartEmpty, then POST /admin/v1/projects {"name":"demo"}. It fills Project and AdminKey and sets Env["BOBR_KEY"].
func Start(t testing.TB, tweaks ...func(*api.Parts)) *Server {
	t.Helper()
	return createDemo(t, StartEmpty(t, tweaks...))
}

// StartKeepingLog is Start with bobr's log kept for a failure. Unless BOBR_TEST_LOG sends it to stderr, the log
// goes to a file in a temp dir, and when the test has failed by its end, the file's last LogTail lines go to
// the test's output. A test that passes prints nothing more.
func StartKeepingLog(t testing.TB, tweaks ...func(*api.Parts)) *Server {
	t.Helper()
	return createDemo(t, startEmpty(t, true, tweaks))
}

// LogTail is how many of the log's last lines StartKeepingLog prints when a test fails.
const LogTail = 200

// testLog is the log of a server under t: JSON at debug level to stderr when BOBR_TEST_LOG is set; else, with
// keep, to a file whose last LogTail lines t logs at its end when it has failed; else nowhere.
func testLog(t testing.TB, keep bool) *slog.Logger {
	t.Helper()
	debug := &slog.HandlerOptions{Level: slog.LevelDebug}
	switch {
	case os.Getenv("BOBR_TEST_LOG") != "":
		return slog.New(slog.NewJSONHandler(os.Stderr, debug))
	case !keep:
		return slog.New(slog.DiscardHandler)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "bobr.log"))
	if err != nil {
		t.Fatalf("servertest: the log file: %v", err)
	}
	t.Cleanup(func() {
		_ = f.Close()
		if !t.Failed() {
			return
		}
		b, err := os.ReadFile(f.Name())
		if err != nil || len(b) == 0 {
			t.Logf("bobr's log is empty (%v)", err)
			return
		}
		lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		from := max(0, len(lines)-LogTail)
		t.Logf("bobr's log, lines %d to %d:\n%s", from+1, len(lines), strings.Join(lines[from:], "\n"))
	})
	return slog.New(slog.NewJSONHandler(f, debug))
}

// createDemo creates project demo on s: POST /admin/v1/projects {"name":"demo"}.
func createDemo(t testing.TB, s *Server) *Server {
	t.Helper()
	auth := ""
	if s.Parts.BootstrapToken != "" {
		auth = "Bearer " + s.Parts.BootstrapToken
	}
	resp, body := s.Do(t, "POST", "/admin/v1/projects", `{"name":"demo"}`, "Authorization", auth)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("servertest: create project demo: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Project string `json:"project"`
		Key     string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("servertest: create project demo: %v: %s", err, body)
	}
	s.Project, s.AdminKey = out.Project, out.Key
	s.Env["BOBR_KEY"] = out.Key
	return s
}

// Do sends one request with Authorization: Bearer s.AdminKey and returns the response and its read body.
// header is name, value pairs; a pair for Authorization replaces the key, and an empty value drops it.
func (s *Server) Do(t testing.TB, method, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	s.Settle(t)
	if len(header)%2 != 0 {
		t.Fatalf("servertest: Do takes header name, value pairs; got %d strings", len(header))
	}
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, s.URL+path, rd)
	if err != nil {
		t.Fatalf("servertest: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.AdminKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.AdminKey)
	}
	for i := 0; i < len(header); i += 2 {
		if header[i+1] == "" {
			req.Header.Del(header[i])
		} else {
			req.Header.Set(header[i], header[i+1])
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("servertest: %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("servertest: %s %s: read body: %v", method, path, err)
	}
	return resp, b
}
