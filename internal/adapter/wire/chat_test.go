// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// got is the last request a test server received.
type got struct {
	mu     sync.Mutex
	method string
	path   string
	header http.Header
	body   []byte
}

func (g *got) get() (string, string, http.Header, []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.method, g.path, g.header, g.body
}

// wireServer starts a server that records each request and answers it with answer.
func wireServer(t *testing.T, answer http.HandlerFunc) (*httptest.Server, *got) {
	t.Helper()
	g := &got{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.method, g.path, g.header, g.body = r.Method, r.URL.Path, r.Header.Clone(), body
		g.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, g
}

// answerJSON answers status with body as JSON.
func answerJSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func testTarget(baseURL, vendorModel string) core.Target {
	return core.Target{Project: "demo", Model: "m", Vendor: "fake-w", Adapter: "wire", BaseURL: baseURL, APIKey: "k", VendorModel: vendorModel}
}

// golden fails unless body is exactly testdata/name, compacted.
func golden(t *testing.T, name string, body []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, raw); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !bytes.Equal(body, want.Bytes()) {
		t.Fatalf("%s:\n got %s\nwant %s", name, body, want.Bytes())
	}
}

// vendorErr is err as a *core.VendorError, failing the test when it is not one.
func vendorErr(t *testing.T, err error) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("err %v, want a *core.VendorError", err)
	}
	return ve
}

// chatRequest has a system part, a user message, a tool, extra, raw parts, prompt variables and a session id:
// what the golden file holds, and the fields a wire vendor never gets.
func chatRequest() *core.Request {
	temp := 0.2
	return &core.Request{
		System: []core.ContentPart{{Type: core.PartText, Text: "You answer questions about orders for Acme Outdoor.",
			Raw: json.RawMessage(`{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}`)}},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Where is order A-1?",
			Raw: json.RawMessage(`{"type":"input_text","text":"Where is order A-1?"}`)}}}},
		Tools: []core.Tool{{Name: "find_order", Description: "Find an order by its id.",
			Schema: json.RawMessage(`{"type": "object", "properties": {"id": {"type": "string"}}, "required": ["id"]}`)}},
		ToolChoice:  &core.ToolChoice{Mode: "auto"},
		MaxTokens:   256,
		Temperature: &temp,
		Stream:      true,
		Format:      "openai",
		Extra:       map[string]json.RawMessage{"user": json.RawMessage(`"u-1"`), "service_tier": json.RawMessage(`"flex"`)},
		Variables:   map[string]string{"name": "Ada", "note": "x"},
		SessionID:   "s-1",
	}
}

func TestWireRequestNoTemperature(t *testing.T) {
	temp := 0.3
	req := chatRequest()
	req.Temperature = &temp
	if r := wireRequest(req, core.Target{}, false); r.Temperature == nil || *r.Temperature != 0.3 {
		t.Errorf("temperature %v, want 0.3", r.Temperature)
	}
	if r := wireRequest(req, core.Target{NoTemperature: true}, false); r.Temperature != nil {
		t.Errorf("temperature %v sent to a target that takes none", *r.Temperature)
	}
	if req.Temperature == nil {
		t.Error("the caller's request was changed")
	}
}

