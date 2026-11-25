// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"
)

// The wire format's other types: chat (plain and streamed), embeddings, rerank, transcription, speech, OCR and
// images at {base_url}/{type}, and GET /types. Each path honors X-Bobr-Wire-Test: rate_limit answers 429 in the
// error envelope with Retry-After: 1, and slow answers after 1 second.

func init() {
	for pattern, answer := range map[string]func(http.ResponseWriter, Request, Reply){
		"POST /wire/chat":        wireChatAnswer,
		"POST /wire/chat/stream": wireStreamAnswer,
		"POST /wire/embed":       wireEmbedAnswer,
		"POST /wire/rerank":      wireRerankAnswer,
		"POST /wire/transcribe":  wireTranscribeAnswer,
		"POST /wire/speak":       wireSpeakAnswer,
		"POST /wire/ocr":         wireOCRAnswer,
		"POST /wire/image":       wireImageAnswer,
		"GET /wire/types":        wireTypesAnswer,
	} {
		addFormat(pattern, format{answer: wireTest(answer), fail: wireFail})
	}
}

// wireTypes are the types the fake's wire paths serve, in GET /wire/types order.
var wireTypes = []string{"chat", "embedding", "rerank", "transcription", "speech", "ocr", "image", "evaluation"}

// wirePNG is a 1x1 PNG, base64.
const wirePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="

// wireTest wraps answer with the X-Bobr-Wire-Test header: rate_limit answers 429 with Retry-After: 1 in the
// envelope; slow waits 1 second (no answer when the caller leaves first), then answers.
func wireTest(answer func(http.ResponseWriter, Request, Reply)) func(http.ResponseWriter, Request, Reply) {
	return func(w http.ResponseWriter, req Request, r Reply) {
		switch req.Header.Get("X-Bobr-Wire-Test") {
		case "rate_limit":
			w.Header().Set("Retry-After", "1")
			wireFail(w, http.StatusTooManyRequests)
			return
		case "slow":
			if !wait(req.in.Context(), time.Second) {
				return
			}
		}
		answer(w, req, r)
	}
}

// wireDecode reads the request body into v; false means it answered 400 bad_request.
func wireDecode(w http.ResponseWriter, req Request, v any) bool {
	if err := json.Unmarshal(req.Body, v); err != nil {
		wireFail(w, http.StatusBadRequest)
		return false
	}
	return true
}

// wireChatUsage is a chat reply's usage in the canonical form: 12 input and 5 output tokens when u is nil.
// Prompt counts Cached, CacheWrite and CacheWriteLong, and Completion counts Reasoning, as in Usage; the
// canonical counts do not.
func wireChatUsage(u *Usage) map[string]any {
	if u == nil {
		return map[string]any{"input_tokens": 12, "output_tokens": 5}
	}
	out := map[string]any{
		"input_tokens":            u.Prompt - u.Cached - u.CacheWrite - u.CacheWriteLong,
		"cache_read_tokens":       u.Cached,
		"cache_write_tokens":      u.CacheWrite,
		"cache_write_long_tokens": u.CacheWriteLong,
		"reasoning_tokens":        u.Reasoning,
		"output_tokens":           u.Completion - u.Reasoning,
	}
	if u.Cost != nil {
		out["vendor_cost_usd"] = *u.Cost
	}
	return out
}

// wireChatText is a reply's text, "hello" by default.
func wireChatText(r Reply) string {
	if r.Text != "" {
		return r.Text
	}
	return "hello"
}

// wireFinish is a reply's finish reason, "stop" by default.
func wireFinish(r Reply) string {
	if r.FinishReason != "" {
		return r.FinishReason
	}
	return "stop"
}

