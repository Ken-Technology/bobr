// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// anthPost sends body to the fake's /v1/messages with the given headers, name, value pairs.
func anthPost(t *testing.T, v *Vendor, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+"/v1/messages", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

// anthJSON decodes b into any, for a deep comparison.
func anthJSON(t *testing.T, b string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(b), &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return v
}

const anthBody = `{"model":"m-1","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`

func TestAnthropicAnswer(t *testing.T) {
	v := Start(t)
	v.Script(Reply{Text: "Hi.", FinishReason: "length", Usage: &Usage{Prompt: 30, Completion: 9, Cached: 10, Reasoning: 4}})
	resp, body := anthPost(t, v, anthBody)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q: %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "msg_fake_") {
		t.Fatalf("id = %q", id)
	}
	delete(out, "id")
	want := anthJSON(t, `{"type":"message","role":"assistant","model":"m-1","content":[{"type":"text","text":"Hi."}],
		"stop_reason":"max_tokens","stop_sequence":null,
		"usage":{"input_tokens":20,"cache_creation_input_tokens":0,"cache_read_input_tokens":10,"output_tokens":9,
			"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0},
			"output_tokens_details":{"thinking_tokens":4}}}`)
	if !reflect.DeepEqual(any(out), want) {
		t.Fatalf("answer = %s", body)
	}

	// The default reply: the default text, end_turn, 12 and 5 tokens.
	_, body = anthPost(t, v, anthBody)
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	usage, _ := out["usage"].(map[string]any)
	if out["stop_reason"] != "end_turn" || usage["input_tokens"] != float64(12) || usage["output_tokens"] != float64(5) ||
		!strings.Contains(string(body), `"text":"Hello from the fake vendor."`) {
		t.Fatalf("default answer = %s", body)
	}
}

func TestAnthropicStreamAnswer(t *testing.T) {
	v := Start(t)
	v.Script(Reply{Text: "one two three", Usage: &Usage{Prompt: 12, Completion: 5, Reasoning: 2}})
	resp, body := anthPost(t, v, `{"model":"m-1","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	events := strings.Split(strings.TrimSuffix(string(body), "\n\n"), "\n\n")
	var names, texts []string
	for _, e := range events {
		lines := strings.Split(e, "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "event: ") || !strings.HasPrefix(lines[1], "data: ") {
			t.Fatalf("event %q", e)
		}
		name := strings.TrimPrefix(lines[0], "event: ")
		var data map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[1], "data: ")), &data); err != nil || data["type"] != name {
			t.Fatalf("event %q: %v", e, err)
		}
		names = append(names, name)
		switch name {
		case "message_start":
			msg, _ := data["message"].(map[string]any)
			usage, _ := msg["usage"].(map[string]any)
			if id, _ := msg["id"].(string); !strings.HasPrefix(id, "msg_fake_") || msg["model"] != "m-1" || usage["input_tokens"] != float64(12) {
				t.Fatalf("message_start %s", lines[1])
			}
		case "content_block_delta":
			delta, _ := data["delta"].(map[string]any)
			texts = append(texts, delta["text"].(string))
		case "message_delta":
			want := anthJSON(t, `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},
				"usage":{"output_tokens":5,"output_tokens_details":{"thinking_tokens":2}}}`)
			if !reflect.DeepEqual(any(data), want) {
				t.Fatalf("message_delta %s", lines[1])
			}
		}
	}
	wantNames := []string{"message_start", "content_block_start", "ping", "content_block_delta", "content_block_delta",
		"content_block_delta", "content_block_stop", "message_delta", "message_stop"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("events = %v", names)
	}
	if !reflect.DeepEqual(texts, []string{"one ", "two ", "three"}) {
		t.Fatalf("texts = %q", texts)
	}
}

func TestAnthropicFail(t *testing.T) {
	v := Start(t)
	v.Script(Reply{Status: 429, RetryAfter: "3"})
	resp, body := anthPost(t, v, anthBody)
	if resp.StatusCode != 429 || resp.Header.Get("request-id") != "req_fake" || resp.Header.Get("Retry-After") != "3" {
		t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
	}
	want := anthJSON(t, `{"type":"error","error":{"type":"rate_limit_error","message":"fake vendor error 429"},"request_id":"req_fake"}`)
	if !reflect.DeepEqual(anthJSON(t, string(body)), want) {
		t.Fatalf("body = %s", body)
	}
	for status, errType := range map[int]string{400: "invalid_request_error", 402: "billing_error", 403: "permission_error",
		404: "not_found_error", 413: "request_too_large", 500: "api_error", 504: "timeout_error", 529: "overloaded_error"} {
		v.Script(Reply{Status: status})
		resp, body := anthPost(t, v, anthBody)
		if resp.StatusCode != status || !strings.Contains(string(body), `"type":"`+errType+`"`) {
			t.Errorf("status %d: %d %s", status, resp.StatusCode, body)
		}
	}
}

func TestAnthropicKey(t *testing.T) {
	v := Start(t)
	v.Key = "sk-b"
	v.Script(Reply{Text: "for the request with the key"})
	resp, body := anthPost(t, v, anthBody)
	if resp.StatusCode != 401 || !strings.Contains(string(body), `"type":"authentication_error"`) {
		t.Fatalf("without the key: %d %s", resp.StatusCode, body)
	}
	resp, body = anthPost(t, v, anthBody, "x-api-key", "sk-b")
	if resp.StatusCode != 200 || !strings.Contains(string(body), "for the request with the key") {
		t.Fatalf("with the key: %d %s", resp.StatusCode, body)
	}
}

// anthUsage sends a messages request, streamed or not, and returns the input usage of the answer: the usage
// object of a plain answer, or the usage of a streamed answer's message_start event.
func anthUsage(t *testing.T, v *Vendor, stream bool) map[string]any {
	t.Helper()
	body := anthBody
	if stream {
		body = `{"model":"m-1","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	}
	resp, b := anthPost(t, v, body)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	if !stream {
		var out struct {
			Usage map[string]any `json:"usage"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out.Usage
	}
	for e := range strings.SplitSeq(string(b), "\n\n") {
		data, ok := strings.CutPrefix(e, "event: message_start\ndata: ")
		if !ok {
			continue
		}
		var start struct {
			Message struct {
				Usage map[string]any `json:"usage"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(data), &start); err != nil {
			t.Fatal(err)
		}
		return start.Message.Usage
	}
	t.Fatalf("no message_start: %s", b)
	return nil
}

