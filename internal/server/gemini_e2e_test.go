// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// gemChat sends one OpenAI-format chat call to operation op and returns the answer's text.
func gemChat(t *testing.T, srv *servertest.Server, op string) (*http.Response, string) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"x","messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, op)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d: %s", op, resp.StatusCode, body)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) != 1 {
		t.Fatalf("%s: %v: %s", op, err, body)
	}
	return resp, out.Choices[0].Message.Content
}

// gemPaths lists the method and path of each request the fake got, for a failure message.
func gemPaths(reqs []fakevendor.Request) string {
	out := make([]string, len(reqs))
	for i, q := range reqs {
		out[i] = q.Method + " " + q.Path
	}
	return strings.Join(out, ", ")
}

// gemRows returns the ledger rows of operation op, by attempt.
func gemRows(t *testing.T, srv *servertest.Server, op string) []core.CallRow {
	t.Helper()
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{Operation: op})
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(rows, func(a, b core.CallRow) int { return a.Attempt - b.Attempt })
	return rows
}

// Acceptance step 21: an AI Studio vendor, a model with thinking budgets, and an operation that asks for medium.
func TestGeminiEndToEnd(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = "k-g"
	srv := servertest.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-g", "--adapter", "gemini", "--base-url", fake.URL+"/v1beta")
	srv.MustCLI(t, "vendor", "key", "set", "fake-g", "--value", "k-g")
	srv.MustCLI(t, "model", "add", "flash-x", "--tier", "fake-g=gemini-2.5-flash", "--price-input", "0.3", "--price-output", "2.5",
		"--thinking-levels", "low,medium,high", "--thinking-budgets", "low=1024,medium=8192,high=24576")
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.gem", "--group", "support", "--model", "flash-x", "--thinking", "medium")

	resp, text := gemChat(t, srv, "support.gem")
	if text != "hello" || resp.Header.Get(core.HeaderVendor) != "fake-g" {
		t.Fatalf("answer %q from vendor %q", text, resp.Header.Get(core.HeaderVendor))
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the fake got %d requests, want 1: %s", len(reqs), gemPaths(reqs))
	}
	got := reqs[0]
	if got.Path != "/v1beta/models/gemini-2.5-flash:generateContent" || got.Header.Get("x-goog-api-key") != "k-g" ||
		got.Header.Get("Authorization") != "" || got.Query != "" {
		t.Fatalf("the fake got %s?%s with x-goog-api-key %q, Authorization %q", got.Path, got.Query,
			got.Header.Get("x-goog-api-key"), got.Header.Get("Authorization"))
	}
	var sent struct {
		Contents         []any `json:"contents"`
		GenerationConfig struct {
			ThinkingConfig map[string]any `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Contents) != 1 || len(sent.GenerationConfig.ThinkingConfig) != 1 || sent.GenerationConfig.ThinkingConfig["thinkingBudget"] != 8192.0 {
		t.Fatalf("the fake got body %s", got.Body)
	}
	rows := gemRows(t, srv, "support.gem")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Status != "ok" || r.Vendor != "fake-g" || r.VendorModel != "gemini-2.5-flash" || r.ThinkingSent != core.ThinkingMedium ||
		r.Usage.InputTokens != 12 || r.Usage.ReasoningTokens != 7 || r.Usage.OutputTokens != 5 || r.FinishReason != "stop" {
		t.Fatalf("row: status %s vendor %s model %s thinking %s finish %s usage %+v", r.Status, r.Vendor, r.VendorModel,
			r.ThinkingSent, r.FinishReason, r.Usage)
	}

	// The same call in Anthropic's format.
	resp, body := srv.Do(t, "POST", "/v1/messages", `{"model":"flash-x","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`,
		"Authorization", "", "x-api-key", srv.AdminKey, "anthropic-version", "2023-06-01", core.HeaderOperation, "support.gem")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/v1/messages: status %d: %s", resp.StatusCode, body)
	}
	var msg struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &msg); err != nil || len(msg.Content) != 1 || msg.Content[0].Text != "hello" {
		t.Fatalf("/v1/messages: %v: %s", err, body)
	}
}

