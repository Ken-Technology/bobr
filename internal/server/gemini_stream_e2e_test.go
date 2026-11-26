// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// gemStreamSetup registers acceptance step 21's AI Studio vendor fake-g (key k-g) on a new fake, model flash-x
// on it, and operation support.gem, with the given extra tiers of flash-x after fake-g's. The caller adds group
// support first when it registers the slice, which adds it too.
func gemStreamSetup(t *testing.T, srv *servertest.Server, group bool, tiers ...string) *fakevendor.Vendor {
	t.Helper()
	fake := fakevendor.Start(t)
	fake.Key = "k-g"
	srv.MustCLI(t, "vendor", "add", "fake-g", "--adapter", "gemini", "--base-url", fake.URL+"/v1beta")
	srv.MustCLI(t, "vendor", "key", "set", "fake-g", "--value", "k-g")
	args := []string{"model", "add", "flash-x", "--tier", "fake-g=gemini-2.5-flash"}
	for _, tier := range tiers {
		args = append(args, "--tier", tier)
	}
	srv.MustCLI(t, append(args, "--price-input", "0.3", "--price-output", "2.5",
		"--thinking-levels", "low,medium,high", "--thinking-budgets", "low=1024,medium=8192,high=24576")...)
	if group {
		srv.MustCLI(t, "group", "add", "support")
	}
	srv.MustCLI(t, "op", "add", "support.gem", "--group", "support", "--model", "flash-x", "--thinking", "medium")
	return fake
}