// wireChatAnswer answers a chat request: the reply's text, finish reason and usage.
func wireChatAnswer(w http.ResponseWriter, req Request, r Reply) {
	var in struct {
		Model string `json:"model"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":            "wire-chat-1",
		"vendor_model":  in.Model,
		"content":       []map[string]string{{"type": "text", "text": wireChatText(r)}},
		"finish_reason": wireFinish(r),
		"usage":         wireChatUsage(r.Usage),
	})
}

// wireStreamAnswer answers a streamed chat request with three events: the first half of the reply's text (by
// characters, the larger half first: "hel" of "hello"), the rest, then the finish reason with the usage; then
// data: [DONE].
func wireStreamAnswer(w http.ResponseWriter, req Request, r Reply) {
	var in struct {
		Model string `json:"model"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	text := []rune(wireChatText(r))
	half := (len(text) + 1) / 2
	events := []map[string]any{
		{"id": "wire-chat-1", "vendor_model": in.Model, "content": []map[string]string{{"type": "text", "text": string(text[:half])}}},
		{"content": []map[string]string{{"type": "text", "text": string(text[half:])}}},
		{"finish_reason": wireFinish(r), "usage": wireChatUsage(r.Usage)},
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	for _, e := range events {
		b, _ := json.Marshal(e)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
}

// wireEmbedAnswer answers [0.1, 0.2, 0.3] per input, with input_tokens the number of inputs.
func wireEmbedAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Input []string `json:"input"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	vectors := make([][]float64, len(in.Input))
	for i := range vectors {
		vectors[i] = []float64{0.1, 0.2, 0.3}
	}
	writeJSON(w, http.StatusOK, map[string]any{"vectors": vectors, "usage": map[string]any{"input_tokens": len(in.Input)}})
}

// wireRerankAnswer answers every document in order at score 1/(index+1), cut to top_n when it is set, with
// usage 1 request.
func wireRerankAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Documents []string `json:"documents"`
		TopN      int      `json:"top_n"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	n := len(in.Documents)
	if in.TopN > 0 && in.TopN < n {
		n = in.TopN
	}
	results := make([]map[string]any, n)
	for i := range results {
		results[i] = map[string]any{"index": i, "score": 1 / float64(i+1)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "usage": map[string]any{"units": 1, "unit_kind": "request"}})
}

// wireTranscribeAnswer answers "hello world" in en, 12.5 seconds long, with usage 12.5 seconds.
func wireTranscribeAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Model string `json:"model"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": "hello world", "language": "en", "duration": 12.5,
		"usage": map[string]any{"units": 12.5, "unit_kind": "second"}})
}

// wireSpeakAnswer answers 1,024 bytes of audio/mpeg, with the input's characters in X-Bobr-Wire-Usage.
func wireSpeakAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Input string `json:"input"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	audio := make([]byte, 1024)
	copy(audio, "ID3")
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("X-Bobr-Wire-Usage", fmt.Sprintf(`{"units":%d,"unit_kind":"character"}`, utf8.RuneCountInString(in.Input)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(audio)
}

// wireOCRAnswer answers one page, index 0, markdown "# Page 1", with usage 1 page.
func wireOCRAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Model string `json:"model"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model": in.Model, "pages": []map[string]any{{"index": 0, "markdown": "# Page 1"}},
		"usage": map[string]any{"units": 1, "unit_kind": "page"}})
}

// wireImageAnswer answers n images (default 1, at most 10), each a base64 1x1 PNG, with usage n images.
func wireImageAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		N int `json:"n"`
	}
	if !wireDecode(w, req, &in) {
		return
	}
	n := min(max(in.N, 1), 10)
	images := make([]map[string]string, n)
	for i := range images {
		images[i] = map[string]string{"b64_json": wirePNG}
	}
	writeJSON(w, http.StatusOK, map[string]any{"images": images, "usage": map[string]any{"units": n, "unit_kind": "image"}})
}

// wireTypesAnswer answers the types the fake's wire paths serve.
func wireTypesAnswer(w http.ResponseWriter, _ Request, _ Reply) {
	writeJSON(w, http.StatusOK, map[string]any{"types": wireTypes})
}
