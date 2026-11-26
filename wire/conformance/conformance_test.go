// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package conformance

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Ken-Technology/bobr/internal/adapter/wire"
	"github.com/Ken-Technology/bobr/internal/core"
)

// transcribeRequest is the body of POST /transcribe with 08's keys, as internal/adapter/wire sends it.
type transcribeRequest struct {
	URL                    string   `json:"url,omitempty"`
	Data                   []byte   `json:"data,omitempty"`
	MIME                   string   `json:"mime,omitempty"`
	Name                   string   `json:"name,omitempty"`
	Language               string   `json:"language,omitempty"`
	Prompt                 string   `json:"prompt,omitempty"`
	Diarize                bool     `json:"diarize,omitempty"`
	ResponseFormat         string   `json:"response_format,omitempty"`
	TimestampGranularities []string `json:"timestamp_granularities,omitempty"`
}

// strict decodes data into out with no unknown field and nothing after the value.
func strict(t *testing.T, what string, data []byte, out any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if dec.More() {
		t.Fatalf("%s: data after the JSON value", what)
	}
}

func TestConformanceCases(t *testing.T) {
	cases, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]Case{}
	for _, c := range cases {
		names = append(names, c.Name)
		byName[c.Name] = c
	}
	want := []string{"types", "chat_ok", "chat_stream_ok", "embedding_ok", "rerank_ok", "transcription_ok", "speech_ok",
		"ocr_ok", "image_ok", "evaluation_ok", "error_envelope", "rate_limit", "slow", "usage_form"}
	if !slices.Equal(names, want) {
		t.Fatalf("cases %q, want %q", names, want)
	}

	// Each type case posts its type's path with model wire-check, and its body without model is that type's request.
	requests := map[string]any{
		"chat_ok": &core.Request{}, "chat_stream_ok": &core.Request{}, "embedding_ok": &core.EmbedRequest{},
		"rerank_ok": &core.RerankRequest{}, "transcription_ok": &transcribeRequest{}, "speech_ok": &core.SpeakRequest{},
		"ocr_ok": &core.OCRRequest{}, "image_ok": &core.ImageRequest{}, "evaluation_ok": &core.EvalRequest{},
	}
	for name, req := range requests {
		c := byName[name]
		path := wire.Paths[c.Type]
		if name == "chat_stream_ok" {
			path = wire.StreamPath
		}
		if c.Method != "POST" || c.Path != path || path == "" || c.Expect.Status != 200 {
			t.Errorf("%s: %s %s type %q status %d, want POST %s and 200", name, c.Method, c.Path, c.Type, c.Expect.Status, path)
		}
		var body map[string]json.RawMessage
		strict(t, name+" body", c.Body, &body)
		if string(body["model"]) != `"wire-check"` {
			t.Errorf("%s: model %s, want \"wire-check\"", name, body["model"])
		}
		delete(body, "model")
		raw, _ := json.Marshal(body)
		strict(t, name+" body without model", raw, req)
	}
	if r := requests["chat_stream_ok"].(*core.Request); !r.Stream || r.MaxTokens != 16 {
		t.Errorf("chat_stream_ok: stream %v, max_tokens %d; want true and 16", r.Stream, r.MaxTokens)
	}
	if r := requests["embedding_ok"].(*core.EmbedRequest); !slices.Equal(r.Input, []string{"a", "b"}) {
		t.Errorf("embedding_ok: input %q", r.Input)
	}
	if r := requests["image_ok"].(*core.ImageRequest); r.N != 1 || r.ResponseFormat != "b64_json" {
		t.Errorf("image_ok: n %d, response_format %q", r.N, r.ResponseFormat)
	}
	if err := core.CheckEvalRequest(requests["evaluation_ok"].(*core.EvalRequest)); err != nil {
		t.Errorf("evaluation_ok: %v", err)
	}
	wav := requests["transcription_ok"].(*transcribeRequest)
	if d := wav.Data; len(d) != 44+3200 || string(d[:4]) != "RIFF" || string(d[8:12]) != "WAVE" || wav.MIME != "audio/wav" || wav.Name != "check.wav" {
		t.Errorf("transcription_ok: %d bytes, header %q, mime %q, name %q; want a 0.1 s silent WAV", len(d), d[:min(12, len(d))], wav.MIME, wav.Name)
	}
	doc := requests["ocr_ok"].(*core.OCRRequest).Document
	png, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(doc.ImageURL, "data:image/png;base64,"))
	if doc.Type != core.OCRImageURL || err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Errorf("ocr_ok: document type %q, PNG %v %q", doc.Type, err, png[:min(8, len(png))])
	}

	// The cases every server runs.
	for name, want := range map[string]Expect{
		"types":          {Status: 200, Answer: "types"},
		"error_envelope": {Status: 400, Answer: "error", ErrorKind: "bad_request"},
		"rate_limit":     {Status: 429, Answer: "error", ErrorKind: "rate_limit", RetryAfter: true},
		"slow":           {Status: 200, Answer: "types", MinMS: 1000},
		"usage_form":     {Answer: "usage_form"},
	} {
		if c := byName[name]; c.Expect != want || c.Type != "" {
			t.Errorf("%s: expect %+v type %q, want %+v and no type", name, c.Expect, c.Type, want)
		}
	}
	if c := byName["error_envelope"]; c.Method != "POST" || c.Path != "{type}" || c.RawBody != "{" || c.Body != nil {
		t.Errorf("error_envelope: %s %s raw_body %q", c.Method, c.Path, c.RawBody)
	}
	for name, header := range map[string]string{"rate_limit": "rate_limit", "slow": "slow"} {
		if c := byName[name]; c.Method != "GET" || c.Path != wire.TypesPath || c.Headers[wire.TestHeader] != header {
			t.Errorf("%s: %s %s headers %v", name, c.Method, c.Path, c.Headers)
		}
	}
	if c := byName["usage_form"]; c.Method != "" || c.Path != "" || c.Body != nil {
		t.Errorf("usage_form sends a request: %s %s", c.Method, c.Path)
	}
}

