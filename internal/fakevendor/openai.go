// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

func init() {
	formats["/v1/chat/completions"] = format{answer: openAIAnswer, fail: openAIFail}
}

// openAISeq numbers the built answers, for their ids.
var openAISeq atomic.Int64

// openAIAnswer writes an OpenAI chat completion for r.
func openAIAnswer(w http.ResponseWriter, req Request, r Reply) {
	if wantsStream(req.Body) {
		answerOpenAIStream(w, req, r)
		return
	}
	var in struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(req.Body, &in)
	text, finish, u := r.Text, r.FinishReason, r.Usage
	if text == "" {
		text = "Hello from the fake vendor."
	}
	if finish == "" {
		finish = "stop"
	}
	if u == nil {
		u = &Usage{Prompt: 12, Completion: 5}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": fmt.Sprintf("chatcmpl-fake-%d", openAISeq.Add(1)), "object": "chat.completion", "created": time.Now().Unix(),
		"model": in.Model, "system_fingerprint": "fp_fake", "service_tier": "default",
		"choices": []any{map[string]any{
			"index": 0, "finish_reason": finish, "logprobs": nil,
			"message": map[string]any{"role": "assistant", "content": text, "refusal": nil, "annotations": []any{}},
		}},
		"usage": map[string]any{
			"prompt_tokens": u.Prompt, "completion_tokens": u.Completion, "total_tokens": u.Prompt + u.Completion,
			"prompt_tokens_details":     map[string]any{"cached_tokens": u.Cached},
			"completion_tokens_details": map[string]any{"reasoning_tokens": u.Reasoning},
		},
	})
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
