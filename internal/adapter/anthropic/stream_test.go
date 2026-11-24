// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func TestChatStream(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Text: "one two three", Usage: &fakevendor.Usage{Prompt: 12, Completion: 5}})
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var text strings.Builder
	var last *core.Chunk
	for {
		c, err := st.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if c.ID == "" || c.VendorModel != "small-1-vendor" {
			t.Fatalf("chunk without id or model: %+v", c)
		}
		for _, p := range c.Content {
			text.WriteString(p.Text)
		}
		last = c
	}
	if text.String() != "one two three" {
		t.Fatalf("text = %q", text.String())
	}
	if last.FinishReason != "stop" || last.Usage == nil || last.Usage.InputTokens != 12 || last.Usage.OutputTokens != 5 {
		t.Fatalf("last chunk = %+v usage %+v", last, last.Usage)
	}
	var body map[string]any
	if err := json.Unmarshal(fv.Requests()[0].Body, &body); err != nil || body["stream"] != true {
		t.Fatalf("stream flag missing: %v %v", body, err)
	}
}

func TestChatStreamErrorEvent(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","model":"m","content":[],"usage":{"input_tokens":3,"output_tokens":1}}}` + "\n\n" +
		"event: error\n" +
		`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n"})
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// message_start's usage comes first: the input is billed even though the stream then fails.
	if c, err := st.Next(context.Background()); err != nil || c.Usage == nil || c.Usage.InputTokens != 3 || c.Usage.OutputTokens != 0 {
		t.Fatalf("usage chunk %+v, %v", c, err)
	}
	_, err = st.Next(context.Background())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != "Overloaded" {
		t.Fatalf("err = %v", err)
	}
}

// anthEvents is a raw event stream: name, data pairs, each written as "event: <name>\ndata: <data>\n\n".
func anthEvents(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString("event: " + pairs[i] + "\ndata: " + pairs[i+1] + "\n\n")
	}
	return b.String()
}

const anthStart = `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m-1","content":[],"stop_reason":null,"usage":{"input_tokens":7,"cache_read_input_tokens":2,"output_tokens":1}}}`

// anthDrain opens a stream on a fake scripted with body, which starts with anthStart, and reads it to the end.
// It checks the first chunk is anthStart's usage and returns every chunk after it and the error that ended
// the stream (nil for io.EOF).
func anthDrain(t *testing.T, body string) ([]*core.Chunk, error) {
	t.Helper()
	chunks, err := anthDrainRaw(t, body)
	if len(chunks) == 0 {
		t.Fatalf("no chunk for message_start, err %v", err)
	}
	for _, c := range chunks {
		if c.ID != "msg_1" || c.VendorModel != "m-1" {
			t.Fatalf("chunk without id or model: %+v", c)
		}
	}
	anthStartUsage(t, chunks[0])
	return chunks[1:], err
}

// anthStartUsage checks c is the chunk anthStart gives: no content, and the input part of its usage.
func anthStartUsage(t *testing.T, c *core.Chunk) {
	t.Helper()
	if len(c.Content) != 0 || len(c.ToolCalls) != 0 || c.FinishReason != "" || c.Usage == nil {
		t.Fatalf("message_start chunk = %+v", c)
	}
	if got := anthCounts(*c.Usage); got != [7]int64{7, 2} || c.Usage.Raw != nil || c.Usage.VendorCostUSD != nil {
		t.Fatalf("message_start usage = %+v", *c.Usage)
	}
}

// anthCounts is a usage's counts: input, cache read, cache write, cache write long, reasoning, output, units.
func anthCounts(u core.Usage) [7]int64 {
	return [7]int64{u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWriteLongTokens, u.ReasoningTokens, u.OutputTokens, int64(u.Units)}
}

// TestChatStreamStartUsage: message_start gives a chunk with the input usage known so far (input, cache reads
// and writes, never the output), so a stream that ends early still reports what the vendor bills.
func TestChatStreamStartUsage(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: anthEvents("message_start",
		`{"type":"message_start","message":{"id":"msg_1","model":"m-1","content":[],"usage":{"input_tokens":1000,`+
			`"cache_read_input_tokens":20,"cache_creation_input_tokens":30,`+
			`"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20},"output_tokens":1}}}`)})
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c, err := st.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != "msg_1" || c.VendorModel != "m-1" || len(c.Content) != 0 || c.FinishReason != "" || c.Usage == nil ||
		anthCounts(*c.Usage) != [7]int64{1000, 20, 10, 20} {
		t.Fatalf("chunk = %+v usage %+v", c, c.Usage)
	}
	// Then the body ends: the stream failed, and the usage already went out.
	var ve *core.VendorError
	if _, err := st.Next(context.Background()); !errors.As(err, &ve) || ve.Message != "the answer ended early" {
		t.Fatalf("err = %v", err)
	}

	// A message_start with no usage gives no chunk.
	chunks, err := anthDrainRaw(t, anthEvents(
		"message_start", `{"type":"message_start","message":{"id":"msg_1","model":"m-1","content":[]}}`,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hi"}}`,
		"message_stop", `{"type":"message_stop"}`))
	if err != nil || len(chunks) != 2 || chunks[0].Content[0].Text != "Hi" || chunks[0].Usage != nil {
		t.Fatalf("chunks %+v, err %v", chunks, err)
	}
}

