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
