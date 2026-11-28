// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor_test

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func post(t *testing.T, c *http.Client, url, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-test")
	resp, err := c.Do(req)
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

const chatBody = `{"model":"m-1","messages":[{"role":"user","content":"hi"}]}`

func TestDefaultAnswer(t *testing.T) {
	v := fakevendor.Start(t)
	resp, body := post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q: %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var out struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		Model   string `json:"model"`
		Choices []struct {
			Index   int `json:"index"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if !strings.HasPrefix(out.ID, "chatcmpl-fake-") || out.Object != "chat.completion" || out.Created == 0 || out.Model != "m-1" {
		t.Fatalf("answer = %s", body)
	}
	if len(out.Choices) != 1 || out.Choices[0].Message.Role != "assistant" ||
		out.Choices[0].Message.Content != "Hello from the fake vendor." || out.Choices[0].FinishReason != "stop" {
		t.Fatalf("choices = %s", body)
	}
	if out.Usage.PromptTokens != 12 || out.Usage.CompletionTokens != 5 || out.Usage.TotalTokens != 17 {
		t.Fatalf("usage = %+v", out.Usage)
	}
}

func TestScriptInOrderThenDefault(t *testing.T) {
	v := fakevendor.Start(t)
	v.Script(fakevendor.Reply{Text: "one"}, fakevendor.Reply{Text: "two", FinishReason: "length",
		Usage: &fakevendor.Usage{Prompt: 100, Completion: 30, Cached: 40, Reasoning: 10}})
	for i, want := range []string{"one", "two", "Hello from the fake vendor."} {
		_, body := post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) != 1 || out.Choices[0].Message.Content != want {
			t.Fatalf("answer %d = %s, want %q", i, body, want)
		}
		if i == 1 && !strings.Contains(string(body), `"cached_tokens":40`) || i == 1 && !strings.Contains(string(body), `"finish_reason":"length"`) {
			t.Fatalf("answer 2 = %s", body)
		}
	}
	v.SetDefault(fakevendor.Reply{Text: "new default"})
	if _, body := post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody); !strings.Contains(string(body), "new default") {
		t.Fatalf("after SetDefault: %s", body)
	}
}

func TestFailures(t *testing.T) {
	v := fakevendor.Start(t)
	v.Script(fakevendor.Reply{Status: 503},
		fakevendor.Reply{Status: 429, RetryAfter: "2", Body: `{"error":{"message":"slow down"}}`})

	resp, body := post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil || resp.StatusCode != 503 ||
		e.Error.Message != "fake vendor error 503" || e.Error.Type != "fake_error" {
		t.Fatalf("503: %d %s", resp.StatusCode, body)
	}

	resp, body = post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "2" || string(body) != `{"error":{"message":"slow down"}}` {
		t.Fatalf("429: %d %v %s", resp.StatusCode, resp.Header, body)
	}

	resp, _ = post(t, http.DefaultClient, v.URL+"/v1/nope", chatBody)
	if resp.StatusCode != 404 {
		t.Fatalf("unknown path: %d", resp.StatusCode)
	}
}

func TestDelay(t *testing.T) {
	v := fakevendor.Start(t)
	v.Script(fakevendor.Reply{Delay: 2 * time.Second})
	c := &http.Client{Timeout: 100 * time.Millisecond}
	req, _ := http.NewRequest("POST", v.URL+"/v1/chat/completions", strings.NewReader(chatBody))
	start := time.Now()
	_, err := c.Do(req)
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("err = %v, want a client timeout", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("the client waited %v", time.Since(start))
	}
}

func TestRequestsRecorded(t *testing.T) {
	v := fakevendor.Start(t)
	post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
	got := v.Requests()
	if len(got) != 1 {
		t.Fatalf("requests = %d", len(got))
	}
	r := got[0]
	if r.Method != "POST" || r.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer sk-test" || string(r.Body) != chatBody {
		t.Fatalf("request = %+v", r)
	}
}

// An isolated vendor answers under its own path prefix, which its URL ends with, as a plain one answers at the root.
// A request outside the prefix, as from another program that calls the port, is answered 421, takes no scripted reply
// and is kept in Strays, not in Requests.
func TestIsolatedCountsOnlyItsPath(t *testing.T) {
	v := fakevendor.StartIsolated(t)
	u, err := url.Parse(v.URL)
	if err != nil || !strings.HasPrefix(u.Path, "/c-") || len(u.Path) != len("/c-")+16 {
		t.Fatalf("URL %q: want a root URL that ends with /c- and 16 hex digits", v.URL)
	}
	v.Script(fakevendor.Reply{Text: "scripted"})
	root := "http://" + u.Host
	for _, p := range []string{"/v1/chat/completions", "/c-other/v1/chat/completions", u.Path + "x/v1/chat/completions"} {
		if resp, body := post(t, http.DefaultClient, root+p, chatBody); resp.StatusCode != http.StatusMisdirectedRequest {
			t.Fatalf("POST %s: status %d, want 421: %s", p, resp.StatusCode, body)
		}
	}
	resp, body := post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "scripted") {
		t.Fatalf("under the prefix: status %d, body %s; a stray must not take the scripted reply", resp.StatusCode, body)
	}
	if got := v.Requests(); len(got) != 1 || got[0].Path != "/v1/chat/completions" {
		t.Fatalf("requests = %+v, want the one under the prefix, with the path it routes on", got)
	}
	if got := v.Strays(); len(got) != 3 || got[0].Path != "/v1/chat/completions" || got[2].AnsweredAt.IsZero() {
		t.Fatalf("strays = %+v, want the three outside the prefix, answered", got)
	}
	v.Reset()
	if len(v.Strays()) != 0 {
		t.Fatal("Reset kept the strays")
	}
}

// With a Key the fake is as strict as a real vendor: a request without it gets OpenAI's 401 and takes no
// scripted reply; a request with it, as a Bearer token or bare in another header, is answered.
func TestKeyIsDemanded(t *testing.T) {
	v := fakevendor.Start(t)
	v.Key = "sk-fake-a"
	v.Script(fakevendor.Reply{Text: "scripted"})
	send := func(header, value string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", v.URL+"/v1/chat/completions", strings.NewReader(chatBody))
		if header != "" {
			req.Header.Set(header, value)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	for _, c := range [][2]string{{"", ""}, {"Authorization", "Bearer sk-wrong"}, {"Authorization", "sk-fake"}} {
		resp, body := send(c[0], c[1])
		var e struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		if resp.StatusCode != 401 || json.Unmarshal(body, &e) != nil || e.Error.Message == "" || e.Error.Type == "" {
			t.Fatalf("%v: status %d, body %s", c, resp.StatusCode, body)
		}
	}
	if resp, body := send("Authorization", "Bearer sk-fake-a"); resp.StatusCode != 200 || !strings.Contains(string(body), "scripted") {
		t.Fatalf("with the key: status %d, body %s; a refused request must not take the scripted reply", resp.StatusCode, body)
	}
	if resp, _ := send("api-key", "sk-fake-a"); resp.StatusCode != 200 {
		t.Fatalf("the bare key in api-key: status %d", resp.StatusCode)
	}
	if got := len(v.Requests()); got != 5 {
		t.Fatalf("%d requests recorded, want 5: refused ones are recorded too", got)
	}
}

// The built answer has the fields a real OpenAI answer has, so a client that reads them is tested too.
func TestAnswerHasOpenAIFields(t *testing.T) {
	v := fakevendor.Start(t)
	_, body := post(t, http.DefaultClient, v.URL+"/v1/chat/completions", chatBody)
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	var choices []struct {
		Message map[string]json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(out["choices"], &choices); err != nil || len(choices) != 1 {
		t.Fatalf("choices: %s", out["choices"])
	}
	msg := choices[0].Message
	if string(out["system_fingerprint"]) != `"fp_fake"` || string(out["service_tier"]) != `"default"` ||
		string(msg["refusal"]) != "null" || string(msg["annotations"]) != "[]" {
		t.Fatalf("answer = %s", body)
	}
}
