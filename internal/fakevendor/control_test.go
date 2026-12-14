// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// A test-only format and control, added the way a workstream adds its own.
func init() {
	addFormat("GET /v1/things/{id}", format{fail: openAIFail, answer: func(w http.ResponseWriter, req Request, _ Reply) {
		writeJSON(w, http.StatusOK, map[string]string{"id": req.in.PathValue("id")})
	}})
	addControl("echo", func(_ *Vendor, w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"path": r.URL.Path})
	})
}

// fakeCall sends a request to v and returns the status, the headers and the body; header holds name, value pairs.
func fakeCall(t *testing.T, v *Vendor, method, path, body string, header ...string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, v.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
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
	return resp.StatusCode, resp.Header, b
}

// fakeJSON decodes b, failing the test when it is not JSON.
func fakeJSON(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return m
}

// chatFor is a chat body for model whose one user message is prompt.
func chatFor(model, prompt string) string {
	return fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":%q}]}`, model, prompt)
}

// chatText is the assistant text of an OpenAI chat answer.
func chatText(t *testing.T, b []byte) string {
	t.Helper()
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(b, &out); err != nil || len(out.Choices) != 1 {
		t.Fatalf("not a chat answer: %s", b)
	}
	return out.Choices[0].Message.Content
}

// chatUsage is the usage object of an OpenAI chat answer.
func chatUsage(t *testing.T, b []byte) map[string]any {
	t.Helper()
	u, ok := fakeJSON(t, b)["usage"].(map[string]any)
	if !ok {
		t.Fatalf("no usage: %s", b)
	}
	return u
}

const defaultText = "Hello from the fake vendor."

func TestControlScriptCountThenDefault(t *testing.T) {
	v := Start(t)
	status, _, body := fakeCall(t, v, "POST", "/_fake/script", `[{"status": 500, "count": 2}, {"text": "third"}]`)
	if status != 200 || string(body) != `{"queued":3}` {
		t.Fatalf("script: %d %s", status, body)
	}
	for i := range 2 {
		status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
		e, _ := fakeJSON(t, body)["error"].(map[string]any)
		if status != 500 || e["message"] != "fake vendor error 500" || e["type"] != "fake_error" {
			t.Fatalf("answer %d: %d %s", i, status, body)
		}
	}
	for _, want := range []string{"third", defaultText} {
		if status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 || chatText(t, body) != want {
			t.Fatalf("want %q: %d %s", want, status, body)
		}
	}
}

func TestControlScriptPath(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/_fake/script", `[{"path": "/v1/embeddings", "status": 503}]`)
	if status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 || chatText(t, body) != defaultText {
		t.Fatalf("chat took the embeddings entry: %d %s", status, body)
	}
	if status, _, body := fakeCall(t, v, "POST", "/v1/embeddings", `{"model":"e-1","input":"a"}`); status != 503 {
		t.Fatalf("embeddings: %d %s", status, body)
	}
	if status, _, _ := fakeCall(t, v, "POST", "/v1/embeddings", `{"model":"e-1","input":"a"}`); status != 200 {
		t.Fatalf("the entry was taken twice: %d", status)
	}
}

func TestControlDefault(t *testing.T) {
	v := Start(t)
	if status, _, body := fakeCall(t, v, "PUT", "/_fake/default", `{"status": 503}`); status != 200 || string(body) != `{}` {
		t.Fatalf("default: %d %s", status, body)
	}
	for range 2 {
		if status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 503 {
			t.Fatalf("status %d, want the default 503", status)
		}
	}
	fakeCall(t, v, "PUT", "/_fake/default", `{}`)
	if status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 || chatText(t, body) != defaultText {
		t.Fatalf("after {}: %d %s", status, body)
	}
}

