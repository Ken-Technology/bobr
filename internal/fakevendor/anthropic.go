// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
)

func init() {
	addFormat("/v1/messages", format{answer: anthropicAnswer, fail: anthropicFail, missing: anthropicMissing})
}

// anthropicSeq numbers the built Anthropic answers, for their ids.
var anthropicSeq atomic.Int64

// anthropicAnswer writes an Anthropic Message for r, or its server-sent events when the request asks for a stream.
func anthropicAnswer(w http.ResponseWriter, req Request, r Reply) {
	var in struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.Unmarshal(req.Body, &in)
	text, u := r.Text, r.Usage
	if text == "" {
		text = "Hello from the fake vendor."
	}
	if u == nil {
		u = &Usage{Prompt: 12, Completion: 5}
	}
	id := fmt.Sprintf("msg_fake_%d", anthropicSeq.Add(1))
	stop := anthropicStopReason(r.FinishReason)
	// The input usage of a message: Anthropic's input_tokens leaves out the cache reads and writes, and
	// cache_creation splits the writes by lifetime.
	speed := servedSpeed(req.Body, r)
	inputUsage := func() map[string]any {
		m := map[string]any{
			"input_tokens":                u.Prompt - u.Cached - u.CacheWrite - u.CacheWriteLong,
			"cache_creation_input_tokens": u.CacheWrite + u.CacheWriteLong,
			"cache_read_input_tokens":     u.Cached,
			"cache_creation": map[string]any{
				"ephemeral_5m_input_tokens": u.CacheWrite,
				"ephemeral_1h_input_tokens": u.CacheWriteLong,
			},
		}
		if speed != "" {
			m["speed"] = speed
		}
		return m
	}
	if !in.Stream {
		usage := inputUsage()
		usage["output_tokens"] = u.Completion
		usage["output_tokens_details"] = map[string]any{"thinking_tokens": u.Reasoning}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": id, "type": "message", "role": "assistant", "model": in.Model,
			"content":     []any{map[string]any{"type": "text", "text": text}},
			"stop_reason": stop, "stop_sequence": nil, "usage": usage,
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	start := inputUsage()
	start["output_tokens"] = 1
	anthropicEvent(w, "message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": id, "type": "message", "role": "assistant", "model": in.Model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": start,
	}})
	anthropicEvent(w, "content_block_start", map[string]any{"type": "content_block_start", "index": 0,
		"content_block": map[string]any{"type": "text", "text": ""}})
	anthropicEvent(w, "ping", map[string]any{"type": "ping"})
	for _, piece := range strings.SplitAfter(text, " ") {
		anthropicEvent(w, "content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": piece}})
	}
	anthropicEvent(w, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	anthropicEvent(w, "message_delta", map[string]any{"type": "message_delta",
		"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": u.Completion, "output_tokens_details": map[string]any{"thinking_tokens": u.Reasoning}}})
	anthropicEvent(w, "message_stop", map[string]any{"type": "message_stop"})
}

// anthropicStopReason maps a canonical finish reason back to Anthropic's stop_reason. Any other value is sent as is.
func anthropicStopReason(finish string) string {
	switch finish {
	case "", "stop":
		return "end_turn"
	case "length":
		return "max_tokens"
	case "tool_calls":
		return "tool_use"
	case "content_filter":
		return "refusal"
	}
	return finish
}

// anthropicEvent writes one server-sent event and flushes it.
func anthropicEvent(w http.ResponseWriter, name string, data any) {
	b, _ := json.Marshal(data)
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// anthropicFail writes an Anthropic error answer.
func anthropicFail(w http.ResponseWriter, status int) {
	errType := "api_error"
	switch status {
	case 400:
		errType = "invalid_request_error"
	case 401:
		errType = "authentication_error"
	case 402:
		errType = "billing_error"
	case 403:
		errType = "permission_error"
	case 404:
		errType = "not_found_error"
	case 413:
		errType = "request_too_large"
	case 429:
		errType = "rate_limit_error"
	case 504:
		errType = "timeout_error"
	case 529:
		errType = "overloaded_error"
	}
	w.Header().Set("request-id", "req_fake")
	writeJSON(w, status, map[string]any{
		"type":       "error",
		"error":      map[string]any{"type": errType, "message": fmt.Sprintf("fake vendor error %d", status)},
		"request_id": "req_fake",
	})
}

// anthropicMissing writes Anthropic's 404 for a model that does not exist.
func anthropicMissing(w http.ResponseWriter, model string) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"type": "error", "error": map[string]any{"type": "not_found_error", "message": "model: " + model},
	})
}
