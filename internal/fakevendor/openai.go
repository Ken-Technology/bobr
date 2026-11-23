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
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	type choice struct {
		Index        int             `json:"index"`
		Message      msg             `json:"message"`
		FinishReason string          `json:"finish_reason"`
		Logprobs     json.RawMessage `json:"logprobs"`
	}
	type cached struct {
		CachedTokens int `json:"cached_tokens"`
	}
	type reasoning struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	}
	type usage struct {
		Prompt     int       `json:"prompt_tokens"`
		Completion int       `json:"completion_tokens"`
		Total      int       `json:"total_tokens"`
		PromptDet  cached    `json:"prompt_tokens_details"`
		ComplDet   reasoning `json:"completion_tokens_details"`
	}
	out := struct {
		ID      string   `json:"id"`
		Object  string   `json:"object"`
		Created int64    `json:"created"`
		Model   string   `json:"model"`
		Choices []choice `json:"choices"`
		Usage   usage    `json:"usage"`
	}{
		ID: fmt.Sprintf("chatcmpl-fake-%d", openAISeq.Add(1)), Object: "chat.completion", Created: time.Now().Unix(), Model: in.Model,
		Choices: []choice{{Message: msg{Role: "assistant", Content: text}, FinishReason: finish}},
		Usage: usage{Prompt: u.Prompt, Completion: u.Completion, Total: u.Prompt + u.Completion,
			PromptDet: cached{u.Cached}, ComplDet: reasoning{u.Reasoning}},
	}
	writeJSON(w, http.StatusOK, out)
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
