// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const chatBody = `{"model":"m-1","messages":[{"role":"user","content":"hi"}]}`

func TestRunMaxInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := run(ctx, []string{"-listen", "127.0.0.1:0", "-max-inflight", "1", "-delay", "300ms"}, pw)
		pw.CloseWithError(err)
		done <- err
	}()
	line, err := bufio.NewReader(pr).ReadString('\n')
	url, ok := strings.CutPrefix(strings.TrimSpace(line), "fake vendor at ")
	if err != nil || !ok {
		t.Fatalf("first line %q, err %v", line, err)
	}

	first := make(chan int, 1)
	go func() {
		resp, err := http.Post(url+"/v1/chat/completions", "application/json", strings.NewReader(chatBody))
		if err != nil {
			first <- 0
			return
		}
		resp.Body.Close()
		first <- resp.StatusCode
	}()
	// Wait until the first request is logged: from then on it is in flight.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first request never arrived")
		}
		resp, err := http.Get(url + "/_fake/requests")
		if err != nil {
			t.Fatal(err)
		}
		var log struct {
			Count int `json:"count"`
		}
		err = json.NewDecoder(resp.Body).Decode(&log)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if log.Count > 0 {
			break
		}
	}
	resp, err := http.Post(url+"/v1/chat/completions", "application/json", strings.NewReader(chatBody))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("second: %d %v", resp.StatusCode, resp.Header)
	}
	if got := <-first; got != 200 {
		t.Fatalf("first: %d", got)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the context ended")
	}
}

func TestRunRefusesBadFlags(t *testing.T) {
	for _, args := range [][]string{{"-delay", "soon"}, {"-max-inflight", "-1"}, {"extra"}} {
		// run serves until ctx ends, so a case that stops failing returns nil after the timeout instead of hanging.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := run(ctx, append(args, "-listen", "127.0.0.1:0"), io.Discard)
		cancel()
		if err == nil {
			t.Fatalf("%q: no error", args)
		}
	}
}

// POST /_fake/reset brings back the -delay default the command started with.
func TestRunResetKeepsDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := run(ctx, []string{"-listen", "127.0.0.1:0", "-delay", "300ms"}, pw)
		pw.CloseWithError(err)
		done <- err
	}()
	line, err := bufio.NewReader(pr).ReadString('\n')
	url, ok := strings.CutPrefix(strings.TrimSpace(line), "fake vendor at ")
	if err != nil || !ok {
		t.Fatalf("first line %q, err %v", line, err)
	}
	resp, err := http.Post(url+"/_fake/reset", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	start := time.Now()
	resp, err = http.Post(url+"/v1/chat/completions", "application/json", strings.NewReader(chatBody))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if took := time.Since(start); resp.StatusCode != 200 || took < 300*time.Millisecond {
		t.Fatalf("after a reset: %d in %v, want 200 after the 300ms -delay", resp.StatusCode, took)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the context ended")
	}
}

func TestRunKeysAndRules(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.json")
	rules := `[{"model": "judge-1", "text": "{\"choice\": \"yes\"}"}, {"text": "from the file"}]`
	if err := os.WriteFile(file, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := run(ctx, []string{"-listen", "127.0.0.1:0", "-key", "sk-a", "-keys", "tk-1", "-rules", file}, pw)
		pw.CloseWithError(err)
		done <- err
	}()
	line, err := bufio.NewReader(pr).ReadString('\n')
	url, ok := strings.CutPrefix(strings.TrimSpace(line), "fake vendor at ")
	if err != nil || !ok {
		t.Fatalf("first line %q, err %v", line, err)
	}

	chat := func(key, model string) (int, string) {
		req, _ := http.NewRequest("POST", url+"/v1/chat/completions",
			strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Choices) != 1 {
			return resp.StatusCode, ""
		}
		return resp.StatusCode, out.Choices[0].Message.Content
	}
	for _, c := range []struct{ key, model, text string }{
		{"tk-1", "judge-1", `{"choice": "yes"}`},
		{"tk-1", "small-2", "from the file"},
		{"sk-a", "small-2", "from the file"},
	} {
		if status, text := chat(c.key, c.model); status != 200 || text != c.text {
			t.Fatalf("%s %s: %d %q, want %q", c.key, c.model, status, text, c.text)
		}
	}
	if status, _ := chat("tk-2", "small-2"); status != 401 {
		t.Fatalf("tk-2: %d", status)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the context ended")
	}
}

func TestRunRefusesABadRulesFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(file, []byte(`[{"count": 2}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-rules", file}, {"-rules", file + ".missing"}, {"-seed", "x"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // as in TestRunRefusesBadFlags
		err := run(ctx, append(args, "-listen", "127.0.0.1:0"), io.Discard)
		cancel()
		if err == nil {
			t.Fatalf("%q: no error", args)
		}
	}
}

func TestErrorLine(t *testing.T) {
	// The package's own errors already start with "fakevendor: ".
	err := run(context.Background(), []string{"-listen", "127.0.0.1:0", "-cache", "sometimes"}, io.Discard)
	if err == nil {
		t.Fatal("no error")
	}
	if got, want := errorLine(err), `fakevendor: cache mode must be auto or breakpoints, got "sometimes"`; got != want {
		t.Errorf("errorLine %q, want %q", got, want)
	}
	if got, want := errorLine(errors.New(`unexpected argument "x"`)), `fakevendor: unexpected argument "x"`; got != want {
		t.Errorf("errorLine %q, want %q", got, want)
	}
}