func TestChatGolden(t *testing.T) {
	answer, err := os.ReadFile("testdata/chat_answer.json")
	if err != nil {
		t.Fatal(err)
	}
	srv, g := wireServer(t, answerJSON(200, string(answer)))
	ad := New(outbound.NewClient(false))
	req := chatRequest()
	resp, err := ad.Chat(context.Background(), testTarget(srv.URL+"/", "chat-v1"), req)
	if err != nil {
		t.Fatal(err)
	}
	method, path, h, body := g.get()
	if method != http.MethodPost || path != "/chat" {
		t.Fatalf("request %s %s", method, path)
	}
	golden(t, "chat_request.json", body)
	if h.Get("X-Bobr-Wire") != "1" || h.Get("Authorization") != "Bearer k" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", h)
	}
	// The caller's request is not changed.
	if req.Extra == nil || req.Format != "openai" || !req.Stream || req.System[0].Raw == nil || req.Messages[0].Content[0].Raw == nil ||
		req.Variables == nil || req.SessionID != "s-1" {
		t.Fatalf("the request was changed: %+v", req)
	}

	want := &core.Response{
		ID: "wire-chat-1", VendorModel: "chat-v1-2026",
		Content:      []core.ContentPart{{Type: core.PartText, Text: "Let me look that up."}},
		ToolCalls:    []core.ToolCall{{ID: "call_1", Name: "find_order", Arguments: json.RawMessage(`{"id": "A-1"}`)}},
		FinishReason: "tool_calls",
		Usage:        core.Usage{InputTokens: 12, OutputTokens: 5, Raw: json.RawMessage(`{"input_tokens": 12, "output_tokens": 5}`)},
	}
	if !reflect.DeepEqual(resp, want) {
		t.Fatalf("answer\n got %+v\nwant %+v", resp, want)
	}

	// No vendor_model and no finish_reason: the target's vendor model, and stop.
	srv, _ = wireServer(t, answerJSON(200, `{"id":"a","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":1}}`))
	resp, err = ad.Chat(context.Background(), testTarget(srv.URL, "chat-v1"), chatRequest())
	if err != nil || resp.VendorModel != "chat-v1" || resp.FinishReason != "stop" || resp.Format != "" || resp.Extra != nil {
		t.Fatalf("defaults: %+v %v", resp, err)
	}
}

func TestChatKeyHeader(t *testing.T) {
	srv, g := wireServer(t, answerJSON(200, `{"content":[{"type":"text","text":"hi"}],"finish_reason":"stop","usage":{}}`))
	tg := testTarget(srv.URL, "chat-v1")
	tg.KeyHeader = "X-Api-Key"
	if _, err := New(outbound.NewClient(false)).Chat(context.Background(), tg, chatRequest()); err != nil {
		t.Fatal(err)
	}
	if _, _, h, _ := g.get(); h.Get("X-Api-Key") != "k" || h.Get("Authorization") != "" || h.Get("X-Bobr-Wire") != "1" {
		t.Fatalf("headers %v", h)
	}
}

func TestChatRefusesBadAnswers(t *testing.T) {
	ad := New(outbound.NewClient(false))
	call := func(body string) (*core.Response, *core.VendorError) {
		t.Helper()
		srv, _ := wireServer(t, answerJSON(200, body))
		resp, err := ad.Chat(context.Background(), testTarget(srv.URL, "chat-v1"), chatRequest())
		return resp, vendorErr(t, err)
	}

	resp, ve := call(`{"content":[{"type":"text","text":"hi"}],"finish_reason":"stop","usage":{},"format":"openai"}`)
	if resp != nil || ve.Kind != core.ErrBadOutput || !strings.Contains(ve.Message, `unknown field "format"`) {
		t.Fatalf("unknown field: %+v %+v", resp, ve)
	}
	resp, ve = call(`{"content":[{"type":"text","text":""}],"finish_reason":"stop","usage":{"input_tokens":12,"output_tokens":0}}`)
	if ve.Kind != core.ErrEmptyOutput || resp == nil || resp.Usage.InputTokens != 12 {
		t.Fatalf("no output: %+v %+v", resp, ve)
	}
	resp, ve = call(`{"content":[{"type":"text","text":"hi"}],"finish_reason":"weird","usage":{"input_tokens":3,"output_tokens":1}}`)
	if ve.Kind != core.ErrBadOutput || resp == nil || resp.Usage.OutputTokens != 1 {
		t.Fatalf("finish_reason weird: %+v %+v", resp, ve)
	}
	if _, ve = call(`[1]`); ve.Kind != core.ErrBadOutput {
		t.Fatalf("not an object: %+v", ve)
	}
}

// sse answers 200 text/event-stream with body.
func sse(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}
}