// anthDrainRaw opens a stream on a fake scripted with body and returns every chunk and the error that ended it.
func anthDrainRaw(t *testing.T, body string) ([]*core.Chunk, error) {
	t.Helper()
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: body})
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var chunks []*core.Chunk
	for {
		c, err := st.Next(context.Background())
		if errors.Is(err, io.EOF) {
			return chunks, nil
		}
		if err != nil {
			return chunks, err
		}
		chunks = append(chunks, c)
	}
}

func TestChatStreamToolUse(t *testing.T) {
	chunks, err := anthDrain(t, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me check."}}`,
		"content_block_stop", `{"type":"content_block_stop","index":0}`,
		"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"location\": \"San Fra"}}`,
		"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"ncisco\"}"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":1}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":30}}`,
		"message_stop", `{"type":"message_stop"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	var args strings.Builder
	var starts []core.ToolCallDelta
	for _, c := range chunks {
		for _, d := range c.ToolCalls {
			if d.Index != 0 {
				t.Fatalf("delta %+v", d)
			}
			if d.ID != "" || d.Name != "" {
				starts = append(starts, d)
			}
			args.WriteString(d.Arguments)
		}
	}
	if len(starts) != 1 || starts[0].ID != "toolu_1" || starts[0].Name != "get_weather" || starts[0].Arguments != "" {
		t.Fatalf("tool call starts = %+v", starts)
	}
	if args.String() != `{"location": "San Francisco"}` {
		t.Fatalf("arguments = %q", args.String())
	}
	if len(chunks) != 5 { // the text, the tool call's start, two fragments, the last chunk
		t.Fatalf("%d chunks", len(chunks))
	}
	last := chunks[len(chunks)-1]
	if last.FinishReason != "tool_calls" || last.Usage == nil || last.Usage.OutputTokens != 30 || last.Usage.InputTokens != 7 || last.Usage.CacheReadTokens != 2 {
		t.Fatalf("last chunk = %+v usage %+v", last, last.Usage)
	}
}

func TestChatStreamUsageReplaced(t *testing.T) {
	chunks, err := anthDrain(t, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hi"}}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":null},"usage":{"output_tokens":4}}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":9,"output_tokens_details":{"thinking_tokens":3}}}`,
		"message_stop", `{"type":"message_stop"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[0].Content[0].Text != "Hi" {
		t.Fatalf("chunks = %+v", chunks)
	}
	u := chunks[1].Usage
	if chunks[1].FinishReason != "length" || u == nil || u.OutputTokens != 6 || u.ReasoningTokens != 3 || u.InputTokens != 7 {
		t.Fatalf("last chunk = %+v usage %+v", chunks[1], u)
	}
	if string(u.Raw) != `{"output_tokens":9,"output_tokens_details":{"thinking_tokens":3}}` {
		t.Fatalf("usage raw = %s", u.Raw)
	}
}

func TestChatStreamEndsEarly(t *testing.T) {
	chunks, err := anthDrain(t, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Half"}}`,
	))
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.HTTPStatus != 200 || ve.Message != "the answer ended early" {
		t.Fatalf("err = %v", err)
	}
	if len(chunks) != 1 || chunks[0].Content[0].Text != "Half" {
		t.Fatalf("chunks = %+v", chunks)
	}
}

