// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestUpPortInUseOnIPv6Loopback turned around: bobr serves 127.0.0.1:PORT alone, as the compose stack publishes
// it, and another process holds [::1]:PORT. localhost resolves to ::1 first on many machines, yet every way the
// CLI reaches http://localhost:PORT reaches bobr and never the other process: bobr init with BOBR_URL, then
// the config file it saved for a catalog command, a local command and bobr mcp, and BOBR_URL with BOBR_KEY.
// bobr sees each request with Host localhost:PORT.
func TestCLILocalhostSkipsIPv6Loopback(t *testing.T) {
	if ln, err := net.Listen("tcp", "[::1]:0"); err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	} else {
		ln.Close()
	}
	srv := servertest.StartEmpty(t)

	// bobr, on 127.0.0.1 alone.
	ln4, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln4.Addr().(*net.TCPAddr).Port)
	var mu sync.Mutex
	var reached []string // Host and Authorization of each request bobr received
	bobr := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reached = append(reached, r.Method+" "+r.URL.Path+" "+r.Host+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		srv.Handler.ServeHTTP(w, r)
	})}
	go func() { _ = bobr.Serve(ln4) }()
	t.Cleanup(func() { _ = bobr.Close() })

	// The other process, on [::1] at the same port.
	ln6, err := net.Listen("tcp", "[::1]:"+port)
	if err != nil {
		t.Fatalf("hold [::1]:%s: %v", port, err)
	}
	var other []string // the connections the other process accepted
	go func() {
		for {
			c, err := ln6.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			other = append(other, c.RemoteAddr().String())
			mu.Unlock()
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = ln6.Close() })

	url := "http://localhost:" + port
	home := t.TempDir()
	stdout, stderr, code := run(map[string]string{"HOME": home, "BOBR_URL": url}, "", "init", "--project", "demo", "--json")
	if code != 0 {
		t.Fatalf("bobr init: exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	var created struct{ Key string }
	if err := json.Unmarshal([]byte(stdout), &created); err != nil || created.Key == "" {
		t.Fatalf("bobr init printed %s: %v", stdout, err)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".config", "bobr", "config.json"))
	if err != nil || !strings.Contains(string(raw), `"url": "`+url+`"`) {
		t.Fatalf("the saved config does not name %s: %s %v", url, raw, err)
	}

	saved := map[string]string{"HOME": home} // BOBR_URL and BOBR_KEY from the saved config
	for _, args := range [][]string{{"status", "--json"}, {"calls", "export"}} {
		if stdout, stderr, code := run(saved, "", args...); code != 0 {
			t.Errorf("bobr %s with the saved config: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, stdout, stderr)
		}
	}
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-agent","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"status","arguments":{}}}` + "\n"
	stdout, stderr, code = run(saved, in, "mcp")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if code != 0 || len(lines) != 2 || !strings.Contains(lines[1], `"isError":false`) {
		t.Errorf("bobr mcp with the saved config: exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	env := map[string]string{"HOME": t.TempDir(), "BOBR_URL": url, "BOBR_KEY": created.Key}
	if stdout, stderr, code := run(env, "", "status", "--json"); code != 0 {
		t.Errorf("bobr status with BOBR_URL and BOBR_KEY: exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(other) != 0 {
		t.Errorf("the other process on [::1]:%s accepted %d connections: %q", port, len(other), other)
	}
	// bobr init, two commands, bobr mcp's tool call and one more command, at least: one request each.
	if len(reached) < 5 {
		t.Errorf("bobr received %d requests, want at least 5: %q", len(reached), reached)
	}
	host := " localhost:" + port + " "
	for i, r := range reached {
		want := host + "Bearer " + created.Key
		if i == 0 {
			want = host // bobr init sends no key
		}
		if !strings.HasSuffix(r, want) {
			t.Errorf("bobr received %q, want it to end with %q", r, want)
		}
	}
}
