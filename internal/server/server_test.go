// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestServeMigratesServesAndStops(t *testing.T) {
	dbURL := testdb.NewEmpty(t)
	listen := freePort(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	cfg := config.Config{DatabaseURL: dbURL, Listen: listen, MasterKey: key, LogLevel: "info",
		OIDCIssuer: "https://id.example.com", OIDCClientID: "bobr", PublicURL: "https://bobr.example.com"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	logs := &syncBuffer{}
	go func() { done <- server.Serve(ctx, cfg, slog.New(slog.NewTextHandler(logs, nil)), "test") }()

	var body string
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + listen + "/healthz")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				body = strings.TrimSpace(string(b))
				break
			}
		}
		select {
		case err := <-done:
			t.Fatalf("Serve returned early: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /healthz did not answer 200 within 5 seconds: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if body != `{"ok":true,"sign_in":"oidc"}` {
		t.Fatalf("healthz = %s", body)
	}
	// Sign-in is on and no project has members: the log says what to run.
	if out := logs.String(); !strings.Contains(out, "no project has members, so nobody can sign in") ||
		!strings.Contains(out, "bobr member set <email or @domain> --role admin") {
		t.Fatalf("no warning about members:\n%s", out)
	}

	conn, err := pgx.Connect(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	rows, _ := conn.Query(context.Background(), `SELECT version FROM schema_migrations ORDER BY version`)
	versions, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil || !slices.Equal(versions, []int32{1, 2, 3, 4, 5, 100, 101, 102, 300, 400, 401, 402, 500, 501, 502, 503, 504, 505, 600, 606, 609, 610, 700, 800, 900, 901, 902, 903, 904, 905, 1000, 1001, 1011, 1012, 1020, 1021, 1022, 1100, 1101, 1102, 1103, 1104, 1105, 1120, 1140, 1180, 1190, 1200, 1210, 1220}) {
		t.Fatalf("schema_migrations: %v %v", versions, err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil", err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("Serve did not return within 12 seconds of the cancel")
	}
}

// serveSlice runs Serve on a fresh database with the slice registered against a fake vendor: project demo,
// vendor fake-a with its key, model small-1, operation support.reply. It returns the server's address, the
// admin key, the database URL, the function that stops the server (the SIGTERM of `bobr serve`) and the
// channel Serve's result arrives on.
func serveSlice(t *testing.T, fv *fakevendor.Vendor, shutdown time.Duration) (base, key, dbURL string, stop context.CancelFunc, done chan error) {
	t.Helper()
	dbURL = testdb.NewEmpty(t)
	listen := freePort(t)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	cfg := config.Config{DatabaseURL: dbURL, Listen: listen, MasterKey: master, LogLevel: "info", ShutdownTimeout: shutdown}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	done = make(chan error, 1)
	go func() { done <- server.Serve(ctx, cfg, slog.New(slog.DiscardHandler), "test") }()
	base = "http://" + listen

	do := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("X-Bobr-Reason", "test")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if status, _ := do("GET", "/healthz", ""); status == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("bobr did not come up within 10 seconds")
		}
		time.Sleep(50 * time.Millisecond)
	}
	status, body := do("POST", "/admin/v1/projects", `{"name":"demo"}`)
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || status != 201 {
		t.Fatalf("create project: %d %s", status, body)
	}
	key = created.Key
	for _, w := range [][3]string{
		{"PUT", "/admin/v1/objects/vendor/fake-a", `{"spec":{"adapter":"openai","base_url":"` + fv.URL + `/v1","key_ref":"fake-a"}}`},
		{"PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-fake-a"}`},
		{"PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}}`},
		{"PUT", "/admin/v1/objects/group/support", `{"spec":{}}`},
		{"PUT", "/admin/v1/objects/operation/support.reply", `{"spec":{"group":"support","type":"chat","settings":{"model":"small-1"}}}`},
	} {
		if status, body := do(w[0], w[1], w[2]); status != 200 && status != 204 {
			t.Fatalf("%s %s: %d %s", w[0], w[1], status, body)
		}
	}
	return base, key, dbURL, stop, done
}

