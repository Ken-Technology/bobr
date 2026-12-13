// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// A built chat answer says the speed it ran at: the one the request asked for, or the reply's own. Anthropic's says
// it in usage.speed. An OpenAI-format answer to a call that asked for a speed says it in
// provider_metadata.gateway.routing.speed inside the choice, as an AI-SDK gateway does: in the message, or in the
// delta of a stream's last chunk, which carries the finish reason and the usage too. A call that asked for none gets
// no provider_metadata.
func TestServedSpeed(t *testing.T) {
	v := Start(t)
	const fastBody = `{"model":"m-1","max_tokens":64,"speed":"fast","messages":[{"role":"user","content":"hi"}]}`
	_, body := anthPost(t, v, fastBody)
	if !strings.Contains(string(body), `"speed":"fast"`) {
		t.Errorf("anthropic fast: %s", body)
	}
	_, body = anthPost(t, v, strings.Replace(fastBody, `"max_tokens"`, `"stream":true,"max_tokens"`, 1))
	if !strings.Contains(string(body), `"speed":"fast"`) {
		t.Errorf("anthropic fast stream: %s", body)
	}
	v.Script(Reply{Speed: "standard"})
	_, body = anthPost(t, v, fastBody)
	if !strings.Contains(string(body), `"speed":"standard"`) {
		t.Errorf("anthropic answered at the standard speed: %s", body)
	}
	if _, body = anthPost(t, v, anthBody); strings.Contains(string(body), `"speed"`) {
		t.Errorf("anthropic, no speed asked: %s", body)
	}

	post := func(body string) string {
		t.Helper()
		resp, err := http.Post(v.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	md := func(speed string) string {
		return `"provider_metadata":{"gateway":{"routing":{"speed":"` + speed + `"}}}`
	}
	const fastChat = `{"model":"m-1","messages":[{"role":"user","content":"hi"}],"providerOptions":{"gateway":{"speed":"fast"}}`
	for _, c := range []struct{ name, body, want string }{
		{"chat", fastChat + `}`, `"message":{"annotations":[],"content":"Hello from the fake vendor.",` + md("fast")},
		{"stream with usage", fastChat + `,"stream":true,"stream_options":{"include_usage":true}}`,
			`"delta":{` + md("fast") + `},"logprobs":null,"finish_reason":"stop"}],"usage":{`},
		{"stream without usage", fastChat + `,"stream":true}`, `"delta":{` + md("fast") + `},"logprobs":null,"finish_reason":"stop"}]}`},
	} {
		got := post(c.body)
		if !strings.Contains(got, c.want) || strings.Count(got, "provider_metadata") != 1 {
			t.Errorf("openai %s: %s, want provider_metadata once, inside the choice: %s", c.name, got, c.want)
		}
	}
	v.Script(Reply{Speed: "standard"})
	if got := post(fastChat + `}`); !strings.Contains(got, md("standard")) {
		t.Errorf("openai answered at the standard speed: %s", got)
	}
	v.Script(Reply{Speed: "standard"})
	if got := post(fastChat + `,"stream":true,"stream_options":{"include_usage":true}}`); !strings.Contains(got, `"delta":{`+md("standard")) {
		t.Errorf("openai streamed at the standard speed: %s", got)
	}
	for _, body := range []string{`{"model":"m-1","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"m-1","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`} {
		if got := post(body); strings.Contains(got, "provider_metadata") {
			t.Errorf("openai, no speed asked: %s", got)
		}
	}
}