func TestControlHeadersAndRetryAfter(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/_fake/script", `[{"status": 429, "retry_after": "7", "headers": {"X-Fake-Trace": "t-1"}}, {"headers": {"X-Fake-Trace": "t-2"}}]`)
	status, h, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
	if status != 429 || h.Get("Retry-After") != "7" || h.Get("X-Fake-Trace") != "t-1" {
		t.Fatalf("429: %d %v", status, h)
	}
	if status, h, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 || h.Get("X-Fake-Trace") != "t-2" {
		t.Fatalf("200: %d %v", status, h)
	}
}

// streamData opens a streamed chat request and returns each event's data until the body ends, and how long the
// first event took.
func streamData(t *testing.T, v *Vendor) ([]string, time.Duration) {
	t.Helper()
	start := time.Now()
	resp, err := http.Post(v.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"m-1","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var data []string
	var first time.Duration
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			if data == nil {
				first = time.Since(start)
			}
			data = append(data, d)
		}
	}
	return data, first
}

func TestControlDelayBeforeFirstChunk(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/_fake/script", `[{"delay": "200ms"}]`)
	data, first := streamData(t, v)
	if first < 200*time.Millisecond || len(data) == 0 || data[len(data)-1] != "[DONE]" {
		t.Fatalf("first chunk after %v, events %q", first, data)
	}
}

func TestControlStreamBreakAfter(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/_fake/script", `[{"stream": {"pieces": ["a", "b", "c"], "gap": "1ms", "break_after": 1}}]`)
	data, _ := streamData(t, v)
	if len(data) != 2 || !strings.Contains(data[1], `"content":"a"`) {
		t.Fatalf("events %q, want the role chunk and one piece", data)
	}
}

func TestControlStreamReasoning(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/_fake/script", `[{"stream": {"reasoning": ["r1", "r2"], "pieces": ["a"]}}]`)
	data, _ := streamData(t, v)
	if len(data) < 4 || !strings.Contains(data[1], `"reasoning_content":"r1"`) || !strings.Contains(data[2], `"reasoning_content":"r2"`) ||
		!strings.Contains(data[3], `"content":"a"`) {
		t.Fatalf("events %q, want the role chunk, the two reasoning pieces, then the text", data)
	}
}

func TestControlUsageCost(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/_fake/script", `[{"usage": {"prompt": 10, "completion": 2, "cost": 0.25}}, {}]`)
	_, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
	if u := chatUsage(t, body); u["cost"] != 0.25 || u["prompt_tokens"] != 10.0 || u["completion_tokens"] != 2.0 {
		t.Fatalf("usage = %v", u)
	}
	_, _, body = fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
	if _, ok := chatUsage(t, body)["cost"]; ok {
		t.Fatalf("a usage without cost has one: %s", body)
	}
}

func TestControlCompletionSpan(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "PUT", "/_fake/default", `{"usage": {"prompt": 3, "completion": 5, "completion_span": 10}}`)
	completion := func(prompt string) float64 {
		_, _, body := fakeCall(t, v, "POST", "/v1/chat/completions",
			fmt.Sprintf(`{"model":"m-1","messages":[{"role":"user","content":"first"},{"role":"assistant","content":"x"},{"role":"user","content":[{"type":"text","text":%q}]}]}`, prompt))
		return chatUsage(t, body)["completion_tokens"].(float64)
	}
	want := func(prompt string) float64 {
		sum := sha256.Sum256([]byte(prompt))
		return float64(5 + binary.BigEndian.Uint32(sum[:4])%10)
	}
	a, again, b := completion("tell me a story"), completion("tell me a story"), completion("tell me a joke")
	if a != again || a == b || a != want("tell me a story") || b != want("tell me a joke") {
		t.Fatalf("completions %v, %v, %v; want %v, %v", a, again, b, want("tell me a story"), want("tell me a joke"))
	}
}