// slowCall starts one chat call that the fake vendor answers after delay, and returns once the vendor has
// the request, with the channel the call's HTTP status arrives on (0 when the connection was cut).
func slowCall(t *testing.T, fv *fakevendor.Vendor, base, key string, delay time.Duration) chan int {
	t.Helper()
	fv.Script(fakevendor.Reply{Delay: delay})
	status := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest("POST", base+"/v1/chat/completions", strings.NewReader(`{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Bobr-Operation", "support.reply")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			status <- 0
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(fv.Requests()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the call did not reach the vendor within 5 seconds")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return status
}

// ledgerRows returns status and error_kind of every row in the calls table.
func ledgerRows(t *testing.T, dbURL string) []string {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	rows, _ := conn.Query(context.Background(), `SELECT status || ' ' || error_kind FROM calls ORDER BY started_at`)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A stop lets a call in flight finish: the caller gets its answer and the ledger its row.
func TestStopLetsACallInFlightFinish(t *testing.T) {
	fv := fakevendor.Start(t)
	base, key, dbURL, stop, done := serveSlice(t, fv, 30*time.Second)
	status := slowCall(t, fv, base, key, 1500*time.Millisecond)
	stop()
	select {
	case got := <-status:
		if got != 200 {
			t.Fatalf("the call in flight answered %d, want 200", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call in flight got no answer")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return")
	}
	if rows := ledgerRows(t, dbURL); len(rows) != 1 || strings.TrimSpace(rows[0]) != "ok" {
		t.Fatalf("ledger rows = %q", rows)
	}
	// A new call is not accepted once the stop has begun.
	if _, err := http.Get(base + "/healthz"); err == nil {
		t.Fatal("the stopped server still answers")
	}
}

// A call that outlasts BOBR_SHUTDOWN_TIMEOUT is cut off, and its row is written all the same: the
// ledger and the database close only after the handler has recorded it.
func TestStopCutsACallOffButKeepsItsRow(t *testing.T) {
	fv := fakevendor.Start(t)
	base, key, dbURL, stop, done := serveSlice(t, fv, 200*time.Millisecond)
	status := slowCall(t, fv, base, key, 20*time.Second)
	stop()
	select {
	case got := <-status:
		if got != 0 {
			t.Fatalf("the cut call answered %d", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call was not cut off")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Serve did not return")
	}
	if rows := ledgerRows(t, dbURL); len(rows) != 1 || rows[0] != "error canceled" {
		t.Fatalf("ledger rows = %q", rows)
	}
}

func TestServeRefusesABadDatabaseURL(t *testing.T) {
	cfg := config.Config{DatabaseURL: "postgres://%zz", Listen: "127.0.0.1:0", MasterKey: make([]byte, 32)}
	start := time.Now()
	if err := server.Serve(context.Background(), cfg, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Fatal("Serve with a bad database URL returned nil")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("Serve retried a database URL that does not parse")
	}
}

// ServeOn closes the caller's listeners when it returns early, so a start that failed leaves the port free.
func TestServeOnClosesItsListenersOnFailure(t *testing.T) {
	var lns []net.Listener
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		lns = append(lns, ln)
	}
	cfg := config.Config{DatabaseURL: "postgres://%zz", Listen: "127.0.0.1:0", MasterKey: make([]byte, 32)}
	if err := server.ServeOn(context.Background(), cfg, lns, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Fatal("ServeOn with a bad database URL returned nil")
	}
	for _, ln := range lns {
		again, err := net.Listen("tcp", ln.Addr().String())
		if err != nil {
			t.Fatalf("%s is still held after ServeOn returned: %v", ln.Addr(), err)
		}
		again.Close()
	}
}

func TestServeStopsRetryingOnCancel(t *testing.T) {
	// Nothing listens on this port, so the database refuses connections.
	cfg := config.Config{DatabaseURL: "postgres://postgres:x@" + freePort(t) + "/postgres?sslmode=disable",
		Listen: "127.0.0.1:0", MasterKey: make([]byte, 32)}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := server.Serve(ctx, cfg, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Fatal("Serve with no database returned nil")
	}
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Fatalf("Serve returned after %v; want it to retry, then stop soon after the cancel", d)
	}
}

// A second process started on a port that is taken fails before it builds its ledger writer, so it never
// takes the spill file of the process that holds the port.
func TestLedgerSpillUntouchedWhenListenFails(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	spill := filepath.Join(t.TempDir(), "spill.ndjson")
	line := `{"id":"01900000-0000-7000-8000-000000000001","call_id":"01900000-0000-7000-8000-000000000001",` +
		`"attempt":1,"project":"ledger-listen","status":"ok","cost_source":"none","source":"gateway"}` + "\n"
	if err := os.WriteFile(spill, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	cfg := config.Config{DatabaseURL: testdb.NewEmpty(t), Listen: held.Addr().String(), MasterKey: key, LogLevel: "info", LedgerSpill: spill}
	if err := server.Serve(context.Background(), cfg, slog.New(slog.DiscardHandler), "test"); err == nil {
		t.Fatal("Serve on a port that is taken returned nil")
	}
	time.Sleep(300 * time.Millisecond) // a writer built anyway would replay the file at once
	if b, err := os.ReadFile(spill); err != nil || string(b) != line {
		t.Fatalf("spill file %q, %v after a start that failed; want it untouched", b, err)
	}
}