func TestAnthropicCacheWrites(t *testing.T) {
	want := map[string]any{"input_tokens": 40.0, "cache_read_input_tokens": 20.0, "cache_creation_input_tokens": 40.0,
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 30.0, "ephemeral_1h_input_tokens": 10.0}}
	check := func(name string, got map[string]any) {
		t.Helper()
		delete(got, "output_tokens")
		delete(got, "output_tokens_details")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: usage %v, want %v", name, got, want)
		}
	}

	// A scripted entry's usage, plain and streamed.
	v := Start(t)
	entry := `{"usage": {"prompt": 100, "completion": 5, "cached": 20, "cache_write": 30, "cache_write_long": 10}}`
	if status, _, body := fakeCall(t, v, "POST", "/_fake/script", "["+entry+","+entry+"]"); status != 200 {
		t.Fatalf("script: %d %s", status, body)
	}
	check("plain", anthUsage(t, v, false))
	check("streamed", anthUsage(t, v, true))

	// The same usage from a rule.
	fakeCall(t, v, "PUT", "/_fake/rules", "["+entry+"]")
	check("rule", anthUsage(t, v, false))

	// The same usage from UsageFor.
	u := Start(t)
	u.UsageFor = func(Request) *Usage {
		return &Usage{Prompt: 100, Completion: 5, Cached: 20, CacheWrite: 30, CacheWriteLong: 10}
	}
	check("UsageFor plain", anthUsage(t, u, false))
	check("UsageFor streamed", anthUsage(t, u, true))

	// No cache writes: as before, plus a cache_creation object with two zeros.
	want = map[string]any{"input_tokens": 12.0, "cache_read_input_tokens": 0.0, "cache_creation_input_tokens": 0.0,
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 0.0, "ephemeral_1h_input_tokens": 0.0}}
	check("default plain", anthUsage(t, Start(t), false))
	check("default streamed", anthUsage(t, Start(t), true))
}

func TestCacheWriteEntryChecks(t *testing.T) {
	v := Start(t)
	for _, usage := range []string{
		`{"prompt": 100, "cache_write": 200}`,
		`{"prompt": 100, "cached": 50, "cache_write": 30, "cache_write_long": 21}`,
		`{"prompt": 100, "cache_write_long": 101}`,
		`{"prompt": 10, "cached": 11}`,
		`{"prompt": 100, "cache_write": -1}`,
		`{"prompt": 100, "cache_write_long": -5}`,
		`{"prompt": -1}`,
		`{"prompt": 100, "cache_write": "30"}`,
	} {
		for _, c := range []struct{ method, path, body string }{
			{"POST", "/_fake/script", `[{"usage": ` + usage + `}]`},
			{"PUT", "/_fake/default", `{"usage": ` + usage + `}`},
			{"PUT", "/_fake/rules", `[{"usage": ` + usage + `}]`},
		} {
			status, _, body := fakeCall(t, v, c.method, c.path, c.body)
			if e, _ := fakeJSON(t, body)["error"].(string); status != 400 || e == "" {
				t.Fatalf("%s %s %s: %d %s", c.method, c.path, usage, status, body)
			}
		}
	}
	// Nothing was queued, and the default and the rules are as they were.
	if got := anthUsage(t, v, false)["input_tokens"]; got != 12.0 {
		t.Fatalf("input_tokens %v after refused entries", got)
	}
	// Reads and writes that add up to exactly prompt are fine.
	if status, _, body := fakeCall(t, v, "POST", "/_fake/script", `[{"usage": {"prompt": 60, "cached": 20, "cache_write": 30, "cache_write_long": 10}}]`); status != 200 {
		t.Fatalf("exact: %d %s", status, body)
	}
	if got := anthUsage(t, v, false)["input_tokens"]; got != 0.0 {
		t.Fatalf("input_tokens %v, want 0", got)
	}
}