// TestChatStreamNoLastLineEnd: a body whose last line has no line end still delivers its last event.
func TestChatStreamNoLastLineEnd(t *testing.T) {
	chunks, err := anthDrain(t, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hi"}}`,
	)+"event: message_stop\ndata: {\"type\":\"message_stop\"}")
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[1].FinishReason != "stop" || chunks[1].Usage == nil {
		t.Fatalf("chunks = %+v", chunks)
	}
}

func TestChatStreamNoText(t *testing.T) {
	chunks, err := anthDrain(t, anthEvents(
		"message_start", anthStart,
		"ping", `{"type":"ping"}`,
		"some_new_event", `{"type":"some_new_event","detail":1}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"refusal"},"usage":{"output_tokens":0}}`,
		"message_stop", `{"type":"message_stop"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 {
		t.Fatalf("chunks = %+v", chunks)
	}
	c := chunks[0]
	if len(c.Content) != 0 || c.FinishReason != "content_filter" || c.Usage == nil || c.Usage.InputTokens != 7 || c.Usage.OutputTokens != 0 {
		t.Fatalf("last chunk = %+v usage %+v", c, c.Usage)
	}
}

func TestChatStreamThinking(t *testing.T) {
	chunks, err := anthDrain(t, anthEvents(
		"message_start", anthStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Step one."}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-1"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":0}`,
		"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"EmwK"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":1}`,
		// This event ends its lines with CRLF.
		"content_block_start\r", `{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`+"\r",
		"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Answer."}}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":20}}`,
		"message_stop", `{"type":"message_stop"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 5 {
		t.Fatalf("%d chunks: %+v", len(chunks), chunks)
	}
	if p := chunks[0].Content[0]; p.Type != core.PartThinking || p.Text != "Step one." {
		t.Fatalf("thinking = %+v", p)
	}
	if p := chunks[1].Content[0]; p.Type != core.PartThinking || p.Signature != "sig-1" || p.Text != "" {
		t.Fatalf("signature = %+v", p)
	}
	if p := chunks[2].Content[0]; p.Type != core.PartThinking || !strings.Contains(string(p.Raw), `"redacted_thinking"`) {
		t.Fatalf("redacted = %+v", p)
	}
	if p := chunks[3].Content[0]; p.Type != core.PartText || p.Text != "Answer." {
		t.Fatalf("text = %+v", p)
	}
}

func TestChatStreamFailsBeforeStream(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Status: 429, RetryAfter: "1"})
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), anthHello())
	var ve *core.VendorError
	if st != nil || !errors.As(err, &ve) || ve.Kind != core.ErrRateLimit || ve.HTTPStatus != 429 {
		t.Fatalf("stream %v, err %v", st, err)
	}
	if h := fv.Requests()[0].Header; h.Get("Accept") != "text/event-stream" || h.Get("x-api-key") != "sk-fake-b" {
		t.Fatalf("headers = %v", h)
	}

	req := anthHello()
	req.Tools = []core.Tool{{Name: "bobr_json"}} // the encoder refuses it: no request is sent
	st, err = anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), req)
	if st != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || len(fv.Requests()) != 1 {
		t.Fatalf("stream %v, err %v", st, err)
	}
}

func TestChatStreamContextDone(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Script(fakevendor.Reply{Body: anthEvents("message_start", anthStart)}) // then the body ends
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), anthTarget(fv), anthHello())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = st.Next(ctx)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrCanceled || ve.Message != "canceled" {
		t.Fatalf("err = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil { // safe to call twice
		t.Fatal(err)
	}
}

// TestChatStreamNextDeadline: a Next that waits on a vendor that has gone quiet ends at its own deadline.
func TestChatStreamNextDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, anthEvents("message_start", anthStart,
			"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hi"}}`))
		w.(http.Flusher).Flush()
		<-r.Context().Done() // then nothing more
	}))
	defer srv.Close()
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(),
		core.Target{BaseURL: srv.URL, VendorModel: "m-1"}, anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if c, err := st.Next(context.Background()); err != nil {
		t.Fatalf("usage chunk: %v", err)
	} else {
		anthStartUsage(t, c)
	}
	if c, err := st.Next(context.Background()); err != nil || c.Content[0].Text != "Hi" {
		t.Fatalf("first chunk %+v, %v", c, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = st.Next(ctx)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrTimeout || ve.Message != "timed out" || time.Since(start) > 5*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
	if _, again := st.Next(context.Background()); again != err {
		t.Fatalf("a later Next = %v, want the same error", again)
	}
}
