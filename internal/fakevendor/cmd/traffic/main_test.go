// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// answering is an httptest server that answers every request with status and {}, and counts them.
func answering(t *testing.T, status int) (*httptest.Server, *atomic.Int64) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func runArgs(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunPrintsSummary(t *testing.T) {
	const key = "sk-test-traffic-cmd"
	ok, okCount := answering(t, http.StatusOK)
	code, out, errOut := runArgs("--gateway", ok.URL, "--key", key, "--op", "support.reply", "--calls", "5",
		"--static-tokens", "20", "--dynamic-tokens", "5")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q, want 0 and nothing", code, errOut)
	}
	if !regexp.MustCompile(`^traffic: 5 calls in \d+\.\ds \(\d+\.\d a second\)\n  200: 5\n$`).MatchString(out) {
		t.Errorf("stdout %q, want the summary of 5 calls answered 200", out)
	}
	if okCount.Load() != 5 {
		t.Errorf("the gateway got %d calls, want 5", okCount.Load())
	}
	if strings.Contains(out+errOut, key) {
		t.Errorf("the output shows the key")
	}

	failing, _ := answering(t, http.StatusInternalServerError)
	code, out, _ = runArgs("--gateway", failing.URL, "--key", key, "--op", "support.reply", "--calls", "3", "--parallel", "2")
	if code != 1 || !strings.Contains(out, "\n  500: 3\n") {
		t.Errorf("exit %d, stdout %q, want 1 and 3 answered 500", code, out)
	}

	code, out, errOut = runArgs("--gateway", ok.URL, "--key", key, "--op", "support.reply", "--calls", "-1")
	if code != 2 || errOut != "traffic: --calls must be at least 1\n" || out != "" {
		t.Errorf("exit %d, stdout %q, stderr %q, want 2 and the check's message", code, out, errOut)
	}
	if okCount.Load() != 5 {
		t.Errorf("a run with --calls -1 sent calls")
	}
}

func TestRunUsageErrors(t *testing.T) {
	code, _, errOut := runArgs("--no-such-flag")
	if code != 2 || !strings.HasPrefix(errOut, "traffic: flag provided but not defined: -no-such-flag\n") {
		t.Errorf("exit %d, stderr %q, want 2 and the flag error", code, errOut)
	}
	code, _, errOut = runArgs("--op", "support.reply", "extra")
	if code != 2 || errOut != "traffic: unexpected argument \"extra\"\n" {
		t.Errorf("exit %d, stderr %q, want 2 for an extra argument", code, errOut)
	}
	t.Setenv("BOBR_KEY", "")
	code, _, errOut = runArgs("--op", "support.reply")
	if code != 2 || errOut != "traffic: --key is required\n" {
		t.Errorf("exit %d, stderr %q, want 2 with no key", code, errOut)
	}
}

func TestRunKeyFromEnvironment(t *testing.T) {
	const key = "sk-test-traffic-env"
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BOBR_KEY", key)
	code, out, errOut := runArgs("--gateway", srv.URL, "--op", "support.reply", "--calls", "1")
	if code != 0 || auth.Load() != "Bearer "+key {
		t.Errorf("exit %d, Authorization %v, want 0 and the key from BOBR_KEY", code, auth.Load())
	}
	if strings.Contains(out+errOut, key) {
		t.Errorf("the output shows the key")
	}
}

func TestRunHelp(t *testing.T) {
	t.Setenv("BOBR_KEY", "sk-test-traffic-help")
	code, out, errOut := runArgs("--help")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q, want 0 and nothing", code, errOut)
	}
	for _, want := range []string{"usage: traffic --gateway URL", "  --gateway string", "  --gap duration", "  --fresh\n",
		"(default http://127.0.0.1:8080)", "(default: $BOBR_KEY)"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sk-test-traffic-help") {
		t.Errorf("the help shows the key")
	}
}
