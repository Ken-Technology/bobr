// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
	"testing"
)

// A chat request whose modalities hold image gets one PNG in message.images, with its completion tokens counted
// as image tokens; a filtered answer gets none, and a text-only request's answer has no images key.
func TestOpenAIChatImageOutput(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	type answer struct {
		Choices []struct {
			FinishReason string                     `json:"finish_reason"`
			Message      map[string]json.RawMessage `json:"message"`
		} `json:"choices"`
		Usage struct {
			CompletionTokens int            `json:"completion_tokens"`
			Details          map[string]int `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	chat := func(body string) answer {
		t.Helper()
		status, raw := openAIImagesPostTo(t, v, "/v1/chat/completions", "sk-a", body)
		var a answer
		if err := json.Unmarshal(raw, &a); status != http.StatusOK || err != nil || len(a.Choices) != 1 {
			t.Fatalf("%s: %d %v %s", body, status, err, raw)
		}
		return a
	}
	const imageBody = `{"model":"g/img","modalities":["image","text"],"messages":[{"role":"user","content":[{"type":"text","text":"a cube"}]}]}`

	a := chat(imageBody)
	var images []struct {
		Type     string `json:"type"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if err := json.Unmarshal(a.Choices[0].Message["images"], &images); err != nil || len(images) != 1 ||
		images[0].Type != "image_url" || images[0].ImageURL.URL != "data:image/png;base64,"+openAIImagePNG {
		t.Fatalf("images %s, want one PNG data URI", a.Choices[0].Message["images"])
	}
	if a.Choices[0].FinishReason != "stop" || a.Usage.CompletionTokens == 0 || a.Usage.Details["image_tokens"] != a.Usage.CompletionTokens {
		t.Fatalf("finish %q, usage %+v; want stop and the completion tokens as image tokens", a.Choices[0].FinishReason, a.Usage)
	}

	v.Script(Reply{FinishReason: "content_filter"})
	a = chat(imageBody)
	if a.Choices[0].FinishReason != "content_filter" || a.Choices[0].Message["images"] != nil {
		t.Fatalf("a filtered answer: finish %q, images %s", a.Choices[0].FinishReason, a.Choices[0].Message["images"])
	}
	if _, ok := a.Usage.Details["image_tokens"]; ok {
		t.Fatalf("a filtered answer reports image tokens: %+v", a.Usage)
	}

	for _, body := range []string{
		`{"model":"m","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"m","modalities":["text"],"messages":[{"role":"user","content":"hi"}]}`,
	} {
		a = chat(body)
		if _, ok := a.Choices[0].Message["images"]; ok {
			t.Fatalf("%s: the answer has images", body)
		}
		if _, ok := a.Usage.Details["image_tokens"]; ok {
			t.Fatalf("%s: the answer reports image tokens", body)
		}
	}
}
