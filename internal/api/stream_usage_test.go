// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bufio"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// usageStart is the message_start of an Anthropic stream for a prompt of 1,000 input tokens.
const usageStart = `{"type":"message_start","message":{"id":"msg_usage_1","type":"message","role":"assistant","model":"small-1",` +
	`"content":[],"stop_reason":null,"stop_sequence":null,` +
	`"usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}}`

// sseEvents is a raw event stream: name, data pairs, each written as "event: <name>\ndata: <data>\n\n".
func sseEvents(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString("event: " + pairs[i] + "\ndata: " + pairs[i+1] + "\n\n")
	}
	return b.String()
}

// usageSlice is the slice with small-1 routed to fake-b only, an Anthropic-format vendor.
func usageSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	return srv, fakeB
}

// TestStreamBrokenKeepsInputUsage is the regression test of a stream that ends early: Anthropic reports the
// input tokens at message_start and bills them, so the row keeps them and is priced. It reports no output before
// the end, so bobr counts the text it streamed, and the cost is an estimate.
func TestStreamBrokenKeepsInputUsage(t *testing.T) {
	srv, fakeB := usageSlice(t)
	// One piece of text, then the body ends: the connection broke before message_stop.
	fakeB.Script(fakevendor.Reply{Body: sseEvents(
		"message_start", usageStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"one"}}`,
	)})

	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	rows := anthAttempts(t, srv, callID)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.Status != "error" || row.Vendor != "fake-b" || !row.Stream || row.Usage.InputTokens != 1000 ||
		row.Usage.OutputTokens != 1 || row.CostSource != core.CostEstimate || row.CostUSD <= 0 {
		t.Fatalf("row = %+v", row)
	}
}

// TestStreamBrokenKeepsCachedInput: Anthropic reports a prompt's cached part apart from its input, as
// cache_read_input_tokens at message_start. A stream that breaks after its first text keeps both counts as the vendor
// sent them, though bobr counts the whole request at more than the input alone: the cached part is not billed again
// at the input rate. Only the output is raised, to the text streamed, and the cost is an estimate.
func TestStreamBrokenKeepsCachedInput(t *testing.T) {
	srv, fakeB := usageSlice(t)
	anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"cache_read":0.1,"output":2},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	start := strings.Replace(usageStart, `"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0`,
		`"input_tokens":12,"cache_creation_input_tokens":0,"cache_read_input_tokens":10000`, 1)
	// 39 bytes of text, 10 tokens by bobr's count, then the body ends: the connection broke before message_stop.
	fakeB.Script(fakevendor.Reply{Body: sseEvents(
		"message_start", start,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"one two three four five six seven eight"}}`,
	)})

	// 40,020 bytes of prompt: 10,005 tokens by bobr's count, over the 12 input tokens the vendor reported.
	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"`+strings.Repeat("sea ", 10005)+`"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	rows := anthAttempts(t, srv, callID)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.Status != "error" || row.Usage.InputTokens != 12 || row.Usage.CacheReadTokens != 10000 || row.Usage.OutputTokens != 10 ||
		row.CostSource != core.CostEstimate {
		t.Fatalf("row = %+v, want 12 input and 10,000 cache read tokens as sent, 10 output tokens, an estimate", row)
	}
	if want := (12*1 + 10000*0.1 + 10*2) / 1e6; math.Abs(row.CostUSD-want) > 1e-9 {
		t.Fatalf("cost %g, want %g", row.CostUSD, want)
	}
}

// TestStreamCompleteUsageOnce: a whole Anthropic stream reports the input at message_start and the totals at
// the end; the row and the usage chunk count each token once.
func TestStreamCompleteUsageOnce(t *testing.T) {
	srv, fakeB := usageSlice(t)
	fakeB.Script(fakevendor.Reply{Text: "one two three", Usage: &fakevendor.Usage{Prompt: 1000, Completion: 5}})

	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"stream_options":{"include_usage":true},`+
		`"messages":[{"role":"user","content":"Say hi"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	rd := bufio.NewReader(resp.Body)
	usageChunks := 0
	for {
		data := streamNext(t, rd)
		if data == "[DONE]" {
			break
		}
		if data == "EOF" {
			t.Fatal("the stream ended without [DONE]")
		}
		var c streamChunk
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("chunk %s: %v", data, err)
		}
		if c.Usage != nil {
			usageChunks++
			if c.Usage.PromptTokens != 1000 || c.Usage.CompletionTokens != 5 {
				t.Fatalf("usage chunk = %s", data)
			}
		}
	}
	if usageChunks != 1 {
		t.Fatalf("%d usage chunks", usageChunks)
	}
	rows := anthAttempts(t, srv, callID)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.Status != "ok" || row.Usage.InputTokens != 1000 || row.Usage.OutputTokens != 5 ||
		row.Usage.CacheReadTokens != 0 || row.Usage.CacheWriteTokens != 0 || row.CostUSD != 0.00101 {
		t.Fatalf("row = %+v", row)
	}
}

// TestStreamUsageKeepsLargestCount: an Anthropic-format vendor may send "input_tokens":0 in message_delta, which
// the adapter takes for the final usage. The row keeps the 1,000 input tokens message_start reported.
func TestStreamUsageKeepsLargestCount(t *testing.T) {
	srv, fakeB := usageSlice(t)
	fakeB.Script(fakevendor.Reply{Body: sseEvents(
		"message_start", usageStart,
		"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"one"}}`,
		"content_block_stop", `{"type":"content_block_stop","index":0}`,
		"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},`+
			`"usage":{"input_tokens":0,"output_tokens":5}}`,
		"message_stop", `{"type":"message_stop"}`,
	)})

	resp := streamPost(t, srv, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	rows := anthAttempts(t, srv, callID)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if row := rows[0]; row.Status != "ok" || row.Usage.InputTokens != 1000 || row.Usage.OutputTokens != 5 {
		t.Fatalf("row = %+v", row)
	}
}