// A Vertex vendor in header mode: the project and region path, and the key as a Bearer token.
func TestGeminiVertexHeaderEndToEnd(t *testing.T) {
	fake := fakevendor.Start(t)
	fake.Key = "k-g"
	srv := servertest.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-gv", "--adapter", "gemini", "--base-url", fake.URL,
		"--platform", "vertex", "--region", "us-central1", "--project", "demo-proj")
	srv.MustCLI(t, "vendor", "key", "set", "fake-gv", "--value", "k-g")
	srv.MustCLI(t, "model", "add", "flash-v", "--tier", "fake-gv=gemini-2.5-flash", "--price-input", "0.3", "--price-output", "2.5")
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.gemv", "--group", "support", "--model", "flash-v")

	if _, text := gemChat(t, srv, "support.gemv"); text != "hello" {
		t.Fatalf("answer %q", text)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the fake got %d requests, want 1: %s", len(reqs), gemPaths(reqs))
	}
	got := reqs[0]
	if got.Path != "/v1/projects/demo-proj/locations/us-central1/publishers/google/models/gemini-2.5-flash:generateContent" ||
		got.Header.Get("Authorization") != "Bearer k-g" || got.Header.Get("x-goog-api-key") != "" {
		t.Fatalf("the fake got %s with Authorization %q, x-goog-api-key %q", got.Path, got.Header.Get("Authorization"), got.Header.Get("x-goog-api-key"))
	}
	if strings.Contains(string(got.Body), "thinkingConfig") {
		t.Fatalf("a model with no thinking levels got a thinking field: %s", got.Body)
	}
}

// A vendor write the shared checks or the adapter's own check refuses stores nothing.
func TestGeminiVendorWriteChecks(t *testing.T) {
	srv := servertest.Start(t)
	for _, c := range []struct{ spec, field string }{
		{`{"adapter":"gemini","base_url":"https://us-central1-aiplatform.googleapis.com","platform":"vertex"}`, "region"},
		// The shared check takes dots in a region; the gemini adapter's own does not.
		{`{"adapter":"gemini","base_url":"https://us-central1-aiplatform.googleapis.com","platform":"vertex","region":"us.central1"}`,
			"region must be lowercase letters, digits and dashes"},
	} {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/bad-g", `{"spec":`+c.spec+`}`, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.field) {
			t.Errorf("PUT %s: %d %s, want 400 naming %s", c.spec, resp.StatusCode, body, c.field)
		}
		if resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/bad-g", ""); resp.StatusCode != http.StatusNotFound {
			t.Errorf("bad-g was stored: %d %s", resp.StatusCode, body)
		}
	}
}

// A 429 from the Gemini vendor falls back to the next tier, an OpenAI-format vendor.
func TestGeminiFallsBack(t *testing.T) {
	g := fakevendor.Start(t)
	g.Key = "k-g"
	o := fakevendor.Start(t)
	o.Key = "sk-o"
	srv := servertest.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-g", "--adapter", "gemini", "--base-url", g.URL+"/v1beta")
	srv.MustCLI(t, "vendor", "key", "set", "fake-g", "--value", "k-g")
	srv.MustCLI(t, "vendor", "add", "fake-o", "--adapter", "openai", "--base-url", o.URL+"/v1")
	srv.MustCLI(t, "vendor", "key", "set", "fake-o", "--value", "sk-o")
	srv.MustCLI(t, "model", "add", "flash-f", "--tier", "fake-g=gemini-2.5-flash", "--tier", "fake-o=small-o",
		"--price-input", "0.3", "--price-output", "2.5")
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.gemf", "--group", "support", "--model", "flash-f")

	g.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
	resp, text := gemChat(t, srv, "support.gemf")
	if resp.Header.Get(core.HeaderVendor) != "fake-o" || text == "" {
		t.Fatalf("answer %q from vendor %q, want fake-o", text, resp.Header.Get(core.HeaderVendor))
	}
	if n := len(g.Requests()); n != 1 {
		t.Fatalf("the gemini fake got %d requests, want 1", n)
	}
	rows := gemRows(t, srv, "support.gemf")
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2", len(rows))
	}
	if r := rows[0]; r.Vendor != "fake-g" || r.Status != "error" || r.ErrorKind != core.ErrRateLimit || r.HTTPStatus != 429 {
		t.Errorf("first row: vendor %s status %s kind %s http %d", r.Vendor, r.Status, r.ErrorKind, r.HTTPStatus)
	}
	if r := rows[1]; r.Vendor != "fake-o" || r.Status != "ok" || !r.FellBack {
		t.Errorf("second row: vendor %s status %s fell back %v", r.Vendor, r.Status, r.FellBack)
	}
}
