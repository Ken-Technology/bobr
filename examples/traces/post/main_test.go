// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fixture = "../agent-run.json"

// t0 is the fixture's earliest start, 2026-01-01T00:00:00Z.
const t0 = int64(1767225600000000000)

type received struct {
	path, auth, contentType string
	body                    []byte
}

// server records what it receives and answers 200.
func server(t *testing.T) (*httptest.Server, *received) {
	t.Helper()
	got := &received{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.auth, got.contentType = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		got.body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// times lists the body's times by key, in the order the spans and events come.
func times(t *testing.T, body []byte) map[string][]int64 {
	t.Helper()
	var doc struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					Start  string `json:"startTimeUnixNano"`
					End    string `json:"endTimeUnixNano"`
					Events []struct {
						At string `json:"timeUnixNano"`
					} `json:"events"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	out := map[string][]int64{}
	add := func(k, v string) {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t.Fatalf("%s %q: %v", k, v, err)
		}
		out[k] = append(out[k], n)
	}
	for _, sp := range doc.ResourceSpans[0].ScopeSpans[0].Spans {
		add("start", sp.Start)
		add("end", sp.End)
		for _, e := range sp.Events {
			add("event", e.At)
		}
	}
	return out
}

func post(t *testing.T, srv *httptest.Server, now time.Time, args ...string) (int, string) {
	t.Helper()
	env := map[string]string{"BOBR_URL": srv.URL + "/", "CALL_KEY": "k"}
	var stdout, stderr bytes.Buffer
	code := run(args, func(k string) string { return env[k] }, now, srv.Client(), &stdout, &stderr)
	return code, stdout.String() + stderr.String()
}

// Every time moves by the same amount, so the first start is now (or now minus --shift).
func TestPostShifts(t *testing.T) {
	srv, got := server(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	if code, out := post(t, srv, now, fixture); code != 0 || !strings.HasPrefix(out, "200 OK\n{}") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got.path != "/otlp/v1/traces" || got.auth != "Bearer k" || got.contentType != "application/json" {
		t.Fatalf("received %s, %q, %q", got.path, got.auth, got.contentType)
	}
	original, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	before, after := times(t, original), times(t, got.body)
	by := now.UnixNano() - t0
	if after["start"][0] != now.UnixNano() || len(after["start"]) != 6 || len(after["event"]) != 2 {
		t.Fatalf("times %v", after)
	}
	for k, list := range before {
		for i, n := range list {
			if after[k][i] != n+by {
				t.Errorf("%s %d: %d, want %d", k, i, after[k][i], n+by)
			}
		}
	}

	// Flags after or before FILE; a shift in days; Basic auth; another path.
	if code, out := post(t, srv, now, "--shift", "100d", fixture, "--basic", "--path=/api/public/otel/v1/traces"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if first := times(t, got.body)["start"][0]; first != now.Add(-100*24*time.Hour).UnixNano() {
		t.Fatalf("first start %d, want 100 days before now", first)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-any:k")); got.auth != want || got.path != "/api/public/otel/v1/traces" {
		t.Fatalf("received %s, %q", got.path, got.auth)
	}
	if code, _ := post(t, srv, now, fixture, "--shift", "36h"); code != 0 || times(t, got.body)["start"][0] != now.Add(-36*time.Hour).UnixNano() {
		t.Fatalf("--shift 36h: exit %d", code)
	}
}

// Another answer than 2xx exits 1.
func TestPostRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"no"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	if code, out := post(t, srv, time.Now(), fixture); code != 1 || !strings.Contains(out, "401 Unauthorized") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// No file, a bad flag or no CALL_KEY: exit 2 with the usage.
func TestPostUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	env := func(k string) string { return map[string]string{"CALL_KEY": "k"}[k] }
	for _, args := range [][]string{nil, {"--basic"}, {fixture, "--shift"}, {fixture, "--shift", "soon"}, {fixture, "--x"}, {fixture, fixture}} {
		stderr.Reset()
		if code := run(args, env, time.Now(), http.DefaultClient, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), usage) {
			t.Errorf("%q: exit %d, %s", args, code, stderr.String())
		}
	}
	if code := run([]string{fixture}, func(string) string { return "" }, time.Now(), http.DefaultClient, &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "CALL_KEY") {
		t.Errorf("no CALL_KEY: exit %d, %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout: %s", stdout.String())
	}
}