func TestConformanceLoadIsStrict(t *testing.T) {
	ok := `{"name": "types", "description": "d.", "method": "GET", "path": "/types", "expect": {"status": 200, "answer": "types"}}`
	usage := `{"name": "usage_form", "description": "d.", "expect": {"answer": "usage_form"}}`
	cases, err := load(fstest.MapFS{"b.json": {Data: []byte(usage)}, "a.json": {Data: []byte(ok)}})
	if err != nil || len(cases) != 2 || cases[0].Name != "types" || cases[1].Name != "usage_form" {
		t.Fatalf("load: %v %+v; want types then usage_form", err, cases)
	}
	for name, files := range map[string]map[string]string{
		"unknown field":         {"a.json": strings.Replace(ok, `"path"`, `"extra": 1, "path"`, 1)},
		"unknown expect field":  {"a.json": strings.Replace(ok, `"answer"`, `"extra": 1, "answer"`, 1)},
		"repeated name":         {"a.json": ok, "b.json": ok},
		"invalid name":          {"a.json": strings.Replace(ok, `"types"`, `"Types-1"`, 1)},
		"unknown answer":        {"a.json": strings.Replace(ok, `"answer": "types"`, `"answer": "video"`, 1)},
		"unknown type":          {"a.json": strings.Replace(ok, `"method"`, `"type": "video", "method"`, 1)},
		"unknown method":        {"a.json": strings.Replace(ok, `"GET"`, `"PUT"`, 1)},
		"no path":               {"a.json": strings.Replace(ok, `"/types"`, `""`, 1)},
		"two JSON values":       {"a.json": ok + ok},
		"body and raw body":     {"a.json": strings.Replace(ok, `"path"`, `"body": {}, "raw_body": "{", "path"`, 1)},
		"usage_form with a URL": {"a.json": strings.Replace(usage, `"expect"`, `"method": "GET", "path": "/types", "expect"`, 1)},
		"no case":               {"a.txt": ok},
	} {
		fsys := fstest.MapFS{}
		for f, data := range files {
			fsys[f] = &fstest.MapFile{Data: []byte(data)}
		}
		if _, err := load(fsys); err == nil {
			t.Errorf("%s: load accepted it", name)
		}
	}
}