// drain reads a stream to its end: the chunks, and the error that ended it.
func drain(t *testing.T, s core.Stream) ([]*core.Chunk, error) {
	t.Helper()
	defer s.Close()
	var out []*core.Chunk
	for range 100 {
		c, err := s.Next(context.Background())
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
	t.Fatal("the stream did not end")
	return nil, nil
}

func TestChatStream(t *testing.T) {
	ad := New(outbound.NewClient(false))
	open := func(h http.HandlerFunc) (core.Stream, *got, error) {
		t.Helper()
		srv, g := wireServer(t, h)
		s, err := ad.ChatStream(context.Background(), testTarget(srv.URL, "chat-v1"), chatRequest())
		return s, g, err
	}

	s, g, err := open(sse(": a comment\n\n" +
		"data: {\"id\":\"w-1\",\"content\":[{\"type\":\"text\",\"text\":\"hel\"}]}\r\n\r\n" +
		"data: {\"content\":[{\"type\":\"text\",\"text\":\"lo\"}]}\n\n" +
		"data: {\"finish_reason\":\"stop\",\"usage\":{\"input_tokens\":12,\"output_tokens\":5,\"units_counted\":true}}\n\n" +
		"data: [DONE]\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	chunks, err := drain(t, s)
	if err != io.EOF || len(chunks) != 3 {
		t.Fatalf("%d chunks, end %v", len(chunks), err)
	}
	if c := chunks[0]; c.ID != "w-1" || c.VendorModel != "chat-v1" || c.Content[0].Text != "hel" || c.Usage != nil {
		t.Fatalf("first chunk %+v", c)
	}
	if c := chunks[1]; c.VendorModel != "" || c.Content[0].Text != "lo" {
		t.Fatalf("second chunk %+v", c)
	}
	if c := chunks[2]; c.FinishReason != "stop" || c.Usage == nil || c.Usage.InputTokens != 12 || c.Usage.OutputTokens != 5 || c.Usage.UnitsCounted {
		t.Fatalf("last chunk %+v", c)
	}
	_, path, h, body := g.get()
	var sent map[string]any
	_ = json.Unmarshal(body, &sent)
	if path != "/chat/stream" || h.Get("Accept") != "text/event-stream" || h.Get("X-Bobr-Wire") != "1" ||
		sent["stream"] != true || sent["model"] != "chat-v1" || sent["extra"] != nil || sent["format"] != nil ||
		sent["variables"] != nil || sent["session_id"] != nil {
		t.Fatalf("request %s %v %s", path, h, body)
	}

	// An error event is the VendorError its envelope names.
	s, _, err = open(sse("data: {\"content\":[{\"type\":\"text\",\"text\":\"he\"}]}\n\n" +
		"event: error\ndata: {\"error\":{\"kind\":\"rate_limit\",\"message\":\"slow down\"}}\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	chunks, err = drain(t, s)
	if ve := vendorErr(t, err); len(chunks) != 1 || ve.Kind != core.ErrRateLimit || ve.Message != "slow down" {
		t.Fatalf("error event: %d chunks, %+v", len(chunks), ve)
	}

	// A body cut before [DONE]: server_error.
	s, _, err = open(sse("data: {\"content\":[{\"type\":\"text\",\"text\":\"he\"}]}\n\ndata: {\"finish_reason\":\"stop\"}\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = drain(t, s)
	if ve := vendorErr(t, err); ve.Kind != core.ErrServer || ve.Message != "the stream ended early" {
		t.Fatalf("cut stream: %+v", ve)
	}
	if _, again := s.Next(context.Background()); again != err {
		t.Fatalf("a later Next: %v", again)
	}

	// A 200 that is not a stream: bad_output.
	_, _, err = open(answerJSON(200, `{"content":[]}`))
	if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput || ve.Message != "the vendor did not answer with a stream" {
		t.Fatalf("json answer: %+v", ve)
	}

	// An event over 1 MiB, on one line and over several: bad_output.
	for _, big := range []string{
		"data: {\"content\":[{\"type\":\"text\",\"text\":\"" + strings.Repeat("a", maxEvent) + "\"}]}\n\n",
		strings.Repeat("data: "+strings.Repeat("a", 1<<16)+"\n", 17) + "\n",
	} {
		s, _, err = open(sse(big))
		if err != nil {
			t.Fatal(err)
		}
		_, err = drain(t, s)
		if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput || !strings.Contains(ve.Message, "larger than 1 MiB") {
			t.Fatalf("large event: %+v", ve)
		}
	}

	// A chunk with an unknown field or a usage below 0: bad_output.
	for _, ev := range []string{`{"content":[],"choices":[]}`, `{"usage":{"output_tokens":-5}}`, `{"finish_reason":"weird"}`} {
		s, _, err = open(sse("data: " + ev + "\n\ndata: [DONE]\n\n"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = drain(t, s)
		if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput {
			t.Fatalf("event %s: %+v", ev, ve)
		}
	}

	// A non-200 is read as the envelope.
	_, _, err = open(answerJSON(429, `{"error":{"kind":"rate_limit","message":"later"}}`))
	if ve := vendorErr(t, err); ve.Kind != core.ErrRateLimit || ve.HTTPStatus != 429 || ve.Message != "later" {
		t.Fatalf("429: %+v", ve)
	}
}

func TestEmbedAndRerank(t *testing.T) {
	ad := New(outbound.NewClient(false))
	ctx := context.Background()
	embedReq := &core.EmbedRequest{Input: []string{"first text", "second text", "third text"}, Dimensions: 3}

	srv, g := wireServer(t, answerJSON(200, `{"vectors":[[0.1,0.2,0.3],[0.4,0.5,0.6],[0.7,0.8,0.9]],"usage":{"input_tokens":6}}`))
	resp, err := ad.Embed(ctx, testTarget(srv.URL, "embed-v1"), embedReq)
	if err != nil || len(resp.Vectors) != 3 || resp.Vectors[2][0] != float32(0.7) || resp.Usage.InputTokens != 6 {
		t.Fatalf("embed: %+v %v", resp, err)
	}
	_, path, _, body := g.get()
	if path != "/embed" {
		t.Fatalf("path %s", path)
	}
	golden(t, "embed_request.json", body)

	for answer, kind := range map[string]core.ErrorKind{
		`{"vectors":[[0.1],[0.2]],"usage":{"input_tokens":6}}`:          core.ErrBadOutput,
		`{"vectors":[[0.1,0.2],[0.2],[0.3,0.4]],"usage":{}}`:            core.ErrBadOutput,
		`{"vectors":[[],[],[]],"usage":{}}`:                             core.ErrBadOutput,
		`{"vectors":[],"usage":{"input_tokens":6}}`:                     core.ErrEmptyOutput,
		`{"vectors":[[0.1],[0.2],[0.3]],"usage":{},"model":"embed-v1"}`: core.ErrBadOutput,
	} {
		srv, _ := wireServer(t, answerJSON(200, answer))
		resp, err := ad.Embed(ctx, testTarget(srv.URL, "embed-v1"), embedReq)
		if ve := vendorErr(t, err); ve.Kind != kind {
			t.Fatalf("embed %s: %+v, want %s", answer, ve, kind)
		}
		if kind == core.ErrEmptyOutput && (resp == nil || resp.Usage.InputTokens != 6) {
			t.Fatalf("empty_output lost the usage: %+v", resp)
		}
	}

	rerankReq := &core.RerankRequest{Query: "return policy", Documents: []string{"Returns within 30 days.", "Shipping is free.", "Gift cards never expire."}, TopN: 2}
	srv, g = wireServer(t, answerJSON(200, `{"results":[{"index":0,"score":0.9},{"index":2,"score":0.1}],"usage":{"units":1,"unit_kind":"request"}}`))
	rr, err := ad.Rerank(ctx, testTarget(srv.URL, "rerank-v1"), rerankReq)
	if err != nil || len(rr.Results) != 2 || rr.Results[1] != (core.RerankResult{Index: 2, Score: 0.1}) || rr.Usage.Units != 1 || rr.Usage.UnitKind != core.UnitRequest {
		t.Fatalf("rerank: %+v %v", rr, err)
	}
	_, path, _, body = g.get()
	if path != "/rerank" {
		t.Fatalf("path %s", path)
	}
	golden(t, "rerank_request.json", body)

	for _, answer := range []string{
		`{"results":[{"index":5,"score":0.9}],"usage":{}}`,
		`{"results":[{"index":-1,"score":0.9}],"usage":{}}`,
		`{"results":[{"index":1,"score":0.9},{"index":1,"score":0.5}],"usage":{}}`,
		`{"results":[{"index":1,"score":0.9,"document":"x"}],"usage":{}}`,
	} {
		srv, _ := wireServer(t, answerJSON(200, answer))
		_, err := ad.Rerank(ctx, testTarget(srv.URL, "rerank-v1"), rerankReq)
		if ve := vendorErr(t, err); ve.Kind != core.ErrBadOutput {
			t.Fatalf("rerank %s: %+v", answer, ve)
		}
	}
}

// TestErrorClasses runs one case per error class through each way a wire answer is read: post (chat), the
// stream opener and the speech reader.
func TestErrorClasses(t *testing.T) {
	ad := New(outbound.NewClient(false))
	calls := map[string]func(ctx context.Context, tg core.Target) error{
		"chat": func(ctx context.Context, tg core.Target) error {
			_, err := ad.Chat(ctx, tg, chatRequest())
			return err
		},
		"stream": func(ctx context.Context, tg core.Target) error {
			s, err := ad.ChatStream(ctx, tg, chatRequest())
			if err == nil {
				s.Close()
			}
			return err
		},
		"speech": func(ctx context.Context, tg core.Target) error {
			_, err := ad.Speak(ctx, tg, &core.SpeakRequest{Input: "hi", MaxBytes: 1 << 20})
			return err
		},
	}
	cases := []struct {
		name   string
		status int
		header map[string]string
		body   string
		kind   core.ErrorKind
		retry  time.Duration
	}{
		{"envelope kind over the status", 500, nil, `{"error":{"kind":"rate_limit","message":"slow down"}}`, core.ErrRateLimit, 0},
		{"a bobr kind is not taken", 400, nil, `{"error":{"kind":"budget","message":"over budget"}}`, core.ErrBadRequest, 0},
		{"429", 429, map[string]string{"Retry-After": "3"}, "", core.ErrRateLimit, 3 * time.Second},
		{"500", 500, nil, "", core.ErrServer, 0},
		{"504", 504, nil, "", core.ErrTimeout, 0},
		{"401", 401, nil, "", core.ErrAuth, 0},
		{"404", 404, nil, "", core.ErrUnavailable, 0},
		{"400", 400, nil, "", core.ErrBadRequest, 0},
	}
	for name, call := range calls {
		for _, c := range cases {
			srv, _ := wireServer(t, func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			ve := vendorErr(t, call(context.Background(), testTarget(srv.URL, "m-v1")))
			if ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.RetryAfter != c.retry {
				t.Fatalf("%s, %s: %+v, want kind %s retry %v", name, c.name, ve, c.kind, c.retry)
			}
			if c.body == "" && ve.Message != "HTTP "+strconv.Itoa(c.status) {
				t.Fatalf("%s, %s: message %q", name, c.name, ve.Message)
			}
		}

		// A closed connection: server_error, with no address in the message.
		srv, _ := wireServer(t, func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
		})
		ve := vendorErr(t, call(context.Background(), testTarget(srv.URL, "m-v1")))
		if ve.Kind != core.ErrServer || strings.Contains(ve.Message, "127.0.0.1") {
			t.Fatalf("%s, closed connection: %+v", name, ve)
		}

		// An expired context: timeout.
		srv, _ = wireServer(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		ve = vendorErr(t, call(ctx, testTarget(srv.URL, "m-v1")))
		cancel()
		if ve.Kind != core.ErrTimeout {
			t.Fatalf("%s, deadline: %+v", name, ve)
		}
	}
}

// TestStreamCanceled: a Next whose context ends while the vendor is silent returns canceled.
func TestStreamCanceled(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	srv, _ := wireServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = fmt.Fprint(w, "data: {\"content\":[{\"type\":\"text\",\"text\":\"a\"}]}\n\n")
		w.(http.Flusher).Flush()
		<-release
	})
	s, err := New(outbound.NewClient(false)).ChatStream(context.Background(), testTarget(srv.URL, "m"), chatRequest())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err = s.Next(ctx)
	if ve := vendorErr(t, err); ve.Kind != core.ErrCanceled {
		t.Fatalf("canceled: %+v", ve)
	}
}