func TestControlRequests(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/v1/chat/completions?trace=1", chatFor("m-1", "hi"), "Authorization", "Bearer sk-x")
	fakeCall(t, v, "POST", "/v1/embeddings", `{"model":"e-1","input":"a"}`)
	fakeCall(t, v, "POST", "/v1/chat/completions", "not json")
	fakeCall(t, v, "PUT", "/_fake/default", `{}`)

	_, _, body := fakeCall(t, v, "GET", "/_fake/requests?path=/v1/chat/completions", "")
	var out struct {
		Count    int `json:"count"`
		Requests []struct {
			Method     string            `json:"method"`
			Path       string            `json:"path"`
			Query      string            `json:"query"`
			Headers    map[string]string `json:"headers"`
			Body       any               `json:"body"`
			ReceivedAt string            `json:"received_at"`
			AnsweredAt *string           `json:"answered_at"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Count != 2 || len(out.Requests) != 2 {
		t.Fatalf("requests: %s", body)
	}
	first, second := out.Requests[0], out.Requests[1]
	if first.Method != "POST" || first.Path != "/v1/chat/completions" || first.Query != "trace=1" ||
		first.Headers["Authorization"] != "Bearer sk-x" || second.Query != "" {
		t.Fatalf("requests: %s", body)
	}
	if m, ok := first.Body.(map[string]any); !ok || m["model"] != "m-1" {
		t.Fatalf("a JSON body is not JSON: %s", body)
	}
	if second.Body != "not json" {
		t.Fatalf("a text body is not a string: %s", body)
	}
	for _, r := range out.Requests {
		got, err := time.Parse(time.RFC3339Nano, r.ReceivedAt)
		if err != nil || r.AnsweredAt == nil || !strings.HasSuffix(r.ReceivedAt, "Z") {
			t.Fatalf("times: %s", body)
		}
		if done, err := time.Parse(time.RFC3339Nano, *r.AnsweredAt); err != nil || done.Before(got) {
			t.Fatalf("answered before received: %s", body)
		}
	}

	_, _, body = fakeCall(t, v, "GET", "/_fake/requests", "")
	if got := fakeJSON(t, body)["count"]; got != 3.0 {
		t.Fatalf("count %v, want 3: control requests are not logged: %s", got, body)
	}
}

// A logged body that is JSON but holds bad UTF-8 in a string is listed as text, so the log stays valid JSON.
func TestControlRequestsBadUTF8(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "POST", "/hook/utf", "{\"s\":\"\xff\xfe\"}")
	_, _, body := fakeCall(t, v, "GET", "/_fake/requests", "")
	if !utf8.Valid(body) {
		t.Fatalf("the log is not valid UTF-8: %q", body)
	}
	reqs, _ := fakeJSON(t, body)["requests"].([]any)
	if len(reqs) != 1 {
		t.Fatalf("requests: %s", body)
	}
	if got, _ := reqs[0].(map[string]any)["body"].(string); got != "{\"s\":\"\ufffd\ufffd\"}" {
		t.Fatalf("body %q, want the text with U+FFFD for each bad byte", got)
	}
}

// A path not in clean form is a path the fake does not know: it is logged and takes a queued reply, not
// redirected to the clean path.
func TestUncleanPathIsUnknown(t *testing.T) {
	v := Start(t)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	paths := []string{"//v1/chat/completions", "/v1/./chat/completions", "/v1/x/../chat/completions", "/v1/chat//completions"}
	v.Script(Reply{Body: `{"from":"queue"}`})
	for i, p := range paths {
		resp, err := c.Post(v.URL+p, "application/json", strings.NewReader(chatFor("m-1", "hi")))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := http.StatusNotFound
		if i == 0 {
			want = http.StatusOK // takes the queued reply's body
		}
		if resp.StatusCode != want {
			t.Fatalf("%s: %d %s, want %d", p, resp.StatusCode, b, want)
		}
	}
	reqs := v.Requests()
	if len(reqs) != len(paths) {
		t.Fatalf("%d requests logged, want %d", len(reqs), len(paths))
	}
	for i, r := range reqs {
		if r.Path != paths[i] || r.Pattern != "" {
			t.Fatalf("request %d: path %q pattern %q", i, r.Path, r.Pattern)
		}
	}
}

// Listen answers nothing until Serve, so a request that comes in first meets the fields set in between.
func TestListenAnswersAfterServe(t *testing.T) {
	v, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	got := make(chan int, 1)
	go func() {
		resp, err := http.Post(v.URL+"/v1/chat/completions", "application/json", strings.NewReader(chatFor("m-1", "hi")))
		if err != nil {
			got <- 0
			return
		}
		resp.Body.Close()
		got <- resp.StatusCode
	}()
	select {
	case status := <-got:
		t.Fatalf("answered %d before Serve", status)
	case <-time.After(200 * time.Millisecond):
	}
	v.Key = "sk-a"
	v.Serve()
	if status := <-got; status != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401: the key set before Serve was not checked", status)
	}
}

func TestControlReset(t *testing.T) {
	v := Start(t)
	var hooked atomic.Int32
	v.OnReset = append(v.OnReset, func() { hooked.Add(1) })
	fakeCall(t, v, "POST", "/_fake/script", `[{"text": "queued"}]`)
	fakeCall(t, v, "PUT", "/_fake/default", `{"status": 503}`)
	fakeCall(t, v, "PUT", "/_fake/models", `[{"id": "m-1"}]`)
	fakeCall(t, v, "PUT", "/_fake/missing", `["m-1"]`)
	fakeCall(t, v, "POST", "/hook", `{}`)
	if status, _, body := fakeCall(t, v, "POST", "/_fake/reset", ""); status != 200 || string(body) != `{}` || hooked.Load() != 1 {
		t.Fatalf("reset: %d %s, OnReset ran %d times", status, body, hooked.Load())
	}
	if _, _, body := fakeCall(t, v, "GET", "/_fake/requests", ""); string(body) != `{"count":0,"requests":[]}` {
		t.Fatalf("log after reset: %s", body)
	}
	if _, _, body := fakeCall(t, v, "GET", "/v1/models", ""); string(body) != `{"data":[],"object":"list"}` {
		t.Fatalf("models after reset: %s", body)
	}
	if status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 || chatText(t, body) != defaultText {
		t.Fatalf("after reset: %d %s", status, body)
	}
}

func TestControlBadBodies(t *testing.T) {
	v := Start(t)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/_fake/script", `[{"stauts": 500}]`},
		{"POST", "/_fake/script", `[{"delay": "soon"}]`},
		{"POST", "/_fake/script", `[{"stream": {"gap": "-1s"}}]`},
		{"POST", "/_fake/script", `[{"count": 0}]`},
		{"POST", "/_fake/script", `[{"status": 42}]`},
		{"POST", "/_fake/script", `[{"headers": {"Bad Name": "x"}}]`},
		{"POST", "/_fake/script", `{"status": 500}`},
		{"POST", "/_fake/script", `[] []`},
		{"POST", "/_fake/script", ``},
		{"PUT", "/_fake/default", `{"delay": "300"}`},
		{"PUT", "/_fake/default", `{"count": 2}`},
		{"PUT", "/_fake/default", `{"usage": {"promt": 1}}`},
		{"PUT", "/_fake/models", `[{"name": "m-1"}]`},
		{"PUT", "/_fake/missing", `"m-1"`},
	} {
		status, _, body := fakeCall(t, v, c.method, c.path, c.body)
		if e, _ := fakeJSON(t, body)["error"].(string); status != 400 || e == "" {
			t.Fatalf("%s %s %s: %d %s", c.method, c.path, c.body, status, body)
		}
	}
	if status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 || chatText(t, body) != defaultText {
		t.Fatalf("a refused body changed the fake: %d %s", status, body)
	}
	if status, h, body := fakeCall(t, v, "GET", "/_fake/script", ""); status != 405 || h.Get("Allow") != "POST" || fakeJSON(t, body)["error"] == nil {
		t.Fatalf("wrong method: %d %s", status, body)
	}
	if status, _, body := fakeCall(t, v, "GET", "/_fake/nope", ""); status != 404 || fakeJSON(t, body)["error"] == nil {
		t.Fatalf("unknown control: %d %s", status, body)
	}
	if n := len(v.Requests()); n != 1 {
		t.Fatalf("%d requests logged, want only the chat", n)
	}
}

func TestControlModels(t *testing.T) {
	v := Start(t)
	v.Key = "sk-fake-a"
	if status, _, body := fakeCall(t, v, "GET", "/v1/models", "", "Authorization", "Bearer sk-fake-a"); status != 200 || string(body) != `{"data":[],"object":"list"}` {
		t.Fatalf("before a list: %d %s", status, body)
	}
	fakeCall(t, v, "PUT", "/_fake/models", `[{"id": "m-a", "created": 1767225600, "owned_by": "acme", "display_name": "Model A"}, {"id": "m-b"}]`)
	_, _, body := fakeCall(t, v, "GET", "/v1/models", "", "Authorization", "Bearer sk-fake-a")
	want := `{"data":[{"created":1767225600,"id":"m-a","object":"model","owned_by":"acme"},{"created":0,"id":"m-b","object":"model","owned_by":"fake"}],"object":"list"}`
	if string(body) != want {
		t.Fatalf("OpenAI shape:\n got %s\nwant %s", body, want)
	}
	_, _, body = fakeCall(t, v, "GET", "/v1/models", "", "x-api-key", "sk-fake-a", "anthropic-version", "2023-06-01")
	want = `{"data":[{"created_at":"2026-01-01T00:00:00Z","display_name":"Model A","id":"m-a","type":"model"},` +
		`{"created_at":"1970-01-01T00:00:00Z","display_name":"m-b","id":"m-b","type":"model"}],"first_id":"m-a","has_more":false,"last_id":"m-b"}`
	if string(body) != want {
		t.Fatalf("Anthropic shape:\n got %s\nwant %s", body, want)
	}
	if status, _, _ := fakeCall(t, v, "GET", "/v1/models", ""); status != 401 {
		t.Fatalf("without the key: %d", status)
	}
	if n := len(v.Requests()); n != 4 {
		t.Fatalf("%d requests logged, want the 4 model lists", n)
	}
}

func TestControlMissing(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "PUT", "/_fake/missing", `["old-1"]`)
	fakeCall(t, v, "POST", "/_fake/script", `[{"text": "kept"}]`)
	for _, path := range []string{"/v1/chat/completions", "/v1/embeddings"} {
		status, _, body := fakeCall(t, v, "POST", path, `{"model":"old-1","input":"a","messages":[]}`)
		if want := `{"error":{"code":"model_not_found","message":"The model old-1 does not exist","type":"invalid_request_error"}}`; status != 404 || string(body) != want {
			t.Fatalf("%s: %d %s", path, status, body)
		}
	}
	status, _, body := fakeCall(t, v, "POST", "/v1/messages", `{"model":"old-1","max_tokens":5,"messages":[]}`)
	if want := `{"error":{"message":"model: old-1","type":"not_found_error"},"type":"error"}`; status != 404 || string(body) != want {
		t.Fatalf("messages: %d %s", status, body)
	}
	if status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("new-1", "hi")); status != 200 || chatText(t, body) != "kept" {
		t.Fatalf("another model: %d %s; a missing model must not take the scripted reply", status, body)
	}
	fakeCall(t, v, "PUT", "/_fake/missing", `[]`)
	if status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("old-1", "hi")); status != 200 {
		t.Fatalf("after []: %d", status)
	}
	if n := len(v.Requests()); n != 5 {
		t.Fatalf("%d requests logged, want 5", n)
	}
}

func TestControlHookReceiver(t *testing.T) {
	v := Start(t)
	v.Key = "sk-fake-a"
	fakeCall(t, v, "POST", "/_fake/script", `[{"status": 500}]`)
	if status, _, body := fakeCall(t, v, "POST", "/hook/changes", `{"event":"changed"}`); status != 200 || string(body) != `{}` {
		t.Fatalf("hook: %d %s", status, body)
	}
	if status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer sk-fake-a"); status != 500 {
		t.Fatalf("chat: %d, want the scripted 500", status)
	}
	_, _, body := fakeCall(t, v, "GET", "/_fake/requests?path=/hook/changes", "")
	var out struct {
		Count    int `json:"count"`
		Requests []struct {
			Method string         `json:"method"`
			Body   map[string]any `json:"body"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Count != 1 || out.Requests[0].Method != "POST" || out.Requests[0].Body["event"] != "changed" {
		t.Fatalf("hook requests: %s", body)
	}
}

func TestMaxInFlight(t *testing.T) {
	v := Start(t)
	v.MaxInFlight = 1
	fakeCall(t, v, "PUT", "/_fake/default", `{"delay": "300ms"}`)
	first := make(chan int)
	go func() {
		resp, err := http.Post(v.URL+"/v1/chat/completions", "application/json", strings.NewReader(chatFor("m-1", "hi")))
		if err != nil {
			first <- 0
			return
		}
		resp.Body.Close()
		first <- resp.StatusCode
	}()
	for deadline := time.Now().Add(5 * time.Second); len(v.Requests()) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first request never arrived")
		}
	}
	status, h, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
	if e, _ := fakeJSON(t, body)["error"].(map[string]any); status != 429 || h.Get("Retry-After") != "1" || e["message"] != "fake vendor error 429" {
		t.Fatalf("second: %d %v %s", status, h, body)
	}
	if got := <-first; got != 200 {
		t.Fatalf("first: %d", got)
	}
	if status, _, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi")); status != 200 {
		t.Fatalf("after the first ended: %d", status)
	}
}