// gemStream sends one streamed OpenAI-format chat call to operation op and returns the response, the data of
// each event and the text the chunks join to.
func gemStream(t *testing.T, srv *servertest.Server, op string) (*http.Response, []string, string) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"any","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, op)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%s: status %d, Content-Type %q: %s", op, resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var events []string
	var text strings.Builder
	for _, line := range strings.Split(string(body), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		events = append(events, data)
		if data == "[DONE]" {
			continue
		}
		var c struct {
			Object  string `json:"object"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil || c.Object != "chat.completion.chunk" {
			t.Fatalf("%s: event %q is not an OpenAI chunk: %v", op, data, err)
		}
		for _, ch := range c.Choices {
			text.WriteString(ch.Delta.Content)
		}
	}
	return resp, events, text.String()
}

// Acceptance step 22, first half: a streamed chat call on the Gemini vendor.
func TestGeminiStreamEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fake := gemStreamSetup(t, srv, true)

	resp, events, text := gemStream(t, srv, "support.gem")
	if text != "hello" || resp.Header.Get(core.HeaderVendor) != "fake-g" {
		t.Fatalf("answer %q from vendor %q", text, resp.Header.Get(core.HeaderVendor))
	}
	if len(events) < 2 || events[len(events)-1] != "[DONE]" {
		t.Fatalf("events %q, want chunks ending with [DONE]", events)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the fake got %d requests, want 1: %s", len(reqs), gemPaths(reqs))
	}
	got := reqs[0]
	if got.Path != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" || got.Query != "alt=sse" ||
		got.Header.Get("Accept") != "text/event-stream" || got.Header.Get("x-goog-api-key") != "k-g" {
		t.Fatalf("the fake got %s?%s with Accept %q", got.Path, got.Query, got.Header.Get("Accept"))
	}
	if !strings.Contains(string(got.Body), `"thinkingBudget":8192`) {
		t.Errorf("the fake got body %s, want the medium budget", got.Body)
	}
	rows := gemRows(t, srv, "support.gem")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Status != "ok" || r.Vendor != "fake-g" || r.VendorModel != "gemini-2.5-flash" || r.FinishReason != "stop" ||
		r.Usage.InputTokens != 12 || r.Usage.ReasoningTokens != 7 || r.Usage.OutputTokens != 5 {
		t.Fatalf("row: status %s vendor %s model %s finish %s usage %+v", r.Status, r.Vendor, r.VendorModel, r.FinishReason, r.Usage)
	}
}

// The row of a stream keeps the last usage Gemini sent. Gemini puts usage on many events, and its input count
// drops when the cached count first appears: the row has the input less the cache read, the cache read once,
// and the modality counts.
func TestGeminiStreamUsageEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fake := gemStreamSetup(t, srv, true)
	fake.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: `data: {"candidates": [{"content": {"parts": [{"text": "The fox"}], "role": "model"}, "index": 0}], ` +
		`"usageMetadata": {"promptTokenCount": 40, "candidatesTokenCount": 2, "totalTokenCount": 42}, "modelVersion": "gemini-2.5-flash", "responseId": "r1"}` + "\r\n\r\n" +
		`data: {"candidates": [{"content": {"parts": [{"text": " jumps."}], "role": "model"}, "finishReason": "STOP", "index": 0}], ` +
		`"usageMetadata": {"promptTokenCount": 40, "cachedContentTokenCount": 10, "candidatesTokenCount": 7, "thoughtsTokenCount": 3, "totalTokenCount": 50, ` +
		`"promptTokensDetails": [{"modality": "TEXT", "tokenCount": 30}, {"modality": "IMAGE", "tokenCount": 6}, {"modality": "AUDIO", "tokenCount": 4}], ` +
		`"cacheTokensDetails": [{"modality": "TEXT", "tokenCount": 10}]}, "modelVersion": "gemini-2.5-flash", "responseId": "r1"}` + "\r\n\r\n"}})

	if _, _, text := gemStream(t, srv, "support.gem"); text != "The fox jumps." {
		t.Fatalf("answer %q", text)
	}
	rows := gemRows(t, srv, "support.gem")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	u := rows[0].Usage
	if rows[0].Status != "ok" || u.InputTokens != 30 || u.CacheReadTokens != 10 || u.ReasoningTokens != 3 || u.OutputTokens != 7 ||
		u.AudioInputTokens != 4 || u.ImageInputTokens != 6 {
		t.Fatalf("row: status %s usage %+v, want input 30, cache read 10, reasoning 3, output 7, audio 4, image 6", rows[0].Status, u)
	}
}

// Acceptance step 22, second half: embeddings on the Gemini vendor, counted by bobr.
func TestGeminiEmbeddingsEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fake := gemStreamSetup(t, srv, true)
	srv.MustCLI(t, "model", "add", "gem-embed", "--type", "embedding", "--tier", "fake-g=gemini-embedding-001", "--price-input", "0.15")
	srv.MustCLI(t, "op", "add", "support.embed", "--group", "support", "--type", "embedding", "--model", "gem-embed")

	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"any","input":["a","b"]}`, core.HeaderOperation, "support.embed")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-g" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Data) != 2 {
		t.Fatalf("%v: %s", err, body)
	}
	// The fake's vectors: element j of input i is (i+1)/(j+2).
	for i, d := range out.Data {
		if d.Index != i || len(d.Embedding) != 4 || d.Embedding[0] != float32(i+1)/2 {
			t.Errorf("data[%d] = %+v", i, d)
		}
	}
	reqs := fake.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1beta/models/gemini-embedding-001:batchEmbedContents" {
		t.Fatalf("the fake got %s", gemPaths(reqs))
	}
	rows := gemRows(t, srv, "support.embed")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Status != "ok" || r.Vendor != "fake-g" || r.Usage.InputTokens != 2 || !r.Usage.UnitsCounted || r.CostSource != core.CostEstimate || r.CostUSD <= 0 {
		t.Fatalf("row: status %s vendor %s usage %+v cost %v %s", r.Status, r.Vendor, r.Usage, r.CostUSD, r.CostSource)
	}
}

// A 429 before the first chunk moves the stream to the next tier, the slice's OpenAI vendor.
func TestGeminiStreamFallsBackBeforeFirstChunk(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	g := gemStreamSetup(t, srv, false, "fake-a=small-1")
	g.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})

	resp, events, text := gemStream(t, srv, "support.gem")
	if resp.Header.Get(core.HeaderVendor) != "fake-a" || text == "" || events[len(events)-1] != "[DONE]" {
		t.Fatalf("answer %q from vendor %q, events %q", text, resp.Header.Get(core.HeaderVendor), events)
	}
	if n := len(g.Requests()); n != 1 {
		t.Fatalf("the gemini fake got %d requests, want 1", n)
	}
	rows := gemRows(t, srv, "support.gem")
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2", len(rows))
	}
	if r := rows[0]; r.Vendor != "fake-g" || r.Status != "error" || r.ErrorKind != core.ErrRateLimit || r.HTTPStatus != 429 {
		t.Errorf("first row: vendor %s status %s kind %s http %d", r.Vendor, r.Status, r.ErrorKind, r.HTTPStatus)
	}
	if r := rows[1]; r.Vendor != "fake-a" || r.Status != "ok" || !r.FellBack {
		t.Errorf("second row: vendor %s status %s fell back %v", r.Vendor, r.Status, r.FellBack)
	}
}
