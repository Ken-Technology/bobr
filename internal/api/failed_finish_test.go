// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestFailedFinish: an answer the vendor ends as failed (Anthropic's schema_enforcement_failed, an OpenAI-format
// gateway's error) is a failed attempt, never a finished answer. Whole, or streamed with no content sent yet, the
// call falls back to the next vendor; after content the caller's stream ends with an error event. Each time the
// attempt's row says why and keeps what the vendor billed.
func TestFailedFinish(t *testing.T) {
	const say = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`
	for _, c := range []struct {
		name, first, second, finish string
		noContent                   fakevendor.Reply // a stream that fails before any content, billed 12 and 5
	}{
		{"anthropic", "fake-b", "fake-a", "schema_enforcement_failed", fakevendor.Reply{Body: "event: message_start\n" +
			`data: {"type":"message_start","message":{"id":"m1","model":"small-1","content":[],"usage":{"input_tokens":12,"output_tokens":1}}}` + "\n\n" +
			"event: message_delta\n" +
			`data: {"type":"message_delta","delta":{"stop_reason":"schema_enforcement_failed"},"usage":{"output_tokens":5}}` + "\n\n" +
			"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"}},
		// The finish chunk's own text is dropped with it: sending it would commit the attempt.
		{"openai", "fake-a", "fake-b", "error", fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: `data: {"id":"a1","model":"small-1","choices":[{"index":0,"delta":{"reasoning_content":"Hm."},"finish_reason":null}]}` + "\n\n" +
			`data: {"id":"a1","model":"small-1","choices":[{"index":0,"delta":{"content":"{"},"finish_reason":"error"}]}` + "\n\n" +
			`data: {"id":"a1","model":"small-1","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}}` + "\n\n" +
			"data: [DONE]\n\n"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := servertest.Start(t)
			fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
			srv.RegisterSlice(t, fakeA, fakeB)
			srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
			anthPut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},`+
				`"route":[{"vendors":[{"vendor":"`+c.first+`","vendor_model":"small-1"}]},{"vendors":[{"vendor":"`+c.second+`","vendor_model":"small-1"}]}]}`)
			first, second := fakeA, fakeB
			if c.first == "fake-b" {
				first, second = fakeB, fakeA
			}
			failedRow := func(r core.CallRow) {
				t.Helper()
				if r.Vendor != c.first || r.Status != "error" || r.ErrorKind != core.ErrBadOutput || r.FinishReason != "" ||
					!strings.HasSuffix(r.ErrorMessage, "finish reason "+c.finish) {
					t.Fatalf("failed row = %+v", r)
				}
				if r.Usage.InputTokens != 12 || r.Usage.OutputTokens != 5 || r.CostSource != core.CostPriceTable || r.CostUSD <= 0 {
					t.Fatalf("failed row bills %+v, %s %v", r.Usage, r.CostSource, r.CostUSD)
				}
			}
			fellBack := func(callID string) {
				t.Helper()
				rows := anthAttempts(t, srv, callID)
				if len(rows) != 2 || rows[1].Vendor != c.second || rows[1].Status != "ok" || !rows[1].FellBack {
					t.Fatalf("attempts = %+v", rows)
				}
				failedRow(rows[0])
			}

			first.Script(fakevendor.Reply{Text: "cut short", FinishReason: c.finish})
			resp, body := srv.Do(t, "POST", "/v1/chat/completions", say, core.HeaderOperation, "support.reply")
			if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != c.second || strings.Contains(string(body), "cut short") {
				t.Fatalf("whole: status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
			}
			fellBack(resp.Header.Get(core.HeaderCallID))

			first.Script(c.noContent)
			resp = streamPost(t, srv, streamSayHi)
			if text, finish, _ := streamText(t, streamEvents(t, resp)); text != "Hello from the fake vendor." || finish != "stop" {
				t.Fatalf("stream before content: text %q, finish %q", text, finish)
			}
			fellBack(resp.Header.Get(core.HeaderCallID))

			sent := len(second.Requests())
			first.Script(fakevendor.Reply{Text: "cut short", FinishReason: c.finish})
			resp = streamPost(t, srv, streamSayHi)
			events := streamEvents(t, resp)
			if len(events) < 3 || events[len(events)-1] != "EOF" {
				t.Fatalf("events %q", events)
			}
			streamErrorEvent(t, events[len(events)-2], "bad_output")
			if _, finish, _ := streamText(t, events[:len(events)-2]); finish != "" {
				t.Fatalf("the caller saw finish reason %q: %q", finish, events)
			}
			rows := anthAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
			if len(rows) != 1 || len(second.Requests()) != sent {
				t.Fatalf("a stream that had begun was sent again: %+v", rows)
			}
			failedRow(rows[0])
		})
	}
}
