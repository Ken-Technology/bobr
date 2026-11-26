// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
)

// geminiVerbs answers the verb after the last ":" of a Gemini model path. Task 26 adds its
// verbs from its own file's init(); this file holds generateContent.
var geminiVerbs = map[string]func(w http.ResponseWriter, req Request, r Reply, model string){}

func init() {
	geminiVerbs["generateContent"] = geminiGenerate
	addFormat("POST /v1beta/models/{call}", format{answer: geminiAnswer, fail: geminiFail, carries: queryKey("key")})
	addFormat("POST /v1/projects/{project}/locations/{region}/publishers/google/models/{call}",
		format{answer: geminiAnswer, fail: geminiFail})
}

// geminiSeq numbers the built Gemini answers, for their responseId.
var geminiSeq atomic.Int64

// geminiAnswer splits the last segment of the request path, "<model>:<verb>", at its last ":" and answers with
// the verb's func. A Go pattern wildcard takes a whole segment, which is why the verb is split by hand. No ":"
// or a verb no file added answers 404.
func geminiAnswer(w http.ResponseWriter, req Request, r Reply) {
	call := req.Path[strings.LastIndex(req.Path, "/")+1:]
	i := strings.LastIndex(call, ":")
	if i < 0 {
		geminiFail(w, http.StatusNotFound)
		return
	}
	verb, ok := geminiVerbs[call[i+1:]]
	if !ok {
		geminiFail(w, http.StatusNotFound)
		return
	}
	verb(w, req, r, call[:i])
}

// geminiGenerate writes a generateContent answer: the reply's text (else "hello") in one candidate, with
// Gemini's usage. With no reply usage it reports 12 prompt, 5 candidate and 7 thought tokens; with one,
// Completion includes Reasoning, so the candidates are Completion less Reasoning.
func geminiGenerate(w http.ResponseWriter, _ Request, r Reply, model string) {
	text := r.Text
	if text == "" {
		text = "hello"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"candidates": []any{map[string]any{
			"content":      map[string]any{"role": "model", "parts": []any{map[string]any{"text": text}}},
			"finishReason": geminiFinish(r.FinishReason),
			"index":        0,
		}},
		"usageMetadata": geminiUsage(r.Usage),
		"modelVersion":  model,
		"responseId":    fmt.Sprintf("fake-%d", geminiSeq.Add(1)),
	})
}

// geminiFail writes Google's error answer: {"error": {"code", "message", "status"}}.
func geminiFail(w http.ResponseWriter, status int) {
	s := "UNKNOWN"
	switch status {
	case 400:
		s = "INVALID_ARGUMENT"
	case 401:
		s = "UNAUTHENTICATED"
	case 403:
		s = "PERMISSION_DENIED"
	case 404:
		s = "NOT_FOUND"
	case 429:
		s = "RESOURCE_EXHAUSTED"
	case 500:
		s = "INTERNAL"
	case 503:
		s = "UNAVAILABLE"
	case 504:
		s = "DEADLINE_EXCEEDED"
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": status, "message": http.StatusText(status), "status": s}})
}
