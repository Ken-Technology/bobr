// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// wireDo sends one request to the fake with header pairs and returns the answer and its body.
func wireDo(t *testing.T, v *Vendor, method, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, v.URL+path, rd)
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
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

// wireJSON decodes a 200 answer's body into out.
func wireJSON(t *testing.T, resp *http.Response, body []byte, out any) {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", resp.Request.URL.Path, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("%s: %v: %s", resp.Request.URL.Path, err, body)
	}
}

// wireEnvelope is the error envelope of an answer.
func wireEnvelope(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Error struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil || e.Error.Message == "" {
		t.Fatalf("no envelope: %v %s", err, body)
	}
	return e.Error.Kind
}

type wireUsage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	Units        float64 `json:"units"`
	UnitKind     string  `json:"unit_kind"`
}

func TestWireTypesDefaults(t *testing.T) {
	v := Start(t)
	auth := []string{"Authorization", "Bearer k-w"}
	v.Key = "k-w"

	// chat: hello, stop, 12 and 5.
	var chat struct {
		ID           string `json:"id"`
		VendorModel  string `json:"vendor_model"`
		Content      []struct{ Type, Text string }
		FinishReason string    `json:"finish_reason"`
		Usage        wireUsage `json:"usage"`
	}
	resp, body := wireDo(t, v, "POST", "/wire/chat", `{"model":"chat-v1","messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`, auth...)
	wireJSON(t, resp, body, &chat)
	if chat.VendorModel != "chat-v1" || len(chat.Content) != 1 || chat.Content[0].Type != "text" || chat.Content[0].Text != "hello" ||
		chat.FinishReason != "stop" || chat.Usage.InputTokens != 12 || chat.Usage.OutputTokens != 5 {
		t.Fatalf("chat %s", body)
	}
	// A scripted reply's text and usage.
	v.Script(Reply{Text: "good day", Usage: &Usage{Prompt: 30, Completion: 9}})
	resp, body = wireDo(t, v, "POST", "/wire/chat", `{"model":"chat-v1","messages":[]}`, auth...)
	wireJSON(t, resp, body, &chat)
	if chat.Content[0].Text != "good day" || chat.Usage.InputTokens != 30 || chat.Usage.OutputTokens != 9 {
		t.Fatalf("scripted chat %s", body)
	}
	// A scripted body is served as is.
	v.Script(Reply{Body: `{"custom":true}`})
	if resp, body = wireDo(t, v, "POST", "/wire/chat", `{}`, auth...); resp.StatusCode != 200 || string(body) != `{"custom":true}` {
		t.Fatalf("scripted body %d %s", resp.StatusCode, body)
	}

	// stream: hel, lo, then stop with the usage; then [DONE].
	resp, body = wireDo(t, v, "POST", "/wire/chat/stream", `{"model":"chat-v1","messages":[],"stream":true}`, auth...)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream %d %v", resp.StatusCode, resp.Header)
	}
	events := strings.Split(strings.TrimSuffix(string(body), "\n\n"), "\n\n")
	if len(events) != 4 || events[3] != "data: [DONE]" {
		t.Fatalf("stream events %q", events)
	}
	type chunk struct {
		VendorModel  string `json:"vendor_model"`
		Content      []struct{ Text string }
		FinishReason string     `json:"finish_reason"`
		Usage        *wireUsage `json:"usage"`
	}
	var c [3]chunk
	for i := range c {
		if err := json.Unmarshal([]byte(strings.TrimPrefix(events[i], "data: ")), &c[i]); err != nil {
			t.Fatalf("event %d %q: %v", i, events[i], err)
		}
	}
	if c[0].VendorModel != "chat-v1" || c[0].Content[0].Text != "hel" || c[1].Content[0].Text != "lo" || c[0].Usage != nil ||
		c[2].FinishReason != "stop" || c[2].Usage == nil || c[2].Usage.InputTokens != 12 || c[2].Usage.OutputTokens != 5 {
		t.Fatalf("stream %s", body)
	}

	// embed: three vectors for three inputs.
	var embed struct {
		Vectors [][]float64 `json:"vectors"`
		Usage   wireUsage   `json:"usage"`
	}
	resp, body = wireDo(t, v, "POST", "/wire/embed", `{"model":"e","input":["a","b","c"]}`, auth...)
	wireJSON(t, resp, body, &embed)
	if len(embed.Vectors) != 3 || !reflect.DeepEqual(embed.Vectors[2], []float64{0.1, 0.2, 0.3}) || embed.Usage.InputTokens != 3 {
		t.Fatalf("embed %s", body)
	}

	// rerank: every document in order at 1/(index+1), cut to top_n.
	var rerank struct {
		Results []struct {
			Index int     `json:"index"`
			Score float64 `json:"score"`
		} `json:"results"`
		Usage wireUsage `json:"usage"`
	}
	resp, body = wireDo(t, v, "POST", "/wire/rerank", `{"model":"r","query":"q","documents":["a","b","c","d"],"top_n":3}`, auth...)
	wireJSON(t, resp, body, &rerank)
	if len(rerank.Results) != 3 || rerank.Results[1].Index != 1 || rerank.Results[1].Score != 0.5 || rerank.Results[2].Score != 1.0/3 ||
		rerank.Usage.Units != 1 || rerank.Usage.UnitKind != "request" {
		t.Fatalf("rerank %s", body)
	}
	resp, body = wireDo(t, v, "POST", "/wire/rerank", `{"model":"r","query":"q","documents":["a","b"]}`, auth...)
	wireJSON(t, resp, body, &rerank)
	if len(rerank.Results) != 2 || rerank.Results[0].Score != 1 {
		t.Fatalf("rerank with no top_n %s", body)
	}

	// transcribe: hello world, en, 12.5 seconds.
	var tr struct {
		Text     string    `json:"text"`
		Language string    `json:"language"`
		Duration float64   `json:"duration"`
		Usage    wireUsage `json:"usage"`
	}
	resp, body = wireDo(t, v, "POST", "/wire/transcribe", `{"model":"s","url":"https://example.com/a.mp3"}`, auth...)
	wireJSON(t, resp, body, &tr)
	if tr.Text != "hello world" || tr.Language != "en" || tr.Duration != 12.5 || tr.Usage.Units != 12.5 || tr.Usage.UnitKind != "second" {
		t.Fatalf("transcribe %s", body)
	}

	// speak: 1,024 bytes of audio/mpeg, the usage header counting runes.
	resp, body = wireDo(t, v, "POST", "/wire/speak", `{"model":"t","input":"Hello there, this is a test. ½"}`, auth...)
	var su wireUsage
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/mpeg" || len(body) != 1024 ||
		json.Unmarshal([]byte(resp.Header.Get("X-Bobr-Wire-Usage")), &su) != nil || su.Units != 30 || su.UnitKind != "character" {
		t.Fatalf("speak %d %v %d bytes", resp.StatusCode, resp.Header, len(body))
	}

	// ocr: one page.
	var ocr struct {
		Pages []struct {
			Index    int    `json:"index"`
			Markdown string `json:"markdown"`
		} `json:"pages"`
		Usage wireUsage `json:"usage"`
	}
	resp, body = wireDo(t, v, "POST", "/wire/ocr", `{"model":"o","document":{"type":"document_url","document_url":"https://example.com/a.pdf"}}`, auth...)
	wireJSON(t, resp, body, &ocr)
	if len(ocr.Pages) != 1 || ocr.Pages[0].Index != 0 || ocr.Pages[0].Markdown != "# Page 1" || ocr.Usage.Units != 1 || ocr.Usage.UnitKind != "page" {
		t.Fatalf("ocr %s", body)
	}

	// image: n images, each a 1x1 PNG; 1 by default.
	var img struct {
		Images []struct {
			B64JSON string `json:"b64_json"`
		} `json:"images"`
		Usage wireUsage `json:"usage"`
	}
	resp, body = wireDo(t, v, "POST", "/wire/image", `{"model":"i","prompt":"a cat","n":2}`, auth...)
	wireJSON(t, resp, body, &img)
	if len(img.Images) != 2 || img.Usage.Units != 2 || img.Usage.UnitKind != "image" {
		t.Fatalf("image %s", body)
	}
	png, err := base64.StdEncoding.DecodeString(img.Images[0].B64JSON)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("not a PNG: %v", err)
	}
	resp, body = wireDo(t, v, "POST", "/wire/image", `{"model":"i","prompt":"a cat"}`, auth...)
	wireJSON(t, resp, body, &img)
	if len(img.Images) != 1 || img.Usage.Units != 1 {
		t.Fatalf("image with no n %s", body)
	}

	// types: the eight.
	var types struct {
		Types []string `json:"types"`
	}
	resp, body = wireDo(t, v, "GET", "/wire/types", "", auth...)
	wireJSON(t, resp, body, &types)
	if !reflect.DeepEqual(types.Types, []string{"chat", "embedding", "rerank", "transcription", "speech", "ocr", "image", "evaluation"}) {
		t.Fatalf("types %s", body)
	}

	// A body that does not decode: 400 bad_request.
	resp, body = wireDo(t, v, "POST", "/wire/embed", `{"input": 5}`, auth...)
	if resp.StatusCode != 400 || wireEnvelope(t, body) != "bad_request" {
		t.Fatalf("bad body %d %s", resp.StatusCode, body)
	}

	if r := v.Requests(); r[len(r)-2].Pattern != "GET /wire/types" || r[0].Pattern != "POST /wire/chat" {
		t.Fatalf("patterns %q %q", r[0].Pattern, r[len(r)-2].Pattern)
	}
}

