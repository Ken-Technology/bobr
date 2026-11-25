// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// wireTypesSetup registers, through the CLI: vendor fake-w (adapter wire, base URL <fake>/wire, key k-w, which
// the fake demands); group support; model wire-chat (chat, 1 and 2 USD per million tokens) and operation
// support.wire on it; model wire-embed (embedding, 0.1 USD per million tokens) and operation support.wire-embed;
// model wire-tts (speech, 0.00005 USD per character) and operation support.wire-tts.
func wireTypesSetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fake := fakevendor.Start(t)
	fake.Key = "k-w"
	for _, args := range [][]string{
		{"vendor", "add", "fake-w", "--adapter", "wire", "--base-url", fake.URL + "/wire"},
		{"vendor", "key", "set", "fake-w", "--value", "k-w"},
		{"group", "add", "support"},
		{"model", "add", "wire-chat", "--tier", "fake-w", "--price-input", "1", "--price-output", "2"},
		{"op", "add", "support.wire", "--group", "support", "--model", "wire-chat"},
		{"model", "add", "wire-embed", "--tier", "fake-w", "--type", "embedding", "--price-input", "0.1"},
		{"op", "add", "support.wire-embed", "--group", "support", "--type", "embedding", "--model", "wire-embed"},
		{"model", "add", "wire-tts", "--tier", "fake-w", "--type", "speech"},
		{"price", "set", "wire-tts", "--per-unit", "0.00005", "--unit-kind", "character"},
		{"op", "add", "support.wire-tts", "--group", "support", "--type", "speech", "--model", "wire-tts"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, fake
}

// wireOneRow is the one attempt row of a call, waiting for it to be written.
func wireOneRow(t *testing.T, srv *servertest.Server, callID string) core.CallRow {
	t.Helper()
	if callID == "" {
		t.Fatal("no call id")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows := embedAttempts(t, srv, callID)
		if len(rows) == 1 && rows[0].Status != "" {
			return rows[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("attempts = %+v", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// wireLast is the last request the fake got.
func wireLast(t *testing.T, fake *fakevendor.Vendor) fakevendor.Request {
	t.Helper()
	reqs := fake.Requests()
	if len(reqs) == 0 {
		t.Fatal("the fake got no request")
	}
	return reqs[len(reqs)-1]
}

func TestWireChatEndToEnd(t *testing.T) {
	srv, fake := wireTypesSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"wire-chat","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.wire")
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w" {
		t.Fatalf("%d %v: %s", resp.StatusCode, err, body)
	}
	if len(out.Choices) != 1 || out.Choices[0].Message.Content != "hello" || out.Choices[0].FinishReason != "stop" ||
		out.Usage.PromptTokens != 12 || out.Usage.CompletionTokens != 5 {
		t.Fatalf("answer %s", body)
	}
	row := wireOneRow(t, srv, resp.Header.Get(core.HeaderCallID))
	if row.Status != "ok" || row.Vendor != "fake-w" || row.Operation != "support.wire" || row.Usage.InputTokens != 12 ||
		row.Usage.OutputTokens != 5 || row.CostUSD <= 0 {
		t.Fatalf("row = %+v", row)
	}
	got := wireLast(t, fake)
	var sent map[string]any
	_ = json.Unmarshal(got.Body, &sent)
	if got.Method != http.MethodPost || got.Path != "/wire/chat" || got.Header.Get("X-Bobr-Wire") != "1" ||
		got.Header.Get("Authorization") != "Bearer k-w" || sent["model"] != "wire-chat" || sent["messages"] == nil {
		t.Fatalf("the fake got %s %s %v: %s", got.Method, got.Path, got.Header, got.Body)
	}
}

func TestWireStreamEndToEnd(t *testing.T) {
	srv, fake := wireTypesSetup(t)
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"wire-chat","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(core.HeaderOperation, "support.wire")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %v: %s", resp.StatusCode, err, raw)
	}
	body := strings.TrimRight(string(raw), "\n")
	if !strings.HasSuffix(body, "data: [DONE]") {
		t.Fatalf("the stream does not end with [DONE]: %s", raw)
	}
	text := ""
	for _, line := range strings.Split(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("chunk %s: %v", data, err)
		}
		for _, ch := range c.Choices {
			text += ch.Delta.Content
		}
	}
	if text != "hello" {
		t.Fatalf("text %q: %s", text, raw)
	}
	row := wireOneRow(t, srv, resp.Header.Get(core.HeaderCallID))
	if row.Status != "ok" || !row.Stream || row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 || row.CostUSD <= 0 {
		t.Fatalf("row = %+v", row)
	}
	if got := wireLast(t, fake); got.Path != "/wire/chat/stream" || got.Header.Get("X-Bobr-Wire") != "1" || !strings.Contains(string(got.Body), `"stream":true`) {
		t.Fatalf("the fake got %s %s", got.Path, got.Body)
	}
}

func TestWireEmbedEndToEnd(t *testing.T) {
	srv, fake := wireTypesSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"wire-embed","input":["first text","second text"]}`,
		core.HeaderOperation, "support.wire-embed")
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %v: %s", resp.StatusCode, err, body)
	}
	if len(out.Data) != 2 || out.Data[1].Index != 1 || len(out.Data[1].Embedding) != 3 || out.Data[1].Embedding[2] != float32(0.3) {
		t.Fatalf("answer %s", body)
	}
	row := wireOneRow(t, srv, resp.Header.Get(core.HeaderCallID))
	if row.Type != core.TypeEmbedding || row.Status != "ok" || row.Usage.InputTokens != 2 {
		t.Fatalf("row = %+v", row)
	}
	if got := wireLast(t, fake); got.Path != "/wire/embed" || got.Header.Get("X-Bobr-Wire") != "1" {
		t.Fatalf("the fake got %s", got.Path)
	}
}

func TestWireSpeechEndToEnd(t *testing.T) {
	srv, fake := wireTypesSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/audio/speech", `{"model":"wire-tts","input":"Hello there, this is a test."}`,
		core.HeaderOperation, "support.wire-tts")
	if resp.StatusCode != http.StatusOK || len(body) != 1024 || resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("%d %q %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
	}
	row := wireOneRow(t, srv, resp.Header.Get(core.HeaderCallID))
	if row.Type != core.TypeSpeech || row.Status != "ok" || row.Usage.Units != 28 || row.Usage.UnitKind != core.UnitCharacter ||
		row.Usage.UnitsCounted || math.Abs(row.CostUSD-0.0014) > 1e-12 {
		t.Fatalf("row = %+v", row)
	}
	if got := wireLast(t, fake); got.Path != "/wire/speak" || got.Header.Get("X-Bobr-Wire") != "1" {
		t.Fatalf("the fake got %s", got.Path)
	}
}
