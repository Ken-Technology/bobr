// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

// inEvent is one server-sent event, its data decoded.
type inEvent struct {
	name string
	data map[string]any
}

// inEvents parses a recorded stream into its events. Every event must be "event: <type>\ndata: <json>",
// with the type in both places.
func inEvents(t *testing.T, body string) []inEvent {
	t.Helper()
	if !strings.HasSuffix(body, "\n\n") {
		t.Fatalf("stream does not end with a blank line: %q", body)
	}
	var out []inEvent
	for _, raw := range strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n") {
		name, data, ok := strings.Cut(raw, "\n")
		if !ok || !strings.HasPrefix(name, "event: ") || !strings.HasPrefix(data, "data: ") {
			t.Fatalf("bad event %q", raw)
		}
		ev := inEvent{name: strings.TrimPrefix(name, "event: ")}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &ev.data); err != nil {
			t.Fatalf("event %q: %v", raw, err)
		}
		if ev.data["type"] != ev.name {
			t.Fatalf("event %s has data type %v", ev.name, ev.data["type"])
		}
		out = append(out, ev)
	}
	return out
}

// inGet walks a decoded JSON value by object keys.
func inGet(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func TestStreamWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	s := anthropic.NewStreamWriter(rec, "msg_fallback", "small-1")
	if rec.Body.Len() != 0 {
		t.Fatalf("NewStreamWriter wrote %q", rec.Body)
	}
	for _, c := range []*core.Chunk{
		{ID: "msg_1", VendorModel: "vendor-small", Content: []core.ContentPart{{Type: core.PartText, Text: "Hel"}}},
		{Content: []core.ContentPart{{Type: core.PartText, Text: "lo"}}},
		{Content: []core.ContentPart{{Type: core.PartThinking, Raw: json.RawMessage(`{"type":"redacted_thinking","data":"x"}`)}}},
		{FinishReason: "stop", Usage: &core.Usage{InputTokens: 12, OutputTokens: 5}},
	} {
		if err := s.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.End(nil); err != nil {
		t.Fatal(err)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	if !rec.Flushed {
		t.Fatal("the stream was never flushed")
	}
	evs := inEvents(t, rec.Body.String())
	var names []string
	for _, ev := range evs {
		names = append(names, ev.name)
	}
	if got := strings.Join(names, " "); got != "message_start content_block_start content_block_delta content_block_delta "+
		"content_block_stop content_block_start content_block_stop message_delta message_stop" {
		t.Fatalf("events: %s\n%s", got, rec.Body)
	}
	start := evs[0].data["message"]
	if inGet(start, "id") != "msg_1" || inGet(start, "model") != "small-1" || inGet(start, "role") != "assistant" ||
		inGet(start, "type") != "message" || inGet(start, "stop_reason") != nil || inGet(start, "usage", "input_tokens") != 0.0 {
		t.Fatalf("message_start = %v", evs[0].data)
	}
	if c, ok := inGet(start, "content").([]any); !ok || len(c) != 0 {
		t.Fatalf("message_start content = %v", inGet(start, "content"))
	}
	if evs[1].data["index"] != 0.0 || inGet(evs[1].data, "content_block", "type") != "text" || inGet(evs[1].data, "content_block", "text") != "" {
		t.Fatalf("first block start = %v", evs[1].data)
	}
	for i, want := range map[int]string{2: "Hel", 3: "lo"} {
		if evs[i].data["index"] != 0.0 || inGet(evs[i].data, "delta", "type") != "text_delta" || inGet(evs[i].data, "delta", "text") != want {
			t.Fatalf("delta %d = %v", i, evs[i].data)
		}
	}
	if evs[4].data["index"] != 0.0 || evs[5].data["index"] != 1.0 || evs[6].data["index"] != 1.0 ||
		inGet(evs[5].data, "content_block", "type") != "redacted_thinking" || inGet(evs[5].data, "content_block", "data") != "x" {
		t.Fatalf("blocks = %v %v %v", evs[4].data, evs[5].data, evs[6].data)
	}
	md := evs[7].data
	if inGet(md, "delta", "stop_reason") != "end_turn" || inGet(md, "usage", "input_tokens") != 12.0 || inGet(md, "usage", "output_tokens") != 5.0 {
		t.Fatalf("message_delta = %v", md)
	}
	if v, ok := inGet(md, "delta").(map[string]any)["stop_sequence"]; !ok || v != nil {
		t.Fatalf("message_delta stop_sequence = %v", md)
	}
}

// TestStreamWriterThinking: thinking opens its own block, its signature ends it, and text after it opens the next.
func TestStreamWriterThinking(t *testing.T) {
	rec := httptest.NewRecorder()
	s := anthropic.NewStreamWriter(rec, "msg_fallback", "small-1")
	for _, c := range []*core.Chunk{
		{Content: []core.ContentPart{{Type: core.PartThinking, Text: "hmm"}}},
		{Content: []core.ContentPart{{Type: core.PartThinking, Signature: "sig-1"}}},
		{Content: []core.ContentPart{{Type: core.PartText, Text: "Hi"}, {Type: core.PartImage, ImageURL: "https://img.example/a.png"}}},
		{FinishReason: "length", Usage: &core.Usage{InputTokens: 3, CacheReadTokens: 4, CacheWriteLongTokens: 2, ReasoningTokens: 6, OutputTokens: 1}},
	} {
		if err := s.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.End(nil); err != nil {
		t.Fatal(err)
	}
	evs := inEvents(t, rec.Body.String())
	var got []string
	for _, ev := range evs {
		d := ev.data
		switch ev.name {
		case "content_block_start":
			got = append(got, "start "+inGet(d, "content_block", "type").(string))
		case "content_block_delta":
			got = append(got, inGet(d, "delta", "type").(string))
		default:
			got = append(got, ev.name)
		}
	}
	if s := strings.Join(got, ", "); s != "message_start, start thinking, thinking_delta, signature_delta, content_block_stop, "+
		"start text, text_delta, content_block_stop, message_delta, message_stop" {
		t.Fatalf("events: %s\n%s", s, rec.Body)
	}
	if inGet(evs[0].data, "message", "id") != "msg_fallback" || inGet(evs[2].data, "delta", "thinking") != "hmm" ||
		inGet(evs[3].data, "delta", "signature") != "sig-1" || evs[3].data["index"] != 0.0 || evs[5].data["index"] != 1.0 {
		t.Fatalf("stream:\n%s", rec.Body)
	}
	u := evs[8].data["usage"]
	if inGet(evs[8].data, "delta", "stop_reason") != "max_tokens" || inGet(u, "input_tokens") != 3.0 || inGet(u, "cache_read_input_tokens") != 4.0 ||
		inGet(u, "cache_creation_input_tokens") != 2.0 || inGet(u, "cache_creation", "ephemeral_1h_input_tokens") != 2.0 || inGet(u, "output_tokens") != 7.0 {
		t.Fatalf("message_delta = %v", evs[8].data)
	}
}

// TestStreamWriterUnsignedThinking: thinking text waits for its signature and goes out with it as one delta;
// thinking that gets none before text, or before the end, is left out, as EncodeResponse leaves it out.
func TestStreamWriterUnsignedThinking(t *testing.T) {
	rec := httptest.NewRecorder()
	s := anthropic.NewStreamWriter(rec, "msg_fallback", "small-1")
	for _, c := range []*core.Chunk{
		{Content: []core.ContentPart{{Type: core.PartThinking, Text: "draft"}}},
		{Content: []core.ContentPart{{Type: core.PartText, Text: "Hi"}}},
		{Content: []core.ContentPart{{Type: core.PartThinking, Text: "hm"}}},
		{Content: []core.ContentPart{{Type: core.PartThinking, Text: "m"}, {Type: core.PartThinking, Signature: "sig-1"}}},
		{Content: []core.ContentPart{{Type: core.PartThinking, Text: "never signed"}}},
		{FinishReason: "stop"},
	} {
		if err := s.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.End(nil); err != nil {
		t.Fatal(err)
	}
	evs := inEvents(t, rec.Body.String())
	var got []string
	for _, ev := range evs {
		switch ev.name {
		case "content_block_start":
			got = append(got, "start "+inGet(ev.data, "content_block", "type").(string))
		case "content_block_delta":
			got = append(got, inGet(ev.data, "delta", "type").(string))
		default:
			got = append(got, ev.name)
		}
	}
	if s := strings.Join(got, ", "); s != "message_start, start text, text_delta, content_block_stop, "+
		"start thinking, thinking_delta, signature_delta, content_block_stop, message_delta, message_stop" {
		t.Fatalf("events: %s\n%s", s, rec.Body)
	}
	if inGet(evs[5].data, "delta", "thinking") != "hmm" || inGet(evs[6].data, "delta", "signature") != "sig-1" {
		t.Fatalf("stream:\n%s", rec.Body)
	}
}

func TestStreamWriterError(t *testing.T) {
	rec := httptest.NewRecorder()
	s := anthropic.NewStreamWriter(rec, "msg_fallback", "small-1")
	if err := s.Write(&core.Chunk{Content: []core.ContentPart{{Type: core.PartText, Text: "Hel"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.End(&core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, Message: "slow down"}); err != nil {
		t.Fatal(err)
	}
	evs := inEvents(t, rec.Body.String())
	last := evs[len(evs)-1]
	if len(evs) != 4 || last.name != "error" || inGet(last.data, "error", "type") != "rate_limit_error" || inGet(last.data, "error", "message") != "slow down" {
		t.Fatalf("stream:\n%s", rec.Body)
	}
	for _, ev := range evs[:3] {
		if ev.name == "error" || ev.name == "message_delta" || ev.name == "message_stop" {
			t.Fatalf("stream:\n%s", rec.Body)
		}
	}

	// With no chunk before it, End(nil) still sends a whole, empty message.
	rec = httptest.NewRecorder()
	if err := anthropic.NewStreamWriter(rec, "msg_fallback", "small-1").End(nil); err != nil {
		t.Fatal(err)
	}
	evs = inEvents(t, rec.Body.String())
	if len(evs) != 3 || evs[0].name != "message_start" || inGet(evs[0].data, "message", "id") != "msg_fallback" ||
		evs[1].name != "message_delta" || evs[2].name != "message_stop" {
		t.Fatalf("stream:\n%s", rec.Body)
	}
}

// TestStreamErrorText: the error event never holds an address or a key. An error bobr did not build for the
// caller, and an auth or billing failure, get fixed text, as the answer of a call that is not streamed does.
func TestStreamErrorText(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{errors.New("dial tcp 10.0.0.1:443: connect: connection refused"), "internal error; the server log has the details"},
		{&core.VendorError{Kind: core.ErrAuth, HTTPStatus: 401, Message: "invalid x-api-key sk-test-1234"}, "the vendor did not accept the key bobr holds for it"},
		{&core.VendorError{Kind: core.ErrBilling, HTTPStatus: 400, Message: "account acct-9 of ops@example.com is out of credit"}, "the vendor account is out of credit or over its quota"},
		{&core.VendorError{Kind: core.ErrServer, Message: "overloaded"}, "overloaded"},
		{&core.VendorError{Kind: core.ErrTimeout}, "timeout"},
		{core.Errorf(core.ErrInvalid, "model small-9 is not defined"), "model small-9 is not defined"},
	} {
		rec := httptest.NewRecorder()
		if err := anthropic.NewStreamWriter(rec, "msg_1", "small-1").End(c.err); err != nil {
			t.Fatal(err)
		}
		evs := inEvents(t, rec.Body.String())
		if len(evs) != 1 || inGet(evs[0].data, "error", "message") != c.want {
			t.Errorf("%v: %s, want message %q", c.err, rec.Body, c.want)
		}
		for _, leak := range []string{"10.0.0.1", "sk-test", "example.com"} {
			if strings.Contains(rec.Body.String(), leak) {
				t.Errorf("%v: the stream holds %q: %s", c.err, leak, rec.Body)
			}
		}
	}
}

// TestStreamErrorTypes checks the error.type each error is named by.
func TestStreamErrorTypes(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&core.VendorError{Kind: core.ErrRateLimit}, "rate_limit_error"},
		{&core.VendorError{Kind: core.ErrTimeout}, "timeout_error"},
		{&core.VendorError{Kind: core.ErrBadRequest}, "invalid_request_error"},
		{&core.VendorError{Kind: core.ErrRefused}, "invalid_request_error"},
		{&core.VendorError{Kind: core.ErrContextLength}, "invalid_request_error"},
		{&core.VendorError{Kind: core.ErrUnavailable}, "not_found_error"},
		{&core.VendorError{Kind: core.ErrAuth}, "api_error"},
		{&core.VendorError{Kind: core.ErrBilling}, "api_error"},
		{&core.VendorError{Kind: core.ErrServer}, "api_error"},
		{core.Errorf(core.ErrInvalid, "bad"), "invalid_request_error"},
		{core.Errorf(core.ErrNotFound, "gone"), "not_found_error"},
		{json.Unmarshal([]byte("{"), new(any)), "api_error"},
	} {
		rec := httptest.NewRecorder()
		if err := anthropic.NewStreamWriter(rec, "msg_1", "small-1").End(c.err); err != nil {
			t.Fatal(err)
		}
		evs := inEvents(t, rec.Body.String())
		if len(evs) != 1 || inGet(evs[0].data, "error", "type") != c.want || inGet(evs[0].data, "error", "message") == "" {
			t.Errorf("%v: %s, want %s", c.err, rec.Body, c.want)
		}
	}
}

// TestMessageIDs: an answer in Anthropic's format always carries a msg_ id, plain and streamed. A vendor's own
// msg_ id is kept; an OpenAI-format vendor's id, or a cache hit's chatcmpl-<call id>, becomes msg_<the rest>.
func TestMessageIDs(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		{"msg_01XFDUDYJgAACzvnptvVoYEL", "msg_01XFDUDYJgAACzvnptvVoYEL"},
		{"chatcmpl-0190a5c4-8e2b-7c3d-9f00-123456789abc", "msg_0190a5c4-8e2b-7c3d-9f00-123456789abc"},
		{"resp_abc", "msg_resp_abc"},
	} {
		out, err := anthropic.EncodeResponse(&core.Response{ID: c.id, FinishReason: "stop"}, "small-1")
		if err != nil {
			t.Fatal(err)
		}
		var msg struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(out, &msg); err != nil || msg.ID != c.want {
			t.Errorf("EncodeResponse id %q: %s (%v), want %q", c.id, out, err, c.want)
		}

		// Streamed: the chunk's id, and the writer's own id when the chunk has none.
		for _, chunkID := range []string{c.id, ""} {
			rec := httptest.NewRecorder()
			writerID := "msg_fallback"
			if chunkID == "" {
				writerID = c.id
			}
			s := anthropic.NewStreamWriter(rec, writerID, "small-1")
			if err := s.Write(&core.Chunk{ID: chunkID, Content: []core.ContentPart{{Type: core.PartText, Text: "Hi"}}}); err != nil {
				t.Fatal(err)
			}
			if err := s.End(nil); err != nil {
				t.Fatal(err)
			}
			evs := inEvents(t, rec.Body.String())
			if evs[0].name != "message_start" || inGet(evs[0].data, "message", "id") != c.want {
				t.Errorf("stream with chunk id %q, writer id %q: message_start %v, want id %q", chunkID, writerID, evs[0].data, c.want)
			}
		}
	}
}