func TestWireTypesTestHeader(t *testing.T) {
	v := Start(t)
	paths := map[string]string{
		"/wire/chat": `{"model":"c","messages":[]}`, "/wire/chat/stream": `{"model":"c","messages":[],"stream":true}`,
		"/wire/embed": `{"input":["a"]}`, "/wire/rerank": `{"query":"q","documents":["a"]}`,
		"/wire/transcribe": `{"model":"s"}`, "/wire/speak": `{"input":"hi"}`, "/wire/ocr": `{"model":"o"}`,
		"/wire/image": `{"prompt":"p"}`, "/wire/types": "",
	}
	for path, body := range paths {
		method := "POST"
		if body == "" {
			method = "GET"
		}
		resp, raw := wireDo(t, v, method, path, body, "X-Bobr-Wire-Test", "rate_limit")
		if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "1" || wireEnvelope(t, raw) != "rate_limit" {
			t.Fatalf("%s rate_limit: %d %v %s", path, resp.StatusCode, resp.Header, raw)
		}
	}
	for _, path := range []string{"/wire/chat", "/wire/speak", "/wire/types"} {
		method, body := "POST", paths[path]
		if body == "" {
			method = "GET"
		}
		start := time.Now()
		resp, raw := wireDo(t, v, method, path, body, "X-Bobr-Wire-Test", "slow")
		if took := time.Since(start); resp.StatusCode != 200 || took < time.Second {
			t.Fatalf("%s slow: %d after %v: %s", path, resp.StatusCode, took, raw)
		}
	}
}

func TestWireTypesKey(t *testing.T) {
	v := Start(t)
	v.Key = "k-w"
	resp, body := wireDo(t, v, "POST", "/wire/embed", `{"input":["a"]}`, "Authorization", "Bearer k-w")
	if resp.StatusCode != 200 {
		t.Fatalf("with the key: %d %s", resp.StatusCode, body)
	}
	for path, method := range map[string]string{"/wire/embed": "POST", "/wire/chat/stream": "POST", "/wire/speak": "POST", "/wire/types": "GET"} {
		resp, body = wireDo(t, v, method, path, `{}`)
		if resp.StatusCode != 401 || wireEnvelope(t, body) != "auth" {
			t.Fatalf("%s with no key: %d %s", path, resp.StatusCode, body)
		}
	}
}
