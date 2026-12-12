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
// it in usage.speed; an OpenAI-format answer sets provider_metadata.gateway.routing.speed only when fast, streamed or
// not, as an AI-SDK gateway does.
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
	const md = `"provider_metadata":{"gateway":{"routing":{"speed":"fast"}}}`
	const fastChat = `{"model":"m-1","messages":[{"role":"user","content":"hi"}],"providerOptions":{"gateway":{"speed":"fast"}}`
	for _, c := range []struct{ name, body string }{
		{"chat", fastChat + `}`},
		{"stream with usage", fastChat + `,"stream":true,"stream_options":{"include_usage":true}}`},
		{"stream without usage", fastChat + `,"stream":true}`},
	} {
		if got := post(c.body); !strings.Contains(got, md) {
			t.Errorf("openai %s: %s", c.name, got)
		}
	}
	v.Script(Reply{Speed: "standard"})
	if got := post(fastChat + `}`); strings.Contains(got, "provider_metadata") {
		t.Errorf("openai answered at the standard speed: %s", got)
	}
	if got := post(`{"model":"m-1","messages":[{"role":"user","content":"hi"}]}`); strings.Contains(got, "provider_metadata") {
		t.Errorf("openai, no speed asked: %s", got)
	}
}