// A gap in a stream ends when the client leaves, so the request frees its in-flight slot at once.
func TestStreamGapEndsWithTheClient(t *testing.T) {
	for _, c := range []struct{ name, path, body string }{
		{"openai", "/v1/chat/completions", `{"model":"m-1","stream":true,"messages":[]}`},
		{"gemini", "/v1beta/models/m-1:streamGenerateContent", `{"contents":[]}`},
		{"bedrock", bedrockStreamPath, `{"messages":[]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := Start(t)
			v.MaxInFlight = 1
			v.Script(Reply{Stream: &StreamReply{Pieces: []string{"first", "second"}, Gap: time.Minute}})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, "POST", v.URL+c.path, strings.NewReader(c.body))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var seen []byte
			for buf := make([]byte, 256); !strings.Contains(string(seen), "first"); {
				n, err := resp.Body.Read(buf)
				seen = append(seen, buf[:n]...)
				if err != nil {
					t.Fatalf("%d %v before the first piece: %q", resp.StatusCode, err, seen)
				}
			}
			cancel() // now in the gap before "second"
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
				if status == http.StatusOK {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("still %d %s: the gone stream holds its in-flight slot", status, b)
				}
			}
		})
	}
}

// A request refused for its key gets no rate-limit headers and uses up none of the limit.
func TestRateLimitSkipsARefusedKey(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	v.RateLimit.Requests = 3
	if now := time.Now().UTC(); now.Second() >= 58 {
		time.Sleep(now.Truncate(time.Minute).Add(time.Minute).Sub(now)) // keep the calls in one minute
	}
	status, h, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
	if status != http.StatusUnauthorized || h.Get("x-ratelimit-limit-requests") != "" {
		t.Fatalf("no key: %d %v", status, h)
	}
	status, h, _ = fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer sk-a")
	if status != http.StatusOK || h.Get("x-ratelimit-remaining-requests") != "2" {
		t.Fatalf("first good call: %d, remaining %q, want 2", status, h.Get("x-ratelimit-remaining-requests"))
	}
}

// A usage set in Go that the routes would refuse answers 500 instead of a negative token count.
func TestUsageFromGoIsChecked(t *testing.T) {
	v := Start(t)
	v.Script(Reply{Usage: &Usage{Prompt: 10, Cached: 8, CacheWrite: 5}})
	status, _, b := fakeCall(t, v, "POST", "/v1/messages", `{"model":"m-1","max_tokens":5,"messages":[]}`)
	if status != http.StatusInternalServerError {
		t.Fatalf("scripted usage: %d %s, want 500", status, b)
	}
	v.UsageFor = func(Request) *Usage { return &Usage{Prompt: 4, Completion: -1} }
	status, _, b = fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
	if status != http.StatusInternalServerError {
		t.Fatalf("UsageFor: %d %s, want 500", status, b)
	}
}

func TestRateLimitHeaders(t *testing.T) {
	v := Start(t)
	v.RateLimit.Requests, v.RateLimit.Tokens = 3, 40
	if now := time.Now().UTC(); now.Second() >= 58 {
		time.Sleep(now.Truncate(time.Minute).Add(time.Minute).Sub(now)) // keep the three in one minute
	}
	reset := regexp.MustCompile(`^[0-9]+s$`)
	for i, want := range []string{"2", "1", "0"} {
		_, h, _ := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
		wantTokens := []string{"23", "6", "0"}[i] // 17 tokens per default answer
		if h.Get("x-ratelimit-limit-requests") != "3" || h.Get("x-ratelimit-remaining-requests") != want ||
			!reset.MatchString(h.Get("x-ratelimit-reset-requests")) || h.Get("x-ratelimit-limit-tokens") != "40" ||
			h.Get("x-ratelimit-remaining-tokens") != wantTokens || !reset.MatchString(h.Get("x-ratelimit-reset-tokens")) {
			t.Fatalf("answer %d headers: %v", i, h)
		}
	}
	if _, h, _ := fakeCall(t, v, "POST", "/v1/messages", `{"model":"m-1","max_tokens":5,"messages":[]}`); h.Get("x-ratelimit-limit-requests") != "" {
		t.Fatalf("an Anthropic answer has OpenAI's rate-limit headers: %v", h)
	}
}

func TestHookPatternFormat(t *testing.T) {
	v := Start(t)
	if status, _, body := fakeCall(t, v, "GET", "/v1/things/t-42", ""); status != 200 || string(body) != `{"id":"t-42"}` {
		t.Fatalf("things: %d %s", status, body)
	}
	fakeCall(t, v, "GET", "/v1/nothing", "")
	if got := v.Requests(); len(got) != 2 || got[0].Pattern != "GET /v1/things/{id}" || got[1].Pattern != "" {
		t.Fatalf("patterns %q, %q", got[0].Pattern, got[1].Pattern)
	}
}

func TestHookNamedControl(t *testing.T) {
	v := Start(t)
	for _, path := range []string{"/_fake/echo", "/_fake/echo/deeper"} {
		if status, _, body := fakeCall(t, v, "POST", path, ""); status != 200 || string(body) != `{"path":"`+path+`"}` {
			t.Fatalf("%s: %d %s", path, status, body)
		}
	}
	if n := len(v.Requests()); n != 0 {
		t.Fatalf("%d control requests logged", n)
	}
}

func TestHookUsageFor(t *testing.T) {
	v := Start(t)
	v.UsageFor = func(req Request) *Usage {
		if !strings.Contains(string(req.Body), "m-1") {
			return nil
		}
		return &Usage{Prompt: 99, Completion: 1}
	}
	v.Script(Reply{}, Reply{Usage: &Usage{Prompt: 7, Completion: 2}})
	for _, want := range []float64{99, 7} {
		_, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"))
		if got := chatUsage(t, body)["prompt_tokens"]; got != want {
			t.Fatalf("prompt_tokens %v, want %v: %s", got, want, body)
		}
	}
	_, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-2", "hi"))
	if got := chatUsage(t, body)["prompt_tokens"]; got != 12.0 {
		t.Fatalf("UsageFor's nil: prompt_tokens %v, want 12", got)
	}
}
