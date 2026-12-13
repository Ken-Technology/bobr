// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"time"
)

func init() {
	addFormat("/v1/chat/completions", format{answer: openAIAnswer, fail: openAIFail, missing: openAIMissing, openAI: true})
}

// openAISeq numbers the built answers, for their ids.
var openAISeq atomic.Int64

// openAIAnswer writes an OpenAI chat completion for r. A request whose modalities hold image, as a host that serves
// image models through Chat Completions takes it, gets one PNG in message.images and its completion tokens counted
// as image tokens, unless r's finish reason is content_filter. A streamed answer never carries an image.
func openAIAnswer(w http.ResponseWriter, req Request, r Reply) {
	if wantsStream(req.Body) {
		answerOpenAIStream(w, req, r)
		return
	}
	var in struct {
		Model      string   `json:"model"`
		Modalities []string `json:"modalities"`
	}
	_ = json.Unmarshal(req.Body, &in)
	text, finish := r.Text, r.FinishReason
	if text == "" {
		text = "Hello from the fake vendor."
	}
	if finish == "" {
		finish = "stop"
	}
	message := map[string]any{"role": "assistant", "content": text, "refusal": nil, "annotations": []any{}}
	if md := gatewayMetadata(servedSpeed(req.Body, r)); md != nil {
		message["provider_metadata"] = md
	}
	usage := openAIUsage(r.Usage)
	if slices.Contains(in.Modalities, "image") && finish != "content_filter" {
		message["images"] = []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + openAIImagePNG}}}
		usage["completion_tokens_details"].(map[string]any)["image_tokens"] = usage["completion_tokens"]
	}
	answer := map[string]any{
		"id": fmt.Sprintf("chatcmpl-fake-%d", openAISeq.Add(1)), "object": "chat.completion", "created": time.Now().Unix(),
		"model": in.Model, "system_fingerprint": "fp_fake", "service_tier": "default",
		"choices": []any{map[string]any{"index": 0, "finish_reason": finish, "logprobs": nil, "message": message}},
		"usage":   usage,
	}
	writeJSON(w, http.StatusOK, answer)
}

// openAIUsage is u as an OpenAI usage object; nil means 12 prompt and 5 completion tokens.
func openAIUsage(u *Usage) map[string]any {
	if u == nil {
		u = &Usage{Prompt: 12, Completion: 5}
	}
	m := map[string]any{
		"prompt_tokens": u.Prompt, "completion_tokens": u.Completion, "total_tokens": u.Prompt + u.Completion,
		"prompt_tokens_details":     map[string]any{"cached_tokens": u.Cached},
		"completion_tokens_details": map[string]any{"reasoning_tokens": u.Reasoning},
	}
	if u.Cost != nil {
		m["cost"] = *u.Cost
	}
	return m
}

// openAIFail writes an OpenAI error answer.
func openAIFail(w http.ResponseWriter, status int) {
	var e struct {
		Error struct {
			Message string  `json:"message"`
			Type    string  `json:"type"`
			Param   *string `json:"param"`
			Code    *string `json:"code"`
		} `json:"error"`
	}
	e.Error.Message, e.Error.Type = fmt.Sprintf("fake vendor error %d", status), "fake_error"
	writeJSON(w, status, e)
}

// openAIMissing writes OpenAI's 404 for a model that does not exist.
func openAIMissing(w http.ResponseWriter, model string) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{
		"message": fmt.Sprintf("The model %s does not exist", model), "type": "invalid_request_error", "code": "model_not_found",
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
